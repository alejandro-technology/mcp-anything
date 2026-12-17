package domain

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Reglas de formato del IR v1.0 (docs/03-modelo-de-datos.md).
var (
	// ToolNamePattern es la regex obligatoria para ToolSpec.name (MCP, snake_case, ≤ 64).
	ToolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	// APINamePattern valida api.name en kebab-case (paquete npm y McpServer.name).
	APINamePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	// GroupPattern valida ToolSpec.group (kebab-case o snake_case; nombre de carpeta del módulo TS).
	GroupPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[-_][a-z0-9]+)*$`)
	// EnvVarPattern valida nombres de variables de entorno.
	EnvVarPattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	// FrameworkPattern valida source.framework.
	FrameworkPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// HeaderTokenPattern valida nombres de header HTTP (token RFC 9110).
	HeaderTokenPattern = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

	pathParamPattern = regexp.MustCompile(`\{([^{}/]+)\}`)
)

// MaxSchemaDepth limita la profundidad de SchemaNode (protección ante ciclos en memoria).
const MaxSchemaDepth = 64

// Validate comprueba todas las reglas del IR v1.0. Devuelve todos los
// diagnósticos encontrados (errores y warnings) y, si hay al menos un error,
// un *Error de categoría KindInvalidIR (o KindUnsupportedIRVersion) que los transporta.
func (ir *IR) Validate() (Diagnostics, error) {
	if ir == nil {
		d := Diagnostics{NewError(CodeRequired, "", "el IR es nil")}
		return d, &Error{Kind: KindInvalidIR, Op: "ir.validate", Message: "IR inválido", Diagnostics: d}
	}
	if ir.IRVersion != IRVersion {
		d := Diagnostics{unsupportedVersion(ir.IRVersion)}
		return d, &Error{Kind: KindUnsupportedIRVersion, Op: "ir.validate",
			Message: fmt.Sprintf("irVersion %q no soportada (se esperaba %q)", ir.IRVersion, IRVersion), Diagnostics: d}
	}

	v := &validator{}
	v.validateHeader(ir)
	v.validateSource(ir.Source)
	v.validateAPI(ir.API)
	authIDs := v.validateAuth(ir.Auth)
	v.validateTools(ir.Tools, authIDs)
	v.validateWarnings(ir.Warnings)

	if v.diags.HasErrors() {
		return v.diags, &Error{Kind: KindInvalidIR, Op: "ir.validate", Message: "IR inválido", Diagnostics: v.diags}
	}
	return v.diags, nil
}

func unsupportedVersion(got string) Diagnostic {
	d := NewError(CodeUnsupportedIR, "/irVersion", "irVersion %q no soportada; este binario solo acepta %q", got, IRVersion)
	d.Hint = "regenera el IR con `mcp-anything scan` usando la misma versión de la CLI"
	return d
}

type validator struct{ diags Diagnostics }

func (v *validator) errf(code, path, format string, args ...any) {
	v.diags = append(v.diags, NewError(code, path, format, args...))
}

func (v *validator) warnf(code, path, format string, args ...any) {
	v.diags = append(v.diags, NewWarning(code, path, format, args...))
}

func (v *validator) required(path, value string) bool {
	if strings.TrimSpace(value) == "" {
		v.errf(CodeRequired, path, "campo obligatorio vacío")
		return false
	}
	return true
}

// --- cabecera ---------------------------------------------------------------

func (v *validator) validateHeader(ir *IR) {
	if v.required("/generatedAt", ir.GeneratedAt) {
		if _, err := time.Parse(time.RFC3339, ir.GeneratedAt); err != nil {
			v.errf(CodeInvalidFormat, "/generatedAt", "fecha %q no es ISO-8601/RFC 3339", ir.GeneratedAt)
		}
	}
}

// --- source -----------------------------------------------------------------

func (v *validator) validateSource(s SourceInfo) {
	if !s.Type.Valid() {
		v.errf(CodeInvalidValue, "/source/type", "tipo de fuente %q desconocido (http-openapi | file-openapi | local-nestjs | local)", s.Type)
	}
	v.required("/source/location", s.Location)
	if !s.SpecFormat.Valid() {
		v.errf(CodeInvalidValue, "/source/specFormat", "specFormat %q desconocido (openapi-3.0 | openapi-3.1 | swagger-2.0 | nestjs-ast | ts-ast | go-ast | csharp-ast | java-ast)", s.SpecFormat)
	}
	if s.Framework != "" && !FrameworkPattern.MatchString(s.Framework) {
		v.errf(CodeInvalidFormat, "/source/framework", "framework %q debe ser un slug en minúsculas", s.Framework)
	}
	switch {
	case s.Type == SourceLocalNestJS:
		if s.SpecFormat != "" && s.SpecFormat != SpecNestJSAST {
			v.errf(CodeInvalidValue, "/source/specFormat", "una fuente local-nestjs requiere specFormat %q", SpecNestJSAST)
		}
		if s.Framework != "nestjs" {
			v.errf(CodeInvalidValue, "/source/framework", "una fuente local-nestjs requiere framework \"nestjs\"")
		}
	case s.Type == SourceLocal:
		if s.SpecFormat != "" && s.SpecFormat.Valid() && !s.SpecFormat.IsAST() {
			v.errf(CodeInvalidValue, "/source/specFormat", "una fuente local requiere un specFormat AST (ts-ast | go-ast | csharp-ast | java-ast | nestjs-ast), recibido %q", s.SpecFormat)
		}
		if strings.TrimSpace(s.Framework) == "" {
			v.errf(CodeRequired, "/source/framework", "una fuente local requiere indicar framework")
		}
	case s.Type == SourceHTTPOpenAPI || s.Type == SourceFileOpenAPI:
		if s.SpecFormat.IsAST() {
			v.errf(CodeInvalidValue, "/source/specFormat", "una fuente OpenAPI no puede tener specFormat %q", s.SpecFormat)
		}
	}
}

// --- api --------------------------------------------------------------------

func (v *validator) validateAPI(a APIInfo) {
	if v.required("/api/name", a.Name) && !APINamePattern.MatchString(a.Name) {
		v.errf(CodeInvalidFormat, "/api/name", "name %q debe estar en kebab-case (^[a-z0-9]+(-[a-z0-9]+)*$)", a.Name)
	}
	v.required("/api/title", a.Title)
	v.required("/api/version", a.Version)
	if v.required("/api/baseUrl", a.BaseURL) {
		v.httpURL("/api/baseUrl", a.BaseURL)
	}
	if strings.TrimSpace(a.Description) == "" {
		v.warnf(CodeRequired, "/api/description", "description vacía: el cliente MCP no tendrá resumen del servidor")
	}
	if a.WebsiteURL != "" {
		v.httpURL("/api/websiteUrl", a.WebsiteURL)
	}
	if strings.TrimSpace(a.Instructions) == "" {
		v.warnf(CodeRequired, "/api/instructions", "instructions vacías: el handshake initialize no orientará al LLM")
		if a.InstructionsSource != "" && !a.InstructionsSource.Valid() {
			v.errf(CodeInvalidValue, "/api/instructionsSource", "instructionsSource %q desconocido (synthesized | curated)", a.InstructionsSource)
		}
	} else if !a.InstructionsSource.Valid() {
		v.errf(CodeInvalidValue, "/api/instructionsSource", "instructionsSource %q desconocido (synthesized | curated)", a.InstructionsSource)
	}
}

func (v *validator) httpURL(path, raw string) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		v.errf(CodeInvalidFormat, path, "%q no es una URL absoluta http(s)", raw)
	}
}

// --- auth -------------------------------------------------------------------

func (v *validator) validateAuth(schemes []AuthScheme) map[string]bool {
	ids := map[string]bool{}
	for i, a := range schemes {
		p := func(f string) string { return pointer("auth", i, f) }
		if v.required(p("id"), a.ID) {
			if strings.ContainsAny(a.ID, " \t\r\n") {
				v.errf(CodeInvalidFormat, p("id"), "id %q no puede contener espacios", a.ID)
			}
			if ids[a.ID] {
				v.errf(CodeDuplicate, p("id"), "id de auth %q duplicado", a.ID)
			}
			ids[a.ID] = true
		}
		if !a.Type.Valid() {
			v.errf(CodeInvalidValue, p("type"), "tipo de auth %q desconocido (bearer | apiKey | basic | customHeader)", a.Type)
		}
		switch a.Type {
		case AuthAPIKey, AuthCustomHeader:
			if !a.In.Valid() {
				v.errf(CodeInvalidValue, p("in"), "auth %s requiere in = header | query", a.Type)
			}
			if a.Type == AuthCustomHeader && a.In == AuthInQuery {
				v.errf(CodeInvalidValue, p("in"), "customHeader solo admite in = header")
			}
			if v.required(p("paramName"), a.ParamName) && a.In == AuthInHeader && !HeaderTokenPattern.MatchString(a.ParamName) {
				v.errf(CodeInvalidFormat, p("paramName"), "%q no es un nombre de header HTTP válido", a.ParamName)
			}
		case AuthBearer, AuthBasic:
			if a.In != "" && a.In != AuthInHeader {
				v.errf(CodeInvalidValue, p("in"), "auth %s solo admite in = header", a.Type)
			}
		}
		if v.required(p("envVar"), a.EnvVar) && !EnvVarPattern.MatchString(a.EnvVar) {
			v.errf(CodeInvalidFormat, p("envVar"), "envVar %q debe ser SCREAMING_SNAKE_CASE", a.EnvVar)
		}
	}
	return ids
}

// --- tools ------------------------------------------------------------------

func (v *validator) validateTools(tools []ToolSpec, authIDs map[string]bool) {
	if len(tools) == 0 {
		v.warnf(CodeNoTools, "/tools", "el IR no contiene tools: el MCP generado no expondrá ninguna herramienta")
	}
	names := map[string]int{}
	for i, t := range tools {
		if prev, dup := names[t.Name]; dup && t.Name != "" {
			v.errf(CodeDuplicate, pointer("tools", i, "name"), "nombre de tool %q duplicado (ya usado en /tools/%d)", t.Name, prev)
		} else {
			names[t.Name] = i
		}
		v.validateTool(i, t, authIDs)
	}
}

func (v *validator) validateTool(i int, t ToolSpec, authIDs map[string]bool) {
	p := func(segs ...any) string { return pointer(append([]any{"tools", i}, segs...)...) }

	if v.required(p("name"), t.Name) && !ToolNamePattern.MatchString(t.Name) {
		v.errf(CodeInvalidFormat, p("name"), "nombre de tool %q no cumple ^[a-z][a-z0-9_]{0,63}$", t.Name)
	}
	if v.required(p("group"), t.Group) && !GroupPattern.MatchString(t.Group) {
		v.errf(CodeInvalidFormat, p("group"), "group %q debe ser kebab-case o snake_case", t.Group)
	}
	v.required(p("description"), t.Description)
	if !t.DescriptionSource.Valid() {
		v.errf(CodeInvalidValue, p("descriptionSource"), "descriptionSource %q desconocido (spec | jsdoc | synthesized | curated)", t.DescriptionSource)
	}

	// HTTP binding
	if !t.HTTP.Method.Valid() {
		v.errf(CodeInvalidValue, p("http", "method"), "método HTTP %q no soportado", t.HTTP.Method)
	}
	if !strings.HasPrefix(t.HTTP.Path, "/") {
		v.errf(CodeInvalidFormat, p("http", "path"), "path %q debe empezar por \"/\"", t.HTTP.Path)
	} else if strings.Count(t.HTTP.Path, "{") != strings.Count(t.HTTP.Path, "}") {
		v.errf(CodeInvalidFormat, p("http", "path"), "path %q tiene llaves desbalanceadas", t.HTTP.Path)
	}
	switch t.HTTP.ContentType {
	case ContentTypeNone, ContentTypeJSON, ContentTypeMultipart, ContentTypeFormURLEncoded:
	default:
		v.errf(CodeInvalidValue, p("http", "contentType"), "contentType %q no soportado", t.HTTP.ContentType)
	}

	// Input schema
	if t.InputSchema.Type != TypeObject {
		v.errf(CodeInvalidSchema, p("inputSchema", "type"), "inputSchema debe ser de tipo \"object\" (recibido %q)", t.InputSchema.Type)
	}
	v.validateSchema(&t.InputSchema, p("inputSchema"), 0)

	v.validateBindings(t, p)

	// Auth refs
	for j, id := range t.AuthIDs {
		if !authIDs[id] {
			v.errf(CodeUnknownReference, p("authIds", j), "authId %q no existe en /auth", id)
		}
	}

	// Annotations
	if t.Annotations.ReadOnlyHint && t.Annotations.DestructiveHint {
		v.warnf(CodeInconsistentHints, p("annotations"), "readOnlyHint y destructiveHint no deberían ser ambos true")
	}
}

func (v *validator) validateBindings(t ToolSpec, p func(...any) string) {
	args := map[string]bool{}
	wire := map[string]bool{}
	pathBound := map[string]bool{}
	bodies := 0

	for j, b := range t.ParamBindings {
		bp := func(f string) string { return p("paramBindings", j, f) }
		if v.required(bp("argName"), b.ArgName) {
			if args[b.ArgName] {
				v.errf(CodeDuplicate, bp("argName"), "argName %q enlazado más de una vez", b.ArgName)
			}
			args[b.ArgName] = true
			if _, ok := t.InputSchema.Properties[b.ArgName]; !ok {
				v.errf(CodeUnknownReference, bp("argName"), "argName %q no existe en inputSchema.properties", b.ArgName)
			}
		}
		if !b.In.Valid() {
			v.errf(CodeInvalidValue, bp("in"), "ubicación %q desconocida (path | query | header | body)", b.In)
			continue
		}
		if b.In == ParamInBody {
			bodies++
			continue
		}
		if !v.required(bp("wireName"), b.WireName) {
			continue
		}
		key := string(b.In) + ":" + b.WireName
		if b.In == ParamInHeader {
			key = strings.ToLower(key)
			if !HeaderTokenPattern.MatchString(b.WireName) {
				v.errf(CodeInvalidFormat, bp("wireName"), "%q no es un nombre de header HTTP válido", b.WireName)
			}
		}
		if wire[key] {
			v.errf(CodeDuplicate, bp("wireName"), "%s %q enlazado más de una vez", b.In, b.WireName)
		}
		wire[key] = true
		if b.In == ParamInPath {
			pathBound[b.WireName] = true
			if !t.InputSchema.IsRequired(b.ArgName) {
				v.errf(CodePathParamMismatch, bp("argName"), "el parámetro de ruta %q debe figurar en inputSchema.required", b.ArgName)
			}
		}
	}

	if bodies > 1 {
		v.errf(CodeDuplicate, p("paramBindings"), "solo se admite un binding in: body (hay %d)", bodies)
	}
	if bodies > 0 && t.HTTP.ContentType == ContentTypeNone {
		v.errf(CodeRequired, p("http", "contentType"), "la tool tiene body pero contentType está vacío")
	}
	if bodies == 0 && t.HTTP.ContentType != ContentTypeNone {
		v.warnf(CodeInvalidValue, p("http", "contentType"), "contentType %q declarado sin binding in: body", t.HTTP.ContentType)
	}

	// Biyección placeholders de ruta <-> bindings in: path
	inPath := map[string]bool{}
	for _, m := range pathParamPattern.FindAllStringSubmatch(t.HTTP.Path, -1) {
		inPath[m[1]] = true
		if !pathBound[m[1]] {
			v.errf(CodePathParamMismatch, p("http", "path"), "el placeholder {%s} no tiene binding in: path", m[1])
		}
	}
	for name := range pathBound {
		if !inPath[name] {
			v.errf(CodePathParamMismatch, p("paramBindings"), "binding in: path %q no aparece en %q", name, t.HTTP.Path)
		}
	}

	// Toda propiedad del inputSchema debe viajar a algún sitio.
	for _, prop := range sortedKeys(t.InputSchema.Properties) {
		if !args[prop] {
			v.errf(CodeUnboundArgument, p("inputSchema", "properties", prop), "la propiedad %q no tiene paramBinding", prop)
		}
	}
}

// --- schema -----------------------------------------------------------------

func (v *validator) validateSchema(s *SchemaNode, path string, depth int) {
	if s == nil {
		v.errf(CodeInvalidSchema, path, "schema nulo")
		return
	}
	if depth > MaxSchemaDepth {
		v.errf(CodeInvalidSchema, path, "profundidad de schema > %d (¿ciclo?)", MaxSchemaDepth)
		return
	}
	if !s.Type.Valid() {
		v.errf(CodeInvalidSchema, path+"/type", "tipo %q desconocido (string | number | integer | boolean | array | object | any)", s.Type)
	}

	isString := s.Type == TypeString
	isNumeric := s.Type == TypeNumber || s.Type == TypeInteger

	if (s.MinLength != nil || s.MaxLength != nil) && !isString {
		v.errf(CodeInvalidSchema, path, "minLength/maxLength solo aplican a type string")
	}
	if s.MinLength != nil && *s.MinLength < 0 {
		v.errf(CodeInvalidSchema, path+"/minLength", "minLength no puede ser negativo")
	}
	if s.MinLength != nil && s.MaxLength != nil && *s.MinLength > *s.MaxLength {
		v.errf(CodeInvalidSchema, path, "minLength (%d) > maxLength (%d)", *s.MinLength, *s.MaxLength)
	}
	if (s.Minimum != nil || s.Maximum != nil) && !isNumeric {
		v.errf(CodeInvalidSchema, path, "minimum/maximum solo aplican a type number | integer")
	}
	if s.Minimum != nil && s.Maximum != nil && *s.Minimum > *s.Maximum {
		v.errf(CodeInvalidSchema, path, "minimum (%v) > maximum (%v)", *s.Minimum, *s.Maximum)
	}

	for k, e := range s.Enum {
		if !enumValueMatches(s.Type, e) {
			v.errf(CodeInvalidSchema, fmt.Sprintf("%s/enum/%d", path, k), "valor enum %v no es compatible con type %q", e, s.Type)
		}
	}

	if s.Type == TypeArray {
		if s.Items == nil {
			v.errf(CodeInvalidSchema, path, "type array requiere items")
		} else {
			v.validateSchema(s.Items, path+"/items", depth+1)
		}
	} else if s.Items != nil {
		v.errf(CodeInvalidSchema, path+"/items", "items solo aplica a type array")
	}

	if len(s.AnyOf) > 0 {
		if s.Type != TypeAny {
			v.errf(CodeInvalidSchema, path+"/anyOf", "anyOf solo aplica a type any")
		}
		for idx, sub := range s.AnyOf {
			v.validateSchema(sub, fmt.Sprintf("%s/anyOf/%d", path, idx), depth+1)
		}
	}

	if s.Type != TypeObject {
		if len(s.Properties) > 0 || len(s.Required) > 0 || s.AdditionalProperties != nil {
			v.errf(CodeInvalidSchema, path, "properties/required/additionalProperties solo aplican a type object")
		}
		return
	}
	for _, name := range sortedKeys(s.Properties) {
		pp := path + pointer("properties", name)
		if strings.TrimSpace(name) == "" {
			v.errf(CodeInvalidSchema, pp, "nombre de propiedad vacío")
		}
		v.validateSchema(s.Properties[name], pp, depth+1)
	}
	seen := map[string]bool{}
	for k, r := range s.Required {
		if _, ok := s.Properties[r]; !ok {
			v.errf(CodeInvalidSchema, fmt.Sprintf("%s/required/%d", path, k), "required %q no existe en properties", r)
		}
		if seen[r] {
			v.errf(CodeDuplicate, fmt.Sprintf("%s/required/%d", path, k), "required %q duplicado", r)
		}
		seen[r] = true
	}
}

func enumValueMatches(t SchemaType, e any) bool {
	switch t {
	case TypeString:
		_, ok := e.(string)
		return ok
	case TypeBoolean:
		_, ok := e.(bool)
		return ok
	case TypeInteger, TypeNumber:
		var f float64
		switch n := e.(type) {
		case json.Number:
			var err error
			if f, err = n.Float64(); err != nil {
				return false
			}
		case float64:
			f = n
		case float32:
			f = float64(n)
		case int:
			f = float64(n)
		case int32:
			f = float64(n)
		case int64:
			f = float64(n)
		default:
			return false
		}
		return t == TypeNumber || f == float64(int64(f))
	case TypeAny:
		return true
	}
	return false
}

// --- warnings ---------------------------------------------------------------

func (v *validator) validateWarnings(ws Diagnostics) {
	for i, d := range ws {
		if !d.Severity.Valid() {
			v.errf(CodeInvalidValue, pointer("warnings", i, "severity"), "severity %q desconocida (error | warning | info)", d.Severity)
		}
		v.required(pointer("warnings", i, "code"), d.Code)
		v.required(pointer("warnings", i, "message"), d.Message)
	}
}
