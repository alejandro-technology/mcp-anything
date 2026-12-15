package express

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/jscommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

type sourceFile struct {
	path, rel string
	src       []byte
	tokens    []jscommon.Token
	imports   []jscommon.ImportBinding
	defs      map[string]string
	global    map[string][]string
	routers   map[string]bool
}

type rawRoute struct {
	file       *sourceFile
	owner      string
	path       string
	method     shared.HTTPMethod
	args       []jscommon.CallArg
	line       int
	jsdoc      string
	chainIndex int
}

type mount struct {
	from       *sourceFile
	target     string
	prefix     string
	middleware []string
}

var (
	queryDotRE     = regexp.MustCompile(`\b(?:req|request)\s*\.\s*query\s*\.\s*([A-Za-z_$][\w$]*)`)
	queryIndexRE   = regexp.MustCompile(`\b(?:req|request)\s*\.\s*query\s*\[\s*['"]([^'"]+)['"]\s*\]`)
	queryDestruct  = regexp.MustCompile(`(?:const|let|var)\s*\{([^}]+)\}\s*=\s*(?:req|request)\s*\.\s*query`)
	bodyDestruct   = regexp.MustCompile(`(?:const|let|var)\s*\{([^}]+)\}\s*=\s*(?:req|request)\s*\.\s*body`)
	headerCallRE   = regexp.MustCompile(`\b(?:req|request)\s*\.\s*header\s*\(\s*['"]([^'"]+)['"]`)
	headerIndexRE  = regexp.MustCompile(`\b(?:req|request)\s*\.\s*headers\s*\[\s*['"]([^'"]+)['"]\s*\]`)
	bodyCastRE     = regexp.MustCompile(`(?:req|request)\s*\.\s*body\s+as\s+([A-Za-z_$][\w$]*(?:\s*<[^;]+>)?)`)
	parseBodyRE    = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*\.\s*(?:safeParse|parse)\s*\(\s*(?:req|request)\s*\.\s*body\s*\)`)
	parseQueryRE   = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*\.\s*(?:safeParse|parse)\s*\(\s*(?:req|request)\s*\.\s*query\s*\)`)
	validatorBody  = regexp.MustCompile(`(?i)(?:validateBody|validate)\s*\(\s*([A-Za-z_$][\w$]*)`)
	validatorQuery = regexp.MustCompile(`(?i)validateQuery\s*\(\s*([A-Za-z_$][\w$]*)`)
)

func scanEndpoints(ctx context.Context, root string, paths []string) ([]jscommon.EndpointSpec, error) {
	files := make(map[string]*sourceFile, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindInternal, "express.scan", err, "analysis canceled")
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, shared.WrapErr(shared.KindIO, "express.scan", err, "read source file %s", path)
		}
		rel, _ := filepath.Rel(root, path)
		f := &sourceFile{path: path, rel: filepath.ToSlash(rel), src: src, tokens: jscommon.Lex(path, src), imports: jscommon.ParseImports(path, src), defs: indexHandlers(src, path), global: map[string][]string{}, routers: map[string]bool{}}
		files[path] = f
	}
	resolver := jscommon.NewModuleResolver(root)
	for _, f := range files {
		indexRouterVariables(f)
		for _, binding := range f.imports {
			target := resolver.Resolve(f.path, binding.Module)
			if files[target] != nil && looksLikeRouter(files[target]) {
				f.routers[binding.LocalName] = true
			}
		}
	}
	var routes []rawRoute
	var mounts []mount
	for _, path := range paths {
		f := files[path]
		foundRoutes, foundMounts := extractFileRoutes(f)
		routes = append(routes, foundRoutes...)
		mounts = append(mounts, foundMounts...)
	}

	mountTargets := map[string]bool{}
	for i := range mounts {
		m := &mounts[i]
		for _, binding := range m.from.imports {
			if binding.LocalName != m.target {
				continue
			}
			if target := resolver.Resolve(m.from.path, binding.Module); target != "" && files[target] != nil {
				m.target = target
				mountTargets[target] = true
				break
			}
		}
	}

	// Each file receives every deterministic mount prefix that reaches it.
	type reach struct {
		prefix     string
		middleware []string
	}
	reaches := map[string][]reach{}
	var walk func(string, string, []string, map[string]bool)
	walk = func(file, prefix string, middleware []string, visited map[string]bool) {
		key := file + "|" + prefix + "|" + strings.Join(middleware, ",")
		if visited[key] {
			return
		}
		visited[key] = true
		reaches[file] = append(reaches[file], reach{prefix: prefix, middleware: middleware})
		for _, m := range mounts {
			if m.from.path != file {
				continue
			}
			target, ok := m.target, m.target != ""
			if !ok || files[target] == nil {
				continue
			}
			walk(target, jscommon.NormalizeRoutePath(prefix, m.prefix), append(append([]string{}, middleware...), m.middleware...), visited)
		}
	}
	for _, path := range paths {
		if !mountTargets[path] {
			walk(path, "", nil, map[string]bool{})
		}
	}
	// Unreachable modules may still be legitimate independent entrypoints.
	for _, path := range paths {
		if len(reaches[path]) == 0 {
			walk(path, "", nil, map[string]bool{})
		}
	}

	// Router-level use(middleware) is scoped to the named router instance.
	for _, route := range routes {
		for _, h := range route.file.global[route.owner] {
			route.args = append([]jscommon.CallArg{{Raw: h}}, route.args...)
		}
	}

	schemaResolver := jscommon.NewSchemaResolver(root)
	var endpoints []jscommon.EndpointSpec
	seen := map[string]bool{}
	for _, route := range routes {
		mountsForRoute := reaches[route.file.path]
		if len(mountsForRoute) == 0 {
			mountsForRoute = []reach{{}}
		}
		for _, r := range mountsForRoute {
			fullPath := jscommon.NormalizeRoutePath(r.prefix, route.path)
			key := route.file.rel + "|" + fullPath + "|" + string(route.method) + "|" + strconv.Itoa(route.line)
			if seen[key] {
				continue
			}
			seen[key] = true
			endpoints = append(endpoints, buildEndpoint(route, fullPath, r.middleware, schemaResolver)...)
		}
	}
	jscommon.SortEndpoints(endpoints)
	return endpoints, nil
}

func extractFileRoutes(f *sourceFile) ([]rawRoute, []mount) {
	var routes []rawRoute
	var mounts []mount
	for i := 0; i+3 < len(f.tokens); i++ {
		if f.tokens[i].Kind != jscommon.TokIdent || f.tokens[i+1].Kind != jscommon.TokDot || f.tokens[i+2].Kind != jscommon.TokIdent || f.tokens[i+3].Kind != jscommon.TokLParen {
			continue
		}
		owner, name, open := f.tokens[i].Text, strings.ToLower(f.tokens[i+2].Text), i+3
		args, close := jscommon.SplitCallArgs(f.src, f.tokens, open)
		if close < 0 {
			continue
		}
		if name == "use" {
			pathPrefix, middleware, targets := parseUseArgs(f, args)
			if pathPrefix == "" && len(targets) == 0 && len(middleware) > 0 {
				f.global[owner] = append(f.global[owner], middleware...)
			}
			for _, target := range targets {
				mounts = append(mounts, mount{from: f, target: target, prefix: pathPrefix, middleware: middleware})
			}
			i = close
			continue
		}
		if name == "route" && len(args) > 0 {
			path, ok := jscommon.ParseStringLiteral(args[0].Raw)
			if !ok {
				i = close
				continue
			}
			chain := close + 1
			for chain+3 < len(f.tokens) && f.tokens[chain].Kind == jscommon.TokDot && f.tokens[chain+1].Kind == jscommon.TokIdent && f.tokens[chain+2].Kind == jscommon.TokLParen {
				method, ok := jscommon.HTTPMethodFromName(f.tokens[chain+1].Text)
				if !ok {
					break
				}
				chainedArgs, chainClose := jscommon.SplitCallArgs(f.src, f.tokens, chain+2)
				if chainClose < 0 {
					break
				}
				routes = append(routes, rawRoute{file: f, owner: owner, path: path, method: method, args: chainedArgs, line: f.tokens[i].Line, jsdoc: jscommon.CleanJSDoc(jscommon.PrecedingJSDoc(f.tokens, i)), chainIndex: chain})
				chain = chainClose + 1
			}
			i = close
			continue
		}
		method, ok := jscommon.HTTPMethodFromName(name)
		if !ok || len(args) == 0 {
			continue
		}
		path, ok := jscommon.ParseStringLiteral(args[0].Raw)
		if !ok {
			continue
		}
		routes = append(routes, rawRoute{file: f, owner: owner, path: path, method: method, args: args[1:], line: f.tokens[i].Line, jsdoc: jscommon.CleanJSDoc(jscommon.PrecedingJSDoc(f.tokens, i))})
		i = close
	}
	return routes, mounts
}

func parseUseArgs(f *sourceFile, args []jscommon.CallArg) (string, []string, []string) {
	var prefix string
	start := 0
	if len(args) > 0 {
		if path, ok := jscommon.ParseStringLiteral(args[0].Raw); ok {
			prefix, start = path, 1
		}
	}
	var middleware, targets []string
	for _, arg := range args[start:] {
		raw := strings.TrimSpace(arg.Raw)
		if isSimpleIdentifier(raw) && f.routers[raw] {
			targets = append(targets, raw)
		} else {
			middleware = append(middleware, raw)
		}
	}
	return prefix, middleware, targets
}

func indexRouterVariables(f *sourceFile) {
	for i := 0; i+4 < len(f.tokens); i++ {
		if (f.tokens[i].Text != "const" && f.tokens[i].Text != "let" && f.tokens[i].Text != "var") || f.tokens[i+1].Kind != jscommon.TokIdent {
			continue
		}
		name := f.tokens[i+1].Text
		for j := i + 2; j < len(f.tokens) && f.tokens[j].Kind != jscommon.TokSemi && f.tokens[j].Kind != jscommon.TokEOF; j++ {
			if f.tokens[j].Text == "Router" && j+1 < len(f.tokens) && f.tokens[j+1].Kind == jscommon.TokLParen {
				f.routers[name] = true
				break
			}
			if f.tokens[j].Line > f.tokens[i+1].Line+1 {
				break
			}
		}
	}
}

func looksLikeRouter(f *sourceFile) bool {
	for i := 0; i+1 < len(f.tokens); i++ {
		if f.tokens[i].Kind != jscommon.TokDot || f.tokens[i+1].Kind != jscommon.TokIdent {
			continue
		}
		if _, ok := jscommon.HTTPMethodFromName(f.tokens[i+1].Text); ok || f.tokens[i+1].Text == "route" || f.tokens[i+1].Text == "use" {
			return true
		}
	}
	return false
}

func buildEndpoint(route rawRoute, path string, mountMiddleware []string, resolver *jscommon.SchemaResolver) []jscommon.EndpointSpec {
	joined := strings.Builder{}
	var middleware []string
	for _, arg := range route.args {
		joined.WriteString(arg.Raw)
		joined.WriteByte('\n')
		middleware = append(middleware, arg.Raw)
	}
	for _, m := range mountMiddleware {
		middleware = append(middleware, m)
	}
	for _, handler := range route.args {
		for name, body := range route.file.defs {
			if containsIdentifier(handler.Raw, name) {
				joined.WriteByte('\n')
				joined.WriteString(body)
			}
		}
	}
	raw := joined.String()
	line := route.line
	ep := jscommon.EndpointSpec{
		Method: route.method, Path: path, Group: "", OperationHint: handlerHint(route.args),
		Line: line, RelFile: route.file.rel, DescriptionSource: shared.DescriptionSynthesized,
	}
	if route.jsdoc != "" {
		ep.Description = route.jsdoc
		ep.Summary = firstLine(route.jsdoc)
		ep.DescriptionSource = shared.DescriptionJSDoc
	} else if desc := referencedJSDoc(route); desc != "" {
		ep.Description = desc
		ep.Summary = firstLine(desc)
		ep.DescriptionSource = shared.DescriptionJSDoc
	}
	ep.RequiresBearerAuth = hasAuth(middleware)
	for _, name := range jscommon.ExtractPathPlaceholders(jscommon.NormalizeRoutePath(path)) {
		ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: name, ArgName: name, In: shared.ParamInPath, Required: true, Schema: &shared.SchemaNode{Type: shared.TypeString}, Line: line})
	}
	querySchema := findSchema(raw, validatorQuery, parseQueryRE)
	if querySchema != "" {
		node, _ := resolver.ResolveZodExpr(route.file.path, querySchema, line)
		appendObjectParams(&ep, node, shared.ParamInQuery)
	}
	queryNames := map[string]bool{}
	for _, match := range queryDotRE.FindAllStringSubmatch(raw, -1) {
		queryNames[match[1]] = true
	}
	for _, match := range queryIndexRE.FindAllStringSubmatch(raw, -1) {
		queryNames[match[1]] = true
	}
	for _, match := range queryDestruct.FindAllStringSubmatch(raw, -1) {
		for _, field := range strings.Split(match[1], ",") {
			if n := destructuredName(field); n != "" {
				queryNames[n] = true
			}
		}
	}
	for _, name := range extractRequestGeneric(raw, 3) { // Query generic is fourth Request argument.
		if name != "" {
			node, _ := resolver.ResolveTSType(route.file.path, name, line)
			appendObjectParams(&ep, node, shared.ParamInQuery)
		}
	}
	queryKeys := sortedBoolKeys(queryNames)
	for _, name := range queryKeys {
		if hasParam(&ep, shared.ParamInQuery, name) {
			continue
		}
		ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: name, ArgName: name, In: shared.ParamInQuery, Schema: &shared.SchemaNode{Type: shared.TypeAny}, Line: line})
	}

	for _, match := range headerCallRE.FindAllStringSubmatch(raw, -1) {
		appendHeader(&ep, match[1], line)
	}
	for _, match := range headerIndexRE.FindAllStringSubmatch(raw, -1) {
		appendHeader(&ep, match[1], line)
	}

	bodySchema := findSchema(raw, validatorBody, parseBodyRE)
	if bodySchema != "" {
		ep.BodySchema, _ = resolver.ResolveZodExpr(route.file.path, bodySchema, line)
	}
	if ep.BodySchema == nil {
		for _, name := range extractRequestGeneric(raw, 2) { // Body is third Request generic.
			if name != "" {
				ep.BodySchema, _ = resolver.ResolveTSType(route.file.path, name, line)
				break
			}
		}
	}
	if ep.BodySchema == nil {
		if match := bodyCastRE.FindStringSubmatch(raw); len(match) > 1 {
			ep.BodySchema, _ = resolver.ResolveTSType(route.file.path, match[1], line)
		}
	}
	if ep.BodySchema == nil {
		for _, match := range bodyDestruct.FindAllStringSubmatch(raw, -1) {
			body := &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}
			for _, field := range strings.Split(match[1], ",") {
				name := destructuredName(field)
				if name != "" {
					body.Properties[name] = &shared.SchemaNode{Type: shared.TypeAny}
					body.Required = append(body.Required, name)
				}
			}
			if len(body.Properties) > 0 {
				ep.BodySchema = body
				break
			}
		}
	}
	if ep.BodySchema != nil {
		ep.BodyRequired = true
		ep.ContentType = shared.ContentTypeJSON
	}
	return []jscommon.EndpointSpec{ep}
}

func appendObjectParams(ep *jscommon.EndpointSpec, node *shared.SchemaNode, loc shared.ParamLocation) {
	if node == nil || node.Type != shared.TypeObject {
		return
	}
	keys := make([]string, 0, len(node.Properties))
	for key := range node.Properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if hasParam(ep, loc, key) {
			continue
		}
		ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: key, ArgName: key, In: loc, Required: node.IsRequired(key), Schema: node.Properties[key], Line: ep.Line})
	}
}

func findSchema(raw string, validators, parsed *regexp.Regexp) string {
	for _, re := range []*regexp.Regexp{validators, parsed} {
		if re == nil {
			continue
		}
		if match := re.FindStringSubmatch(raw); len(match) > 1 {
			return match[1]
		}
	}
	return ""
}

func extractRequestGeneric(raw string, arg int) []string {
	var out []string
	for pos := 0; pos < len(raw); {
		i := strings.Index(raw[pos:], "Request<")
		if i < 0 {
			break
		}
		i += pos + len("Request<")
		depth, end := 1, i
		for end < len(raw) && depth > 0 {
			if raw[end] == '<' {
				depth++
			} else if raw[end] == '>' {
				depth--
			}
			end++
		}
		if depth != 0 {
			break
		}
		parts := jscommon.SplitTopLevel(raw[i:end-1], ',')
		if arg < len(parts) && strings.TrimSpace(parts[arg]) != "" {
			out = append(out, strings.TrimSpace(parts[arg]))
		}
		pos = end
	}
	return out
}

func indexHandlers(src []byte, file string) map[string]string {
	tokens := jscommon.Lex(file, src)
	defs := map[string]string{}
	for i := 0; i+2 < len(tokens); i++ {
		if tokens[i].Text == "function" && tokens[i+1].Kind == jscommon.TokIdent {
			paren := -1
			for j := i + 2; j < len(tokens) && tokens[j].Kind != jscommon.TokEOF; j++ {
				if tokens[j].Kind == jscommon.TokLParen {
					paren = j
					break
				}
			}
			if paren < 0 {
				continue
			}
			paramEnd := jscommon.MatchClose(tokens, paren, jscommon.TokLParen, jscommon.TokRParen)
			for j := paramEnd + 1; j > 0 && j < len(tokens) && tokens[j].Kind != jscommon.TokEOF; j++ {
				if tokens[j].Kind == jscommon.TokLBrace {
					if end := jscommon.MatchClose(tokens, j, jscommon.TokLBrace, jscommon.TokRBrace); end > j {
						defs[tokens[i+1].Text] = string(src[tokens[i].Start:tokens[end].End])
						i = end
					}
					break
				}
			}
		}
		if (tokens[i].Text == "const" || tokens[i].Text == "let" || tokens[i].Text == "var") && tokens[i+1].Kind == jscommon.TokIdent {
			name := tokens[i+1].Text
			for j := i + 2; j+1 < len(tokens) && tokens[j].Kind != jscommon.TokSemi && tokens[j].Kind != jscommon.TokEOF; j++ {
				if tokens[j].Kind == jscommon.TokArrow {
					for k := j + 1; k < len(tokens) && tokens[k].Kind != jscommon.TokEOF; k++ {
						if tokens[k].Kind == jscommon.TokLBrace {
							if end := jscommon.MatchClose(tokens, k, jscommon.TokLBrace, jscommon.TokRBrace); end > k {
								defs[name] = string(src[tokens[i].Start:tokens[end].End])
							}
							break
						}
						if tokens[k].Line > tokens[j].Line+30 {
							break
						}
					}
					break
				}
			}
		}
	}
	return defs
}

func referencedJSDoc(route rawRoute) string {
	for _, arg := range route.args {
		for i, token := range route.file.tokens {
			if token.Kind == jscommon.TokIdent && containsIdentifier(arg.Raw, token.Text) {
				if jsdoc := jscommon.PrecedingJSDoc(route.file.tokens, i); jsdoc != "" {
					return jscommon.CleanJSDoc(jsdoc)
				}
			}
		}
	}
	return ""
}

func handlerHint(args []jscommon.CallArg) string {
	if len(args) == 0 {
		return ""
	}
	last := strings.TrimSpace(args[len(args)-1].Raw)
	if isSimpleIdentifier(last) {
		return last
	}
	return ""
}

func hasAuth(values []string) bool {
	for _, value := range values {
		low := strings.ToLower(value)
		for _, term := range []string{"auth", "jwt", "bearer", "protect", "token"} {
			if strings.Contains(low, term) {
				return true
			}
		}
	}
	return false
}

func appendHeader(ep *jscommon.EndpointSpec, name string, line int) {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "authorization" || low == "content-type" || low == "accept" || low == "user-agent" || hasParam(ep, shared.ParamInHeader, low) {
		return
	}
	ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: name, ArgName: name, In: shared.ParamInHeader, Schema: &shared.SchemaNode{Type: shared.TypeString}, Line: line})
}

func hasParam(ep *jscommon.EndpointSpec, loc shared.ParamLocation, name string) bool {
	for _, param := range ep.Params {
		if param.In == loc && strings.EqualFold(param.WireName, name) {
			return true
		}
	}
	return false
}

func destructuredName(field string) string {
	field = strings.TrimSpace(field)
	if i := strings.Index(field, ":"); i >= 0 {
		field = strings.TrimSpace(field[:i])
	}
	field = strings.TrimSuffix(field, "?")
	if isSimpleIdentifier(field) {
		return field
	}
	return ""
}

func isSimpleIdentifier(s string) bool {
	if s == "" || !(s[0] == '_' || s[0] == '$' || s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func containsIdentifier(raw, name string) bool {
	if name == "" {
		return false
	}
	return regexp.MustCompile(`(^|[^\w$])` + regexp.QuoteMeta(name) + `([^\w$]|$)`).MatchString(raw)
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func sortedBoolKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
