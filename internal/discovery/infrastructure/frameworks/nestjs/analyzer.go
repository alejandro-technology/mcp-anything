package nestjs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

const maxToolNameLen = 64

var (
	pathPlaceholderRe = regexp.MustCompile(`\{([^{}/]+)\}`)
	nonAlnumDashRe    = regexp.MustCompile(`[^a-z0-9-]+`)
)

// Analyzer implements discovery/domain.FrameworkAnalyzer for local NestJS
// repositories using pure-Go static analysis.
type Analyzer struct {
	now func() time.Time
}

// Option configures a NestJS Analyzer.
type Option func(*Analyzer)

// WithClock overrides the clock used for IR.GeneratedAt (useful in tests).
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer constructs the NestJS FrameworkAnalyzer adapter.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Name returns the canonical framework slug ("nestjs").
func (a *Analyzer) Name() string { return "nestjs" }

// Detect reports whether rootDir contains a NestJS project.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	return DetectProject(ctx, rootDir)
}

// Analyze inspects a NestJS project at rootDir and emits a validated IR v1.0.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	const op = "nestjs.analyze"

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}

	cleanRoot := filepath.Clean(strings.TrimSpace(rootDir))
	info, err := InspectProject(ctx, cleanRoot)
	if err != nil {
		return nil, err
	}

	endpoints, scanDiags, err := ScanControllers(ctx, cleanRoot, info)
	if err != nil {
		return nil, err
	}

	resolver, err := NewDTOResolver(cleanRoot)
	if err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "initialize DTO resolver")
	}

	for i := range endpoints {
		if endpoints[i].RequiresBearerAuth {
			continue
		}
		for _, g := range endpoints[i].GuardNames {
			if resolver.GuardRequiresBearerAuth(endpoints[i].File, g) {
				endpoints[i].RequiresBearerAuth = true
				break
			}
		}
	}

	source := shared.SourceInfo{
		Type:       shared.SourceLocalNestJS,
		Location:   cleanRoot,
		SpecFormat: shared.SpecNestJSAST,
		Framework:  a.Name(),
	}
	api := buildAPIInfo(info, cleanRoot)

	ir := shared.New(source, api, a.now())
	var warnings shared.Diagnostics
	warnings = append(warnings, scanDiags...)

	// Register bearer auth scheme if any endpoint requires bearer auth.
	hasBearer := false
	for _, ep := range endpoints {
		if ep.RequiresBearerAuth {
			hasBearer = true
			break
		}
	}
	const bearerAuthID = "bearerAuth"
	if hasBearer {
		ir.Auth = []shared.AuthScheme{
			{
				ID:        bearerAuthID,
				Type:      shared.AuthBearer,
				In:        shared.AuthInHeader,
				ParamName: "Authorization",
				Scheme:    "Bearer",
				EnvVar:    bearerEnvVar(api.Name),
			},
		}
	}

	usedToolNames := map[string]bool{}
	for _, ep := range endpoints {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
		}
		tool, toolDiags := buildToolSpec(ep, resolver, usedToolNames, bearerAuthID)
		ir.Tools = append(ir.Tools, tool)
		warnings = append(warnings, toolDiags...)
	}

	ir.API.Instructions = synthesizeInstructions(ir)
	ir.API.InstructionsSource = shared.InstructionsSynthesized
	ir.Warnings = deduplicateWarnings(warnings)

	if diags, err := ir.Validate(); err != nil {
		return nil, &shared.Error{
			Kind:        shared.KindInvalidIR,
			Op:          op,
			Message:     "el IR generado por el analizador NestJS no supera la validación",
			Diagnostics: diags,
		}
	}
	return ir, nil
}

// ---------------------------------------------------------------------------
// API metadata & instructions
// ---------------------------------------------------------------------------

func buildAPIInfo(info *ProjectInfo, rootDir string) shared.APIInfo {
	rawName := strings.TrimSpace(info.PackageName)
	if rawName == "" {
		abs, err := filepath.Abs(rootDir)
		if err == nil {
			rawName = filepath.Base(abs)
		} else {
			rawName = filepath.Base(rootDir)
		}
	}
	// Strip npm scope prefix (@org/pkg -> org-pkg) before kebab normalization.
	rawName = strings.TrimPrefix(rawName, "@")
	rawName = strings.ReplaceAll(rawName, "/", "-")

	name := normalizeAPIName(rawName)
	title := humanizeTitle(rawName)
	if title == "" {
		title = "NestJS API"
	}

	version := strings.TrimSpace(info.Version)
	if version == "" {
		version = shared.DefaultAPIVersion
	}

	port := info.Port
	if port <= 0 {
		port = 3000
	}
	baseURL := fmt.Sprintf("http://localhost:%d", port)

	description := strings.TrimSpace(info.Description)
	if description == "" {
		description = fmt.Sprintf("MCP server generated from local NestJS project %s.", title)
	}

	website := ""
	if isValidHTTPURL(info.Homepage) {
		website = strings.TrimSpace(info.Homepage)
	}

	return shared.APIInfo{
		Name:        name,
		Title:       title,
		Version:     version,
		BaseURL:     baseURL,
		Description: description,
		WebsiteURL:  website,
	}
}

func isValidHTTPURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func bearerEnvVar(apiName string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToUpper(apiName) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}
	prefix := strings.Trim(b.String(), "_")
	if prefix == "" || (prefix[0] >= '0' && prefix[0] <= '9') {
		return "API_BEARER_TOKEN"
	}
	candidate := prefix + "_BEARER_TOKEN"
	if !shared.EnvVarPattern.MatchString(candidate) {
		return "API_BEARER_TOKEN"
	}
	return candidate
}

func synthesizeInstructions(ir *shared.IR) string {
	groups := ir.Groups()
	hasDestructive := false
	for _, t := range ir.Tools {
		if t.Annotations.DestructiveHint {
			hasDestructive = true
			break
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Use this MCP server to interact with %s (%d tool(s)).", ir.API.Title, len(ir.Tools))
	if len(groups) > 0 {
		fmt.Fprintf(&b, " Available modules: %s.", strings.Join(groups, ", "))
	}
	if len(ir.Auth) > 0 {
		vars := make([]string, 0, len(ir.Auth))
		for _, a := range ir.Auth {
			vars = append(vars, a.EnvVar)
		}
		fmt.Fprintf(&b, " Authentication is configured via environment variable(s): %s.", strings.Join(vars, ", "))
	}
	if hasDestructive {
		b.WriteString(" Confirm with the user before executing destructive (DELETE) operations.")
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// ToolSpec construction
// ---------------------------------------------------------------------------

func buildToolSpec(
	ep ExtractedEndpoint,
	resolver *DTOResolver,
	usedToolNames map[string]bool,
	bearerAuthID string,
) (shared.ToolSpec, shared.Diagnostics) {
	var diags shared.Diagnostics

	group := normalizeGroup(ep.Group, ep.Path)
	rawToolName := controllerBaseSlug(ep.ControllerName) + "_" + ep.MethodName
	baseName, truncated := normalizeToolName(rawToolName, ep.HTTPMethod, ep.Path)
	if truncated {
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeNameTruncated,
			Message:  fmt.Sprintf("tool name derived from %s.%s exceeded %d chars; truncated to %q", ep.ControllerName, ep.MethodName, maxToolNameLen, baseName),
			File:     ep.RelFile,
			Line:     ep.Line,
		})
	}
	toolName, collided := disambiguateToolName(baseName, group, usedToolNames)
	if collided {
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeNameCollision,
			Message:  fmt.Sprintf("tool name %q collided; renamed to %q", baseName, toolName),
			File:     ep.RelFile,
			Line:     ep.Line,
		})
	}

	if ep.HasMultipart {
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeUnsupportedMultipart,
			Message:  fmt.Sprintf("%s.%s uses multipart/form-data (@UploadedFile / FileInterceptor), which is not natively supported by JSON MCP tools", ep.ControllerName, ep.MethodName),
			File:     ep.RelFile,
			Line:     ep.Line,
			Hint:     fmt.Sprintf("exclude %q with --exclude if this upload endpoint is not meant for agents", ep.Path),
		})
	}

	placeholders := extractPathPlaceholders(ep.Path)
	placeholderSet := make(map[string]bool, len(placeholders))
	for _, ph := range placeholders {
		placeholderSet[ph] = true
	}

	props := map[string]*shared.SchemaNode{}
	reqSet := map[string]bool{}
	bindings := make([]shared.ParamBinding, 0, len(ep.Params))

	usedArgs := map[string]bool{}
	usedWire := map[string]bool{}
	boundPath := map[string]bool{}

	allocArg := func(preferred string, loc shared.ParamLocation) string {
		clean := cleanArgName(preferred, loc)
		if !usedArgs[clean] {
			usedArgs[clean] = true
			return clean
		}
		withLoc := clean + "_" + string(loc)
		if !usedArgs[withLoc] {
			usedArgs[withLoc] = true
			return withLoc
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s_%d", clean, n)
			if !usedArgs[cand] {
				usedArgs[cand] = true
				return cand
			}
		}
	}

	var (
		hasBody           bool
		partialBodyProps  map[string]*shared.SchemaNode
		partialBodyReq    []string
		partialBodyReqSet map[string]bool
	)

	for _, p := range ep.Params {
		paramLine := p.Line
		if paramLine <= 0 {
			paramLine = ep.Line
		}

		var (
			schema *shared.SchemaNode
			pDiags shared.Diagnostics
		)
		if strings.TrimSpace(p.TypeExpr) != "" {
			schema, pDiags = resolver.ResolveType(ep.File, p.TypeExpr, paramLine)
			diags = append(diags, pDiags...)
		} else {
			if p.In == shared.ParamInBody {
				schema = &shared.SchemaNode{Type: shared.TypeAny}
			} else {
				schema = &shared.SchemaNode{Type: shared.TypeString}
			}
		}
		if schema == nil {
			schema = &shared.SchemaNode{Type: shared.TypeAny}
		}
		if p.EnumRef != "" && len(schema.Enum) == 0 {
			if enumNode, eDiags := resolver.ResolveType(ep.File, p.EnumRef, paramLine); enumNode != nil && len(enumNode.Enum) > 0 {
				schema.Type = enumNode.Type
				schema.Enum = enumNode.Enum
				diags = append(diags, eDiags...)
			}
		}
		if p.Description != "" && schema.Description == "" {
			schema.Description = p.Description
		}

		switch p.In {
		case shared.ParamInPath:
			if p.WireName != "" {
				if !placeholderSet[p.WireName] {
					diags = append(diags, shared.Diagnostic{
						Severity: shared.SeverityWarning,
						Code:     shared.CodePathParamMismatch,
						Message:  fmt.Sprintf("@Param(%q) does not appear in route %q; skipped", p.WireName, ep.Path),
						File:     ep.RelFile,
						Line:     paramLine,
					})
					continue
				}
				wireKey := "path:" + p.WireName
				if usedWire[wireKey] {
					continue
				}
				usedWire[wireKey] = true
				boundPath[p.WireName] = true
				argName := allocArg(p.WireName, shared.ParamInPath)
				props[argName] = schema
				reqSet[argName] = true
				bindings = append(bindings, shared.ParamBinding{
					ArgName:  argName,
					In:       shared.ParamInPath,
					WireName: p.WireName,
				})
			} else if schema.Type == shared.TypeObject && len(schema.Properties) > 0 {
				for _, k := range sortedMapKeys(schema.Properties) {
					if !placeholderSet[k] || usedWire["path:"+k] {
						continue
					}
					usedWire["path:"+k] = true
					boundPath[k] = true
					argName := allocArg(k, shared.ParamInPath)
					props[argName] = schema.Properties[k]
					reqSet[argName] = true
					bindings = append(bindings, shared.ParamBinding{
						ArgName:  argName,
						In:       shared.ParamInPath,
						WireName: k,
					})
				}
			}

		case shared.ParamInQuery:
			if p.WireName != "" {
				wireKey := "query:" + p.WireName
				if usedWire[wireKey] {
					continue
				}
				usedWire[wireKey] = true
				argName := allocArg(p.WireName, shared.ParamInQuery)
				props[argName] = schema
				if !p.Optional {
					reqSet[argName] = true
				}
				bindings = append(bindings, shared.ParamBinding{
					ArgName:  argName,
					In:       shared.ParamInQuery,
					WireName: p.WireName,
				})
			} else if schema.Type == shared.TypeObject && len(schema.Properties) > 0 {
				for _, k := range sortedMapKeys(schema.Properties) {
					wireKey := "query:" + k
					if usedWire[wireKey] {
						continue
					}
					usedWire[wireKey] = true
					argName := allocArg(k, shared.ParamInQuery)
					props[argName] = schema.Properties[k]
					if !p.Optional && schema.IsRequired(k) {
						reqSet[argName] = true
					}
					bindings = append(bindings, shared.ParamBinding{
						ArgName:  argName,
						In:       shared.ParamInQuery,
						WireName: k,
					})
				}
			} else if p.Name != "" {
				wireKey := "query:" + p.Name
				if !usedWire[wireKey] {
					usedWire[wireKey] = true
					argName := allocArg(p.Name, shared.ParamInQuery)
					props[argName] = schema
					isFreeFormQuery := schema.Type == shared.TypeObject && len(schema.Properties) == 0 && !p.ExplicitRequired
					if !p.Optional && !isFreeFormQuery {
						reqSet[argName] = true
					}
					bindings = append(bindings, shared.ParamBinding{
						ArgName:  argName,
						In:       shared.ParamInQuery,
						WireName: p.Name,
					})
				}
			}

		case shared.ParamInHeader:
			wireName := strings.TrimSpace(p.WireName)
			if wireName == "" {
				continue
			}
			if !shared.HeaderTokenPattern.MatchString(wireName) {
				diags = append(diags, shared.Diagnostic{
					Severity: shared.SeverityWarning,
					Code:     shared.CodeInvalidFormat,
					Message:  fmt.Sprintf("@Headers(%q) is not a valid HTTP header name; skipped", wireName),
					File:     ep.RelFile,
					Line:     paramLine,
				})
				continue
			}
			wireKey := "header:" + strings.ToLower(wireName)
			if usedWire[wireKey] {
				continue
			}
			usedWire[wireKey] = true
			preferred := p.Name
			if preferred == "" {
				preferred = wireName
			}
			argName := allocArg(preferred, shared.ParamInHeader)
			props[argName] = schema
			if !p.Optional && !isImplicitHTTPHeader(wireName) {
				reqSet[argName] = true
			}
			bindings = append(bindings, shared.ParamBinding{
				ArgName:  argName,
				In:       shared.ParamInHeader,
				WireName: wireName,
			})

		case shared.ParamInBody:
			if p.WireName != "" {
				if partialBodyProps == nil {
					partialBodyProps = map[string]*shared.SchemaNode{}
					partialBodyReqSet = map[string]bool{}
				}
				partialBodyProps[p.WireName] = schema
				if !p.Optional && !partialBodyReqSet[p.WireName] {
					partialBodyReqSet[p.WireName] = true
					partialBodyReq = append(partialBodyReq, p.WireName)
				}
				continue
			}
			if hasBody {
				diags = append(diags, shared.Diagnostic{
					Severity: shared.SeverityWarning,
					Code:     shared.CodePartialDTO,
					Message:  fmt.Sprintf("multiple @Body() parameters in %s.%s; only the first is bound", ep.ControllerName, ep.MethodName),
					File:     ep.RelFile,
					Line:     paramLine,
				})
				continue
			}
			hasBody = true
			argName := allocArg("body", shared.ParamInBody)
			props[argName] = schema
			if !p.Optional {
				reqSet[argName] = true
			}
			bindings = append(bindings, shared.ParamBinding{
				ArgName:  argName,
				In:       shared.ParamInBody,
				WireName: "",
			})
		}
	}

	// Emit synthetic body object when partial @Body('field') parameters were used.
	if !hasBody && len(partialBodyProps) > 0 {
		sort.Strings(partialBodyReq)
		hasBody = true
		argName := allocArg("body", shared.ParamInBody)
		props[argName] = &shared.SchemaNode{
			Type:       shared.TypeObject,
			Properties: partialBodyProps,
			Required:   partialBodyReq,
		}
		if len(partialBodyReq) > 0 {
			reqSet[argName] = true
		}
		bindings = append(bindings, shared.ParamBinding{
			ArgName:  argName,
			In:       shared.ParamInBody,
			WireName: "",
		})
	}

	// Guarantee path placeholder bijection by synthesizing any missing path param.
	for _, ph := range placeholders {
		if boundPath[ph] {
			continue
		}
		boundPath[ph] = true
		argName := allocArg(ph, shared.ParamInPath)
		props[argName] = &shared.SchemaNode{
			Type:        shared.TypeString,
			Description: fmt.Sprintf("Path parameter %s", ph),
		}
		reqSet[argName] = true
		bindings = append(bindings, shared.ParamBinding{
			ArgName:  argName,
			In:       shared.ParamInPath,
			WireName: ph,
		})
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodePartialDTO,
			Message:  fmt.Sprintf("route %q declares {%s} without a matching @Param(%q); synthesized string parameter", ep.Path, ph, ph),
			File:     ep.RelFile,
			Line:     ep.Line,
		})
	}

	required := make([]string, 0, len(reqSet))
	for k := range reqSet {
		required = append(required, k)
	}
	sort.Strings(required)

	contentType := shared.ContentTypeNone
	if hasBody {
		contentType = shared.ContentTypeJSON
	}

	authIDs := []string{}
	if ep.RequiresBearerAuth {
		authIDs = []string{bearerAuthID}
	}

	desc := strings.TrimSpace(ep.Description)
	if desc == "" {
		desc = fmt.Sprintf("%s %s — Executes %s", ep.HTTPMethod, ep.Path, toolName)
	}
	summary := strings.TrimSpace(ep.Summary)
	if summary == "" {
		summary = fmt.Sprintf("%s %s", ep.HTTPMethod, ep.Path)
	}
	descSource := ep.DescriptionSource
	if !descSource.Valid() {
		descSource = shared.DescriptionSynthesized
	}

	tool := shared.ToolSpec{
		Name:              toolName,
		Group:             group,
		Summary:           summary,
		Description:       desc,
		DescriptionSource: descSource,
		HTTP: shared.HTTPBinding{
			Method:      ep.HTTPMethod,
			Path:        ep.Path,
			ContentType: contentType,
			Accept:      shared.ContentTypeJSON,
		},
		InputSchema: shared.SchemaNode{
			Type:       shared.TypeObject,
			Properties: props,
			Required:   required,
		},
		ParamBindings: bindings,
		AuthIDs:       authIDs,
		Annotations:   inferAnnotations(ep.HTTPMethod),
		Deprecated:    ep.Deprecated,
	}
	return tool, diags
}

// ---------------------------------------------------------------------------
// Naming & normalization helpers (self-contained inside discovery/infrastructure)
// ---------------------------------------------------------------------------

func inferAnnotations(method shared.HTTPMethod) shared.ToolAnnotations {
	switch method {
	case shared.MethodGet, shared.MethodHead, shared.MethodOptions:
		return shared.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: false,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	case shared.MethodPut:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	case shared.MethodDelete:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: true,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	default:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  false,
			OpenWorldHint:   true,
		}
	}
}

func controllerBaseSlug(className string) string {
	s := strings.TrimSpace(className)
	if strings.HasSuffix(s, "Controller") && len(s) > len("Controller") {
		s = strings.TrimSuffix(s, "Controller")
	}
	return s
}

func normalizeAPIName(raw string) string {
	k := toKebab(raw)
	k = strings.Trim(nonAlnumDashRe.ReplaceAllString(k, "-"), "-")
	if len(k) > 60 {
		k = strings.TrimRight(k[:60], "-")
	}
	if k == "" || !shared.APINamePattern.MatchString(k) {
		return "nestjs-api"
	}
	return k
}

func humanizeTitle(raw string) string {
	words := splitWords(raw)
	if len(words) == 0 {
		return ""
	}
	for i, w := range words {
		if strings.EqualFold(w, "api") || strings.EqualFold(w, "mcp") || strings.EqualFold(w, "crud") || strings.EqualFold(w, "dto") {
			words[i] = strings.ToUpper(w)
			continue
		}
		runes := []rune(strings.ToLower(w))
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}

func normalizeGroup(raw, path string) string {
	if !strings.ContainsAny(raw, "{}") {
		if g := toKebab(raw); shared.GroupPattern.MatchString(g) {
			return g
		}
	}
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.ContainsAny(seg, "{}") {
			continue
		}
		if g := toKebab(seg); shared.GroupPattern.MatchString(g) {
			return g
		}
	}
	return "default"
}

func normalizeToolName(raw string, method shared.HTTPMethod, path string) (string, bool) {
	name := toSnake(raw)
	if name == "" {
		name = snakeFromPath(method, path)
	}
	if name == "" {
		name = "op"
	}
	if name[0] >= '0' && name[0] <= '9' {
		name = "op_" + name
	}
	truncated := false
	if len(name) > maxToolNameLen {
		name = truncateToolName(name)
		truncated = true
	}
	if !shared.ToolNamePattern.MatchString(name) {
		name = "op"
	}
	return name, truncated
}

func disambiguateToolName(base, group string, used map[string]bool) (string, bool) {
	if !used[base] {
		used[base] = true
		return base, false
	}
	if prefix := toSnake(group); prefix != "" && !strings.HasPrefix(base, prefix+"_") {
		cand := fitToolName(prefix+"_"+base, 0)
		if !used[cand] {
			used[cand] = true
			return cand, true
		}
	}
	for n := 2; ; n++ {
		cand := fitToolName(base, n)
		if !used[cand] {
			used[cand] = true
			return cand, true
		}
	}
}

func fitToolName(base string, suffixNum int) string {
	suffix := ""
	if suffixNum > 0 {
		suffix = "_" + strconv.Itoa(suffixNum)
	}
	if len(base)+len(suffix) <= maxToolNameLen {
		return base + suffix
	}
	if suffix == "" {
		return truncateToolName(base)
	}
	limit := maxToolNameLen - len(suffix)
	if limit < 1 {
		limit = 1
	}
	return strings.TrimRight(base[:limit], "_") + suffix
}

func truncateToolName(name string) string {
	sum := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(sum[:4])
	prefix := strings.TrimRight(name[:55], "_")
	if prefix == "" {
		prefix = "op"
	}
	return prefix + "_" + hash
}

func snakeFromPath(method shared.HTTPMethod, path string) string {
	parts := []string{strings.ToLower(string(method))}
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			inner := toSnake(strings.Trim(seg, "{}"))
			if inner != "" {
				parts = append(parts, "by", inner)
			}
			continue
		}
		if s := toSnake(seg); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "_")
}

func cleanArgName(raw string, loc shared.ParamLocation) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		if loc == shared.ParamInBody {
			return "body"
		}
		return "param"
	}
	// If it already contains hyphens (e.g. header "x-request-id"), normalize to camelCase or snake_case.
	if strings.ContainsAny(s, "-. ") {
		s = toSnake(s)
	}
	// Strip any non-identifier characters.
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		return string(loc) + "_param"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "p_" + out
	}
	return out
}

func toKebab(s string) string {
	return strings.Join(splitWords(s), "-")
}

func toSnake(s string) string {
	return strings.Join(splitWords(s), "_")
}

func splitWords(s string) []string {
	var words []string
	var cur []rune
	runes := []rune(s)

	flush := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}

	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if (unicode.IsLower(prev) || unicode.IsDigit(prev)) && unicode.IsUpper(r) {
				flush()
			} else if unicode.IsUpper(prev) && unicode.IsUpper(r) && nextLower {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func extractPathPlaceholders(path string) []string {
	matches := pathPlaceholderRe.FindAllStringSubmatch(path, -1)
	seen := map[string]bool{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func isImplicitHTTPHeader(wireName string) bool {
	switch strings.ToLower(strings.TrimSpace(wireName)) {
	case "user-agent", "accept-language", "referer", "referrer", "origin", "host", "accept", "x-forwarded-for", "x-real-ip":
		return true
	default:
		return false
	}
}

func deduplicateWarnings(in shared.Diagnostics) shared.Diagnostics {
	seen := map[string]bool{}
	out := shared.Diagnostics{}
	for _, d := range in {
		if d.Severity == "" {
			d.Severity = shared.SeverityWarning
		}
		if d.Code == "" {
			d.Code = shared.CodePartialDTO
		}
		if strings.TrimSpace(d.Message) == "" {
			continue
		}
		key := fmt.Sprintf("%s|%s|%s|%d|%s", d.Severity, d.Code, d.File, d.Line, d.Message)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}
