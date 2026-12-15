package openapi

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// OpenAPIParser traduce OpenAPI 3.0/3.1 y Swagger 2.0 (JSON o YAML) al IR canónico.
type OpenAPIParser struct {
	now func() time.Time
}

// Option configura el parser (hoy solo el reloj, para tests deterministas).
type Option func(*OpenAPIParser)

// WithClock inyecta la fuente de tiempo de IR.generatedAt.
func WithClock(now func() time.Time) Option {
	return func(p *OpenAPIParser) {
		if now != nil {
			p.now = now
		}
	}
}

// NewParser construye el adaptador del puerto domain.SpecParser.
func NewParser(opts ...Option) *OpenAPIParser {
	p := &OpenAPIParser{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

var _ domain.SpecParser = (*OpenAPIParser)(nil)

// Parse implementa domain.SpecParser.
func (p *OpenAPIParser) Parse(ctx context.Context, data []byte, sourceLocation string, sourceType shared.SourceType, baseURLOverride string) (*shared.IR, error) {
	const op = "openapi.parse"

	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "cancelado antes de parsear")
	}
	if sourceType != shared.SourceHTTPOpenAPI && sourceType != shared.SourceFileOpenAPI {
		return nil, shared.NewErr(shared.KindInvalidInput, op, "OpenAPIParser no acepta fuente %q", sourceType)
	}

	doc, err := Decode(data)
	if err != nil {
		return nil, err
	}
	format, err := detectFormat(doc)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(sourceLocation) == "" {
		sourceLocation = "unknown-source"
	}
	c := &specCtx{doc: doc, format: format, resolver: newRefResolver(doc), baseURLOverride: strings.TrimSpace(baseURLOverride)}

	source := shared.SourceInfo{Type: sourceType, Location: sourceLocation, SpecFormat: format}
	api := c.apiInfo(doc, sourceLocation)
	authIDs, auth := c.authSchemes(doc, api.Name)

	ir := shared.New(source, api, p.now())
	ir.Auth = auth
	ir.Tools = c.tools(doc, authIDs)
	ir.API.Instructions = c.instructions(ir)
	ir.API.InstructionsSource = shared.InstructionsSynthesized
	if strings.TrimSpace(ir.API.Description) == "" {
		ir.API.Description = fmt.Sprintf("Servidor MCP generado desde %s (%s).", ir.API.Title, format)
	}
	ir.Warnings = append(ir.Warnings, c.warnings...)
	normalizeDiagnostics(ir)

	if diags, err := ir.Validate(); err != nil {
		return nil, &shared.Error{
			Kind:        shared.KindInvalidIR,
			Op:          op,
			Message:     "el IR generado por la spec no supera la validación",
			Diagnostics: diags,
		}
	}
	return ir, nil
}

// detectFormat mapea la versión declarada al specFormat del IR.
func detectFormat(doc map[string]any) (shared.SpecFormat, error) {
	const op = "openapi.detect"

	if raw := stringAt(doc, "openapi"); raw != "" {
		v := normalizeVersion(raw)
		switch {
		case strings.HasPrefix(v, "3.0"):
			return shared.SpecOpenAPI30, nil
		case strings.HasPrefix(v, "3.1"):
			return shared.SpecOpenAPI31, nil
		default:
			return "", shared.NewErr(shared.KindUnsupportedSpec, op,
				"OpenAPI %q no soportado (v1 acepta 3.0.x y 3.1.x)", raw)
		}
	}
	if raw := stringAt(doc, "swagger"); raw != "" {
		v := normalizeVersion(raw)
		if strings.HasPrefix(v, "2.0") {
			return shared.SpecSwagger20, nil
		}
		return "", shared.NewErr(shared.KindUnsupportedSpec, op, "Swagger %q no soportado (v1 acepta 2.0)", raw)
	}
	return "", shared.NewErr(shared.KindUnsupportedSpec, op,
		"el documento no declara openapi ni swagger en la raíz")
}

// normalizeVersion garantiza "major.minor" (YAML lee 2.0 como float → "2").
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ".")
	for len(parts) < 2 {
		parts = append(parts, "0")
	}
	return strings.Join(parts[:2], ".") + suffixFrom(v)
}

func suffixFrom(v string) string {
	parts := strings.Split(v, ".")
	if len(parts) <= 2 {
		return ""
	}
	return "." + strings.Join(parts[2:], ".")
}

// ---------------------------------------------------------------------------
// api
// ---------------------------------------------------------------------------

func (c *specCtx) apiInfo(doc map[string]any, sourceLocation string) shared.APIInfo {
	info := mapAt(doc, "info")
	title := strings.TrimSpace(stringAt(info, "title"))
	host := hostFromLocation(sourceLocation)

	if title == "" {
		switch {
		case host != "":
			title = host
		default:
			title = "Generated MCP API"
		}
	}
	version := strings.TrimSpace(stringAt(info, "version"))
	if version == "" {
		version = shared.DefaultAPIVersion
		c.warn(shared.CodeRequired, "/api/version", "info.version ausente: se asume %s", shared.DefaultAPIVersion)
	}

	api := shared.APIInfo{
		Name:        apiName(title, host),
		Title:       title,
		Version:     version,
		Description: strings.TrimSpace(stringAt(info, "description")),
		WebsiteURL:  websiteURL(info),
		BaseURL:     c.resolveBaseURL(doc, sourceLocation),
	}
	return api
}

var apiNameClean = regexp.MustCompile(`[^a-z0-9-]+`)

// apiName produce un slug kebab-case compatible con APINamePattern y con un
// nombre de paquete npm razonable.
func apiName(title, host string) string {
	name := truncate(kebabCase(title), 60)
	if name == "" {
		name = truncate(kebabCase(strings.ReplaceAll(host, ":", "-")), 60)
	}
	if name == "" {
		name = "generated-api"
	}
	name = strings.Trim(apiNameClean.ReplaceAllString(name, "-"), "-")
	if name == "" {
		return "generated-api"
	}
	if r := rune(name[0]); r >= '0' && r <= '9' {
		name = "api-" + name
	}
	return name
}

func hostFromLocation(loc string) string {
	trimmed := strings.TrimSpace(loc)
	if trimmed == "" {
		return ""
	}
	if u, err := url.Parse(trimmed); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}

func websiteURL(info map[string]any) string {
	for _, cand := range []string{
		stringAt(mapAt(info, "externalDocs"), "url"),
		stringAt(mapAt(info, "contact"), "url"),
		stringAt(mapAt(info, "license"), "url"),
	} {
		if isAbsoluteHTTP(cand) {
			return strings.TrimSpace(cand)
		}
	}
	return ""
}

func isAbsoluteHTTP(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

const fallbackBaseURL = "http://localhost:3000"

// resolveBaseURL aplica la prioridad: override > OAS3 servers[0] > Swagger2
// schemes/host/basePath > localhost.
func (c *specCtx) resolveBaseURL(doc map[string]any, sourceLocation string) string {
	if override := c.baseURLOverride; override != "" {
		if abs := resolveAgainst(override, sourceLocation); abs != "" {
			return abs
		}
		c.warn(shared.CodeInvalidFormat, "/api/baseUrl", "baseURL override %q no es http(s) válido: se ignora", override)
	}

	if c.format == shared.SpecSwagger20 {
		if base := swagger2BaseURL(doc, sourceLocation); base != "" {
			return base
		}
	} else if base := oas3Servers(doc, sourceLocation, c); base != "" {
		return base
	}

	c.warn(shared.CodeRequired, "/api/baseUrl", "la spec no provee un baseURL absoluto utilizable: se usa %s", fallbackBaseURL)
	return fallbackBaseURL
}

func oas3Servers(doc map[string]any, sourceLocation string, c *specCtx) string {
	for i, raw := range sliceAt(doc, "servers") {
		srv, ok := asMap(raw)
		if !ok {
			continue
		}
		templated := strings.TrimSpace(stringAt(srv, "url"))
		if templated == "" {
			continue
		}
		expanded := expandServerVars(templated, mapAt(srv, "variables"))
		if abs := resolveAgainst(expanded, sourceLocation); abs != "" {
			return abs
		}
		c.warn(shared.CodeInvalidFormat, fmt.Sprintf("/servers/%d/url", i),
			"server %q no resolvió a una URL http(s) absoluta: descartado", templated)
	}
	return ""
}

func swagger2BaseURL(doc map[string]any, sourceLocation string) string {
	host := strings.TrimSpace(stringAt(doc, "host"))
	basePath := strings.TrimSpace(stringAt(doc, "basePath"))
	schemes := stringSliceAt(doc, "schemes")
	if len(schemes) == 0 {
		if u, err := url.Parse(strings.TrimSpace(sourceLocation)); err == nil && u.Scheme != "" {
			schemes = []string{u.Scheme}
		}
	}
	scheme := ""
	for _, s := range schemes {
		if s == "https" || s == "http" {
			scheme = s
			break
		}
	}
	if scheme == "" || host == "" {
		return ""
	}
	if basePath != "" && !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}
	return strings.TrimRight(scheme+"://"+host+basePath, "/")
}

// expandServerVars sustituye {var} por su default (OpenAPI 3 server objects).
func expandServerVars(tpl string, variables map[string]any) string {
	if len(variables) == 0 {
		return tpl
	}
	return serverVarPattern.ReplaceAllStringFunc(tpl, func(match string) string {
		name := strings.Trim(match, "{}")
		if v, ok := asMap(variables[name]); ok {
			if def := stringAt(v, "default"); def != "" {
				return def
			}
		}
		return match
	})
}

var serverVarPattern = regexp.MustCompile(`\{[A-Za-z_][A-Za-z0-9_.-]*\}`)

// resolveAgainst absolutiza url contra sourceLocation (si es una URL) y exige
// esquema http(s) con host.
func resolveAgainst(raw, sourceLocation string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "{}") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !u.IsAbs() {
		base, err := url.Parse(strings.TrimSpace(sourceLocation))
		if err != nil || base.Host == "" {
			return ""
		}
		u = base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return ""
	}
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

// ---------------------------------------------------------------------------
// instructions
// ---------------------------------------------------------------------------

// instructions redacta el texto que el MCP sirve en el handshake initialize.
// Se sintetiza de forma determinista a partir del IR ya construido.
func (c *specCtx) instructions(ir *shared.IR) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Servidor MCP generado desde %s v%s (formato %s).",
		ir.API.Title, ir.API.Version, ir.Source.SpecFormat)
	fmt.Fprintf(&b, " Cada tool invoca la API real sobre %s.\n", ir.API.BaseURL)

	groups := ir.Groups()
	fmt.Fprintf(&b, "Expone %d tools organizadas en %d módulo(s): ", len(ir.Tools), len(groups))
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		tools := ir.ToolsByGroup(g)
		shown := tools
		suffix := ""
		if len(shown) > 6 {
			suffix = fmt.Sprintf(" (+%d más)", len(shown)-6)
			shown = shown[:6]
		}
		names := make([]string, 0, len(shown))
		for _, t := range shown {
			names = append(names, t.Name)
		}
		parts = append(parts, fmt.Sprintf("%s: %s%s", g, strings.Join(names, ", "), suffix))
	}
	b.WriteString(strings.Join(parts, "; "))
	b.WriteString(".\n")

	if len(ir.Auth) > 0 {
		creds := make([]string, 0, len(ir.Auth))
		for _, a := range ir.Auth {
			switch a.Type {
			case shared.AuthAPIKey:
				creds = append(creds, fmt.Sprintf("%s → %s en %s %s", a.EnvVar, a.Type, a.In, a.ParamName))
			default:
				scheme := a.Scheme
				if scheme == "" {
					scheme = string(a.Type)
				}
				creds = append(creds, fmt.Sprintf("%s → %s (%s)", a.EnvVar, a.Type, scheme))
			}
		}
		fmt.Fprintf(&b, "Credenciales leídas de variables de entorno (configúralas antes de arrancar): %s.\n",
			strings.Join(creds, ", "))
	}

	var destructive, readOnly []string
	for _, t := range ir.Tools {
		switch {
		case t.Annotations.DestructiveHint:
			destructive = append(destructive, t.Name)
		case t.Annotations.ReadOnlyHint:
			readOnly = append(readOnly, t.Name)
		}
	}
	if len(destructive) > 0 {
		fmt.Fprintf(&b, "Pide confirmación explícita del usuario antes de ejecutar tools destructivas: %s.\n",
			strings.Join(destructive, ", "))
	}
	if len(readOnly) > 0 && len(readOnly) <= 12 {
		fmt.Fprintf(&b, "Tools de solo lectura seguras para reintentar: %s.\n", strings.Join(readOnly, ", "))
	}
	b.WriteString("Usa únicamente los parámetros declarados en el inputSchema de cada tool; no inventes valores.")

	return b.String()
}

// ---------------------------------------------------------------------------
// orden determinista
// ---------------------------------------------------------------------------

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// normalizeDiagnostics ordena y deduplica los warnings del IR para que la salida
// sea byte-estable entre ejecuciones.
func normalizeDiagnostics(ir *shared.IR) {
	seen := map[string]bool{}
	out := make(shared.Diagnostics, 0, len(ir.Warnings))
	for _, d := range ir.Warnings {
		key := string(d.Severity) + "|" + d.Code + "|" + d.Path + "|" + d.Message
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	ir.Warnings = out
}
