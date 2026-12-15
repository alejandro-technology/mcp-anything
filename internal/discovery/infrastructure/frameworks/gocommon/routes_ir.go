package gocommon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

const maxToolNameLen = 64

var (
	pathPlaceholderRe = regexp.MustCompile(`\{([^{}/]+)\}`)
	nonAlnumDashRe    = regexp.MustCompile(`[^a-z0-9-]+`)
	versionSegRe      = regexp.MustCompile(`^v[0-9]+$`)
)

// HTTPMethodFromName maps Go framework route method names (GET/Get, POST/Post,
// PUT/Put, PATCH/Patch, DELETE/Delete, HEAD/Head, OPTIONS/Options) to shared.HTTPMethod.
func HTTPMethodFromName(name string) (shared.HTTPMethod, bool) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "GET":
		return shared.MethodGet, true
	case "POST":
		return shared.MethodPost, true
	case "PUT":
		return shared.MethodPut, true
	case "PATCH":
		return shared.MethodPatch, true
	case "DELETE":
		return shared.MethodDelete, true
	case "HEAD":
		return shared.MethodHead, true
	case "OPTIONS":
		return shared.MethodOptions, true
	default:
		return "", false
	}
}

// ParseGo122Pattern parses a net/http Go 1.22+ ServeMux pattern such as
// "GET /users/{id}", "POST /api/v1/items", or "/health".
func ParseGo122Pattern(pattern string) (method shared.HTTPMethod, path string, hasMethod bool) {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return "", "", false
	}
	fields := strings.Fields(p)
	if len(fields) >= 2 {
		if m, ok := HTTPMethodFromName(fields[0]); ok {
			method = m
			hasMethod = true
			p = strings.Join(fields[1:], " ")
		}
	}
	// Strip optional host prefix before first `/` (e.g. "example.com/users")
	if idx := strings.IndexByte(p, '/'); idx > 0 {
		p = p[idx:]
	}
	// Strip Go 1.22 exact-end anchor `{$}`
	p = strings.TrimSuffix(p, "{$}")
	return method, NormalizeRoutePath(p), hasMethod
}

// NormalizeRoutePath joins path fragments and normalizes Go router parameter
// styles (`:id`, `:id?`, `*filepath`, `{id}`, `{id:[0-9]+}`, `{id...}`) to `{id}`.
func NormalizeRoutePath(parts ...string) string {
	var segs []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		for _, raw := range strings.Split(p, "/") {
			raw = strings.TrimSpace(raw)
			if raw == "" || raw == "{$}" {
				continue
			}
			segs = append(segs, normalizeGoPathSeg(raw))
		}
	}
	if len(segs) == 0 {
		return "/"
	}
	return "/" + strings.Join(segs, "/")
}

func normalizeGoPathSeg(seg string) string {
	if strings.HasPrefix(seg, ":") {
		name := strings.TrimPrefix(seg, ":")
		if idx := strings.IndexAny(name, "{("); idx >= 0 {
			name = name[:idx]
		}
		name = strings.TrimSuffix(name, "?")
		name = strings.TrimSpace(name)
		if name == "" {
			return "{param}"
		}
		return "{" + name + "}"
	}
	if strings.HasPrefix(seg, "*") {
		name := strings.TrimSpace(strings.TrimPrefix(seg, "*"))
		if name == "" {
			return "{wildcard}"
		}
		return "{" + name + "}"
	}
	if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
		inner := strings.TrimSpace(seg[1 : len(seg)-1])
		inner = strings.TrimSuffix(inner, "...")
		if idx := strings.IndexByte(inner, ':'); idx >= 0 {
			inner = strings.TrimSpace(inner[:idx])
		}
		if inner == "" {
			return "{param}"
		}
		return "{" + inner + "}"
	}
	return seg
}

// ExtractPathPlaceholders returns unique `{param}` placeholder names in order.
func ExtractPathPlaceholders(path string) []string {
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

// ParamSpec describes an extracted Go endpoint parameter.
type ParamSpec struct {
	WireName    string
	ArgName     string
	In          shared.ParamLocation
	Required    bool
	Schema      *shared.SchemaNode
	Description string
	Line        int
}

// EndpointSpec represents a framework-agnostic extracted Go HTTP endpoint.
type EndpointSpec struct {
	Method             shared.HTTPMethod
	Path               string
	Group              string
	OperationHint      string
	Summary            string
	Description        string
	DescriptionSource  shared.DescriptionSource
	Params             []ParamSpec
	BodySchema         *shared.SchemaNode
	BodyDescription    string
	BodyRequired       bool
	ContentType        string
	RequiresBearerAuth bool
	RequiresAPIKeyAuth bool
	APIKeyHeader       string
	Deprecated         bool
	RelFile            string
	Line               int
}

// BuildOptions configures canonical IR construction for a local Go project.
type BuildOptions struct {
	Framework   string // "go-stdlib" | "gin" | "echo" | "fiber" | "chi"
	RootDir     string
	GoMod       *GoModInfo
	Port        int
	Endpoints   []EndpointSpec
	Warnings    shared.Diagnostics
	GeneratedAt time.Time
}

// BuildIR builds and validates a canonical IR v1.0 for a Go backend project.
func BuildIR(opts BuildOptions) (*shared.IR, error) {
	op := opts.Framework + ".analyze"
	cleanRoot := filepath.Clean(strings.TrimSpace(opts.RootDir))
	now := opts.GeneratedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}

	source := shared.SourceInfo{
		Type:       shared.SourceLocal,
		Location:   cleanRoot,
		SpecFormat: shared.SpecGoAST,
		Framework:  opts.Framework,
	}
	api := BuildAPIInfo(opts.GoMod, cleanRoot, opts.Port, opts.Framework)
	ir := shared.New(source, api, now)

	var warnings shared.Diagnostics
	warnings = append(warnings, opts.Warnings...)

	hasBearer := false
	hasAPIKey := false
	apiKeyHeader := "X-API-Key"
	for _, ep := range opts.Endpoints {
		if ep.RequiresBearerAuth {
			hasBearer = true
		}
		if ep.RequiresAPIKeyAuth {
			hasAPIKey = true
			if ep.APIKeyHeader != "" {
				apiKeyHeader = ep.APIKeyHeader
			}
		}
	}

	const bearerAuthID = "bearerAuth"
	const apiKeyAuthID = "apiKeyAuth"
	if hasBearer {
		ir.Auth = append(ir.Auth, shared.AuthScheme{
			ID:        bearerAuthID,
			Type:      shared.AuthBearer,
			In:        shared.AuthInHeader,
			ParamName: "Authorization",
			Scheme:    "Bearer",
			EnvVar:    BearerEnvVar(api.Name),
		})
	}
	if hasAPIKey {
		ir.Auth = append(ir.Auth, shared.AuthScheme{
			ID:        apiKeyAuthID,
			Type:      shared.AuthAPIKey,
			In:        shared.AuthInHeader,
			ParamName: apiKeyHeader,
			EnvVar:    APIKeyEnvVar(api.Name),
		})
	}

	usedToolNames := map[string]bool{}
	for _, ep := range opts.Endpoints {
		tool, tDiags := buildToolSpec(ep, usedToolNames, bearerAuthID, apiKeyAuthID)
		ir.Tools = append(ir.Tools, tool)
		warnings = append(warnings, tDiags...)
	}

	ir.API.Instructions = SynthesizeInstructions(ir)
	ir.API.InstructionsSource = shared.InstructionsSynthesized
	ir.Warnings = DeduplicateWarnings(warnings)

	if diags, err := ir.Validate(); err != nil {
		return nil, &shared.Error{
			Kind:        shared.KindInvalidIR,
			Op:          op,
			Message:     fmt.Sprintf("el IR generado por el analizador %s no supera la validación", opts.Framework),
			Diagnostics: diags,
		}
	}
	return ir, nil
}

// BuildAPIInfo constructs APIInfo from go.mod metadata and detected port.
func BuildAPIInfo(mod *GoModInfo, rootDir string, port int, framework string) shared.APIInfo {
	rawName := ""
	if mod != nil {
		rawName = mod.ShortName()
	}
	if rawName == "" {
		if abs, err := filepath.Abs(rootDir); err == nil {
			rawName = filepath.Base(abs)
		} else {
			rawName = filepath.Base(rootDir)
		}
	}
	name := NormalizeAPIName(rawName, framework+"-api")
	title := HumanizeTitle(rawName)
	if title == "" {
		title = HumanizeTitle(framework) + " API"
	}
	if port <= 0 {
		port = 8080
	}
	return shared.APIInfo{
		Name:        name,
		Title:       title,
		Version:     shared.DefaultAPIVersion,
		BaseURL:     fmt.Sprintf("http://localhost:%d", port),
		Description: fmt.Sprintf("MCP server generated from local Go (%s) project %s.", framework, title),
	}
}

func buildToolSpec(
	ep EndpointSpec,
	usedToolNames map[string]bool,
	bearerAuthID, apiKeyAuthID string,
) (shared.ToolSpec, shared.Diagnostics) {
	var diags shared.Diagnostics
	path := NormalizeRoutePath(ep.Path)
	group := NormalizeGroup(ep.Group, path)

	rawName := strings.TrimSpace(ep.OperationHint)
	baseName, truncated := NormalizeToolName(rawName, ep.Method, path)
	if truncated {
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeNameTruncated,
			Message:  fmt.Sprintf("tool name derived from %s %s exceeded %d chars; truncated to %q", ep.Method, path, maxToolNameLen, baseName),
			File:     ep.RelFile,
			Line:     ep.Line,
		})
	}
	toolName, collided := DisambiguateToolName(baseName, group, usedToolNames)
	if collided {
		diags = append(diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeNameCollision,
			Message:  fmt.Sprintf("tool name %q collided; renamed to %q", baseName, toolName),
			File:     ep.RelFile,
			Line:     ep.Line,
		})
	}

	placeholders := ExtractPathPlaceholders(path)
	placeholderSet := make(map[string]bool, len(placeholders))
	for _, ph := range placeholders {
		placeholderSet[ph] = true
	}

	props := map[string]*shared.SchemaNode{}
	reqSet := map[string]bool{}
	var bindings []shared.ParamBinding
	usedArgs := map[string]bool{}
	usedWire := map[string]bool{}
	boundPath := map[string]bool{}

	allocArg := func(preferred string, loc shared.ParamLocation) string {
		clean := CleanArgName(preferred, loc)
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

	for _, p := range ep.Params {
		if p.In == shared.ParamInBody {
			continue
		}
		schema := SanitizeSchema(p.Schema)
		if p.Description != "" && schema.Description == "" {
			schema.Description = p.Description
		}
		switch p.In {
		case shared.ParamInPath:
			if p.WireName == "" || !placeholderSet[p.WireName] {
				continue
			}
			wk := "path:" + p.WireName
			if usedWire[wk] {
				continue
			}
			usedWire[wk] = true
			boundPath[p.WireName] = true
			argName := allocArg(firstNonEmpty(p.ArgName, p.WireName), shared.ParamInPath)
			props[argName] = schema
			reqSet[argName] = true
			bindings = append(bindings, shared.ParamBinding{ArgName: argName, In: shared.ParamInPath, WireName: p.WireName})
		case shared.ParamInQuery:
			if p.WireName == "" {
				continue
			}
			wk := "query:" + p.WireName
			if usedWire[wk] {
				continue
			}
			usedWire[wk] = true
			argName := allocArg(firstNonEmpty(p.ArgName, p.WireName), shared.ParamInQuery)
			props[argName] = schema
			if p.Required {
				reqSet[argName] = true
			}
			bindings = append(bindings, shared.ParamBinding{ArgName: argName, In: shared.ParamInQuery, WireName: p.WireName})
		case shared.ParamInHeader:
			if p.WireName == "" || !shared.HeaderTokenPattern.MatchString(p.WireName) {
				continue
			}
			wk := "header:" + strings.ToLower(p.WireName)
			if usedWire[wk] {
				continue
			}
			usedWire[wk] = true
			argName := allocArg(firstNonEmpty(p.ArgName, p.WireName), shared.ParamInHeader)
			props[argName] = schema
			if p.Required {
				reqSet[argName] = true
			}
			bindings = append(bindings, shared.ParamBinding{ArgName: argName, In: shared.ParamInHeader, WireName: p.WireName})
		}
	}

	for _, ph := range placeholders {
		if boundPath[ph] {
			continue
		}
		boundPath[ph] = true
		argName := allocArg(ph, shared.ParamInPath)
		props[argName] = &shared.SchemaNode{Type: shared.TypeString, Description: fmt.Sprintf("Path parameter %s", ph)}
		reqSet[argName] = true
		bindings = append(bindings, shared.ParamBinding{ArgName: argName, In: shared.ParamInPath, WireName: ph})
	}

	contentType := shared.ContentTypeNone
	if ep.BodySchema != nil {
		bodySchema := SanitizeSchema(ep.BodySchema)
		if ep.BodyDescription != "" && bodySchema.Description == "" {
			bodySchema.Description = ep.BodyDescription
		}
		argName := allocArg("body", shared.ParamInBody)
		props[argName] = bodySchema
		if ep.BodyRequired {
			reqSet[argName] = true
		}
		bindings = append(bindings, shared.ParamBinding{ArgName: argName, In: shared.ParamInBody})
		contentType = ep.ContentType
		if contentType == "" {
			contentType = shared.ContentTypeJSON
		}
	}

	authIDs := []string{}
	if ep.RequiresBearerAuth {
		authIDs = append(authIDs, bearerAuthID)
	}
	if ep.RequiresAPIKeyAuth {
		authIDs = append(authIDs, apiKeyAuthID)
	}

	desc := strings.TrimSpace(ep.Description)
	if desc == "" {
		desc = fmt.Sprintf("%s %s — Executes %s", ep.Method, path, toolName)
	}
	summary := strings.TrimSpace(ep.Summary)
	if summary == "" {
		summary = fmt.Sprintf("%s %s", ep.Method, path)
	}
	descSource := ep.DescriptionSource
	if !descSource.Valid() {
		descSource = shared.DescriptionSynthesized
	}

	return shared.ToolSpec{
		Name:              toolName,
		Group:             group,
		Summary:           summary,
		Description:       desc,
		DescriptionSource: descSource,
		HTTP: shared.HTTPBinding{
			Method:      ep.Method,
			Path:        path,
			ContentType: contentType,
			Accept:      shared.ContentTypeJSON,
		},
		InputSchema: shared.SchemaNode{
			Type:       shared.TypeObject,
			Properties: props,
			Required:   sortedBoolKeys(reqSet),
		},
		ParamBindings: bindings,
		AuthIDs:       authIDs,
		Annotations:   InferAnnotations(ep.Method),
		Deprecated:    ep.Deprecated,
	}, diags
}

// InferAnnotations computes MCP annotations from the HTTP method.
func InferAnnotations(method shared.HTTPMethod) shared.ToolAnnotations {
	switch method {
	case shared.MethodGet, shared.MethodHead, shared.MethodOptions:
		return shared.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}
	case shared.MethodPut:
		return shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}
	case shared.MethodDelete:
		return shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: true, IdempotentHint: true, OpenWorldHint: true}
	default:
		return shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: true}
	}
}

// SynthesizeInstructions builds deterministic baseline instructions for the Go API.
func SynthesizeInstructions(ir *shared.IR) string {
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

// NormalizeAPIName produces a valid kebab-case api.name.
func NormalizeAPIName(raw, fallback string) string {
	k := ToKebab(raw)
	k = strings.Trim(nonAlnumDashRe.ReplaceAllString(k, "-"), "-")
	if len(k) > 60 {
		k = strings.TrimRight(k[:60], "-")
	}
	if k == "" || !shared.APINamePattern.MatchString(k) {
		return fallback
	}
	return k
}

// HumanizeTitle turns a slug into a readable title.
func HumanizeTitle(raw string) string {
	words := SplitWords(raw)
	if len(words) == 0 {
		return ""
	}
	for i, w := range words {
		if strings.EqualFold(w, "api") || strings.EqualFold(w, "mcp") || strings.EqualFold(w, "crud") || strings.EqualFold(w, "http") {
			words[i] = strings.ToUpper(w)
			continue
		}
		runes := []rune(strings.ToLower(w))
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}

// NormalizeGroup derives a valid group slug from an explicit hint or path.
func NormalizeGroup(raw, path string) string {
	if raw != "" && !strings.ContainsAny(raw, "{}") {
		if g := ToKebab(raw); shared.GroupPattern.MatchString(g) {
			return g
		}
	}
	var fallback string
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.ContainsAny(seg, "{}") {
			continue
		}
		g := ToKebab(seg)
		if !shared.GroupPattern.MatchString(g) {
			continue
		}
		if fallback == "" {
			fallback = g
		}
		if g == "api" || versionSegRe.MatchString(g) {
			continue
		}
		return g
	}
	if fallback != "" {
		return fallback
	}
	return "default"
}

// NormalizeToolName produces a valid snake_case MCP tool name (≤ 64 chars).
func NormalizeToolName(raw string, method shared.HTTPMethod, path string) (string, bool) {
	name := ToSnake(raw)
	if name == "" {
		name = SnakeFromPath(method, path)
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

// DisambiguateToolName guarantees uniqueness across all tools in an IR.
func DisambiguateToolName(base, group string, used map[string]bool) (string, bool) {
	if !used[base] {
		used[base] = true
		return base, false
	}
	if prefix := ToSnake(group); prefix != "" && !strings.HasPrefix(base, prefix+"_") {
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

// SnakeFromPath synthesizes a deterministic snake_case tool name from method + path.
func SnakeFromPath(method shared.HTTPMethod, path string) string {
	parts := []string{strings.ToLower(string(method))}
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			inner := ToSnake(strings.Trim(seg, "{}"))
			if inner != "" {
				parts = append(parts, "by", inner)
			}
			continue
		}
		if s := ToSnake(seg); s != "" {
			if (s == "api" || versionSegRe.MatchString(s)) && len(parts) == 1 {
				continue
			}
			parts = append(parts, s)
		}
	}
	if len(parts) == 1 {
		parts = append(parts, "root")
	}
	return strings.Join(parts, "_")
}

// CleanArgName sanitizes a parameter name into a valid identifier.
func CleanArgName(raw string, loc shared.ParamLocation) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		if loc == shared.ParamInBody {
			return "body"
		}
		return "param"
	}
	if strings.ContainsAny(s, "-. ") {
		s = ToSnake(s)
	}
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

// BearerEnvVar derives a SCREAMING_SNAKE_CASE bearer token env var from apiName.
func BearerEnvVar(apiName string) string {
	return envVarWithSuffix(apiName, "_BEARER_TOKEN", "API_BEARER_TOKEN")
}

// APIKeyEnvVar derives a SCREAMING_SNAKE_CASE API key env var from apiName.
func APIKeyEnvVar(apiName string) string {
	return envVarWithSuffix(apiName, "_API_KEY", "API_KEY")
}

func envVarWithSuffix(apiName, suffix, fallback string) string {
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
		return fallback
	}
	cand := prefix + suffix
	if !shared.EnvVarPattern.MatchString(cand) {
		return fallback
	}
	return cand
}

// ToKebab converts a string to kebab-case.
func ToKebab(s string) string { return strings.Join(SplitWords(s), "-") }

// ToSnake converts a string to snake_case.
func ToSnake(s string) string { return strings.Join(SplitWords(s), "_") }

// SplitWords splits identifiers into lowercase words.
func SplitWords(s string) []string {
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

// DeduplicateWarnings removes duplicate diagnostics preserving order.
func DeduplicateWarnings(in shared.Diagnostics) shared.Diagnostics {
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

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// SortEndpoints deterministically sorts endpoints by (RelFile, Line, Path, Method).
func SortEndpoints(eps []EndpointSpec) {
	sort.SliceStable(eps, func(i, j int) bool {
		if eps[i].RelFile != eps[j].RelFile {
			return eps[i].RelFile < eps[j].RelFile
		}
		if eps[i].Line != eps[j].Line {
			return eps[i].Line < eps[j].Line
		}
		if eps[i].Path != eps[j].Path {
			return eps[i].Path < eps[j].Path
		}
		return eps[i].Method < eps[j].Method
	})
}
