package fastify

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/jscommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer statically extracts Fastify routes into the canonical IR.
type Analyzer struct{ now func() time.Time }

// Option configures an Analyzer.
type Option func(*Analyzer)

// WithClock overrides the timestamp used in generated IRs.
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer creates a Fastify framework analyzer.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

func (a *Analyzer) Name() string { return "fastify" }

// Detect requires a Fastify dependency, no NestJS dependencies, and JS/TS sources.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	pkg, err := jscommon.ReadPackageJSON(rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if !pkg.HasDep("fastify") || pkg.HasAnyDep("@nestjs/core", "@nestjs/common") {
		return false, nil
	}
	files, err := jscommon.WalkSourceFiles(ctx, rootDir)
	if err != nil {
		return false, err
	}
	return len(files) > 0, nil
}

func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "fastify.analyze", err, "analysis canceled")
	}
	root, err := filepath.Abs(filepath.Clean(strings.TrimSpace(rootDir)))
	if err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, "fastify.analyze", err, "resolve project root")
	}
	files, err := jscommon.WalkSourceFiles(ctx, root)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "fastify.analyze", err, "walk source files")
	}
	pkg, err := jscommon.ReadPackageJSON(root)
	if err != nil && !os.IsNotExist(err) {
		return nil, shared.WrapErr(shared.KindIO, "fastify.analyze", err, "read package.json")
	}
	if err != nil {
		pkg = nil
	}
	endpoints, warnings, err := scanRoutes(ctx, root, files)
	if err != nil {
		return nil, err
	}
	ir, err := jscommon.BuildIR(jscommon.BuildOptions{
		Framework:   "fastify",
		RootDir:     root,
		Package:     pkg,
		Port:        jscommon.DetectPort(root, files, 3000),
		Endpoints:   endpoints,
		Warnings:    warnings,
		GeneratedAt: a.now(),
	})
	if err != nil {
		return nil, err
	}
	return ir, nil
}

type scanner struct {
	ctx       context.Context
	root      string
	files     []string
	modules   *jscommon.ModuleResolver
	schemas   *jscommon.SchemaResolver
	byImport  map[string]map[string]string
	seen      map[string]bool
	endpoints []jscommon.EndpointSpec
	warnings  shared.Diagnostics
}

func scanRoutes(ctx context.Context, root string, files []string) ([]jscommon.EndpointSpec, shared.Diagnostics, error) {
	s := &scanner{ctx: ctx, root: root, files: files, modules: jscommon.NewModuleResolver(root), schemas: jscommon.NewSchemaResolver(root), byImport: map[string]map[string]string{}, seen: map[string]bool{}}
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			return nil, nil, shared.WrapErr(shared.KindIO, "fastify.scan", err, "read source file %s", file)
		}
		bindings := jscommon.ParseImports(file, src)
		aliases := map[string]string{}
		for _, binding := range bindings {
			if target := s.modules.Resolve(file, binding.Module); target != "" {
				aliases[binding.LocalName] = target
			}
		}
		s.byImport[file] = aliases
	}
	imported := map[string]bool{}
	for _, aliases := range s.byImport {
		for _, target := range aliases {
			imported[target] = true
		}
	}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, shared.WrapErr(shared.KindInternal, "fastify.scan", err, "analysis canceled")
		}
		if imported[file] {
			continue
		}
		s.scanFile(file, "", false)
	}
	jscommon.SortEndpoints(s.endpoints)
	return s.endpoints, s.warnings, nil
}

func (s *scanner) scanFile(file, prefix string, inheritedAuth bool) {
	key := file + "|" + prefix + fmt.Sprint("|", inheritedAuth)
	if s.seen[key] || s.ctx.Err() != nil {
		return
	}
	s.seen[key] = true
	src, err := os.ReadFile(file)
	if err != nil {
		return
	}
	tokens := jscommon.Lex(file, src)
	fileAuth := inheritedAuth || hasAuthHook(tokens, src)
	for i := 0; i+2 < len(tokens); i++ {
		if tokens[i].Kind != jscommon.TokIdent || tokens[i+1].Kind != jscommon.TokDot || tokens[i+2].Kind != jscommon.TokIdent {
			continue
		}
		method := tokens[i+2].Text
		if method == "register" {
			open, _, ok := callOpen(tokens, i+3)
			if !ok {
				continue
			}
			args, closeIdx := jscommon.SplitCallArgs(src, tokens, open)
			if closeIdx < 0 || len(args) == 0 {
				continue
			}
			childPrefix := prefix
			if len(args) > 1 {
				if value := jscommon.ParseObjectLiteral(args[1].Raw)["prefix"]; value != "" {
					if p, ok := jscommon.ParseStringLiteral(value); ok {
						childPrefix = jscommon.NormalizeRoutePath(prefix, p)
					}
				}
			}
			plugin := strings.TrimSpace(args[0].Raw)
			if target := s.byImport[file][plugin]; target != "" {
				s.scanFile(target, childPrefix, fileAuth)
			} else if strings.Contains(plugin, "=>") || strings.HasPrefix(plugin, "async") || strings.HasPrefix(plugin, "function") {
				start := args[0].StartTok
				end := args[0].EndTok
				if start >= 0 && end <= len(tokens) {
					s.scanTokenRange(file, src, tokens, start, end, childPrefix, fileAuth)
				}
			}
			i = closeIdx
			continue
		}
		if _, ok := jscommon.HTTPMethodFromName(method); !ok {
			continue
		}
		open, generic, ok := callOpen(tokens, i+3)
		if !ok {
			continue
		}
		args, closeIdx := jscommon.SplitCallArgs(src, tokens, open)
		if closeIdx < 0 || len(args) == 0 {
			continue
		}
		var options map[string]string
		if len(args) > 1 && strings.HasPrefix(strings.TrimSpace(args[1].Raw), "{") {
			options = jscommon.ParseObjectLiteral(args[1].Raw)
		}
		s.addRoute(file, src, tokens, i, closeIdx, prefix, method, args, options, generic, fileAuth)
		i = closeIdx
	}
	// Full form: fastify.route({ method, url, ... }).
	for i := 0; i+2 < len(tokens); i++ {
		if tokens[i].Kind != jscommon.TokIdent || tokens[i+1].Kind != jscommon.TokDot || tokens[i+2].Text != "route" {
			continue
		}
		open, _, ok := callOpen(tokens, i+3)
		if !ok {
			continue
		}
		args, closeIdx := jscommon.SplitCallArgs(src, tokens, open)
		if closeIdx < 0 || len(args) == 0 {
			continue
		}
		route := jscommon.ParseObjectLiteral(args[0].Raw)
		methods := []string{}
		if raw := route["method"]; strings.HasPrefix(strings.TrimSpace(raw), "[") {
			methods, _ = jscommon.ParseStringArray(raw)
		} else if m, ok := jscommon.ParseStringLiteral(raw); ok {
			methods = []string{m}
		}
		url, _ := jscommon.ParseStringLiteral(route["url"])
		if url == "" {
			continue
		}
		for _, m := range methods {
			if _, ok := jscommon.HTTPMethodFromName(m); !ok {
				continue
			}
			s.addRoute(file, src, tokens, i, closeIdx, prefix, m, []jscommon.CallArg{{Raw: quoteURL(url)}, {Raw: args[0].Raw}}, route, "", fileAuth)
		}
		i = closeIdx
	}
}

func (s *scanner) scanTokenRange(file string, src []byte, tokens []jscommon.Token, start, end int, prefix string, inheritedAuth bool) {
	// Plugin callback bodies are scanned with a lexer slice. Calls retain their original byte offsets.
	for i := start; i+2 < end; i++ {
		if tokens[i].Kind != jscommon.TokIdent || tokens[i+1].Kind != jscommon.TokDot || tokens[i+2].Kind != jscommon.TokIdent {
			continue
		}
		method := tokens[i+2].Text
		if method == "register" {
			open, _, ok := callOpen(tokens, i+3)
			if !ok || open >= end {
				continue
			}
			args, closeIdx := jscommon.SplitCallArgs(src, tokens, open)
			if closeIdx < 0 || closeIdx >= end || len(args) == 0 {
				continue
			}
			childPrefix := prefix
			if len(args) > 1 {
				if raw := jscommon.ParseObjectLiteral(args[1].Raw)["prefix"]; raw != "" {
					if value, ok := jscommon.ParseStringLiteral(raw); ok {
						childPrefix = jscommon.NormalizeRoutePath(prefix, value)
					}
				}
			}
			plugin := strings.TrimSpace(args[0].Raw)
			if target := s.byImport[file][plugin]; target != "" {
				s.scanFile(target, childPrefix, inheritedAuth)
			} else if strings.Contains(plugin, "=>") || strings.HasPrefix(plugin, "async") || strings.HasPrefix(plugin, "function") {
				s.scanTokenRange(file, src, tokens, args[0].StartTok, args[0].EndTok, childPrefix, inheritedAuth)
			}
			i = closeIdx
			continue
		}
		if _, ok := jscommon.HTTPMethodFromName(method); !ok {
			continue
		}
		open, generic, ok := callOpen(tokens, i+3)
		if !ok || open >= end {
			continue
		}
		args, closeIdx := jscommon.SplitCallArgs(src, tokens, open)
		if closeIdx < 0 || closeIdx >= end || len(args) == 0 {
			continue
		}
		var options map[string]string
		if len(args) > 1 && strings.HasPrefix(strings.TrimSpace(args[1].Raw), "{") {
			options = jscommon.ParseObjectLiteral(args[1].Raw)
		}
		s.addRoute(file, src, tokens, i, closeIdx, prefix, method, args, options, generic, inheritedAuth || hasAuthHook(tokens[start:end], src))
		i = closeIdx
	}
}

func callOpen(tokens []jscommon.Token, pos int) (open int, generic string, ok bool) {
	i := pos
	if i < len(tokens) && tokens[i].Kind == jscommon.TokLAngle {
		end := jscommon.MatchClose(tokens, i, jscommon.TokLAngle, jscommon.TokRAngle)
		if end < 0 {
			return 0, "", false
		}
		generic = strings.TrimSpace(tokensRaw(tokens, i+1, end))
		i = end + 1
	}
	if i >= len(tokens) || tokens[i].Kind != jscommon.TokLParen {
		return 0, "", false
	}
	return i, generic, true
}

func tokensRaw(tokens []jscommon.Token, start, end int) string {
	if start < 0 || end <= start || end > len(tokens) {
		return ""
	}
	// Token text preserves enough type syntax for the TS resolver; whitespace is immaterial.
	var b strings.Builder
	for _, token := range tokens[start:end] {
		b.WriteString(token.Text)
	}
	return b.String()
}

func (s *scanner) addRoute(file string, src []byte, tokens []jscommon.Token, start, close int, prefix, method string, args []jscommon.CallArg, options map[string]string, generic string, inheritedAuth bool) {
	verb, ok := jscommon.HTTPMethodFromName(method)
	if !ok {
		return
	}
	url, ok := jscommon.ParseStringLiteral(args[0].Raw)
	if !ok {
		return
	}
	path := jscommon.NormalizeRoutePath(prefix, url)
	line := tokens[start].Line
	rel, _ := filepath.Rel(s.root, file)
	rel = filepath.ToSlash(rel)
	ep := jscommon.EndpointSpec{Method: verb, Path: path, Group: jscommon.NormalizeGroup("", path), RelFile: rel, Line: line, DescriptionSource: shared.DescriptionSynthesized}
	if raw, ok := options["schema"]; ok {
		schema := jscommon.ParseObjectLiteral(raw)
		if d, ok := jscommon.ParseStringLiteral(schema["description"]); ok && strings.TrimSpace(d) != "" {
			ep.Description = d
			ep.DescriptionSource = shared.DescriptionSpec
		}
		if summary, ok := jscommon.ParseStringLiteral(schema["summary"]); ok && strings.TrimSpace(summary) != "" {
			ep.Summary = summary
			if ep.Description == "" {
				ep.Description = summary
			}
			ep.DescriptionSource = shared.DescriptionSpec
		}
		for _, spec := range []struct {
			key string
			loc shared.ParamLocation
		}{{"querystring", shared.ParamInQuery}, {"params", shared.ParamInPath}, {"headers", shared.ParamInHeader}} {
			if rawSchema := strings.TrimSpace(schema[spec.key]); rawSchema != "" {
				node, _ := s.schemas.ParseJSONSchemaObject(file, rawSchema)
				if node != nil && node.Type == shared.TypeObject {
					for _, name := range sortedSchemaKeys(node.Properties) {
						ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: name, ArgName: name, In: spec.loc, Required: spec.loc == shared.ParamInPath || node.IsRequired(name), Schema: node.Properties[name]})
					}
				}
			}
		}
		if bodyRaw := strings.TrimSpace(schema["body"]); bodyRaw != "" {
			ep.BodySchema, _ = s.schemas.ParseJSONSchemaObject(file, bodyRaw)
			ep.BodyRequired = verb == shared.MethodPost || verb == shared.MethodPut || verb == shared.MethodPatch
			ep.ContentType = shared.ContentTypeJSON
		}
	}
	if generic != "" {
		genericFields := jscommon.ParseObjectLiteral(typescriptSeparators(generic))
		for _, spec := range []struct {
			key string
			loc shared.ParamLocation
		}{{"Querystring", shared.ParamInQuery}, {"Params", shared.ParamInPath}, {"Headers", shared.ParamInHeader}} {
			if _, exists := optionsSchema(options, spec.key); exists {
				continue
			}
			rawType := strings.TrimSpace(genericFields[spec.key])
			if rawType == "" {
				continue
			}
			node, _ := s.schemas.ResolveTSType(file, rawType, line)
			if node != nil && node.Type == shared.TypeObject {
				for _, name := range sortedSchemaKeys(node.Properties) {
					ep.Params = append(ep.Params, jscommon.ParamSpec{WireName: name, ArgName: name, In: spec.loc, Required: spec.loc == shared.ParamInPath || node.IsRequired(name), Schema: node.Properties[name]})
				}
			}
		}
		if _, hasBody := optionsSchema(options, "Body"); !hasBody {
			if rawType := strings.TrimSpace(genericFields["Body"]); rawType != "" {
				ep.BodySchema, _ = s.schemas.ResolveTSType(file, rawType, line)
				ep.BodyRequired = verb == shared.MethodPost || verb == shared.MethodPut || verb == shared.MethodPatch
				ep.ContentType = shared.ContentTypeJSON
			}
		}
	}
	if ep.Description == "" {
		if doc := jscommon.PrecedingJSDoc(tokens, start); doc != "" {
			info := jscommon.ParseJSDoc(doc)
			ep.Description = info.Description
			ep.Summary = info.Summary
			ep.DescriptionSource = shared.DescriptionJSDoc
		}
	}
	if ep.Description == "" {
		ep.Description = fmt.Sprintf("%s %s", verb, path)
	}
	if ep.Summary == "" {
		ep.Summary = fmt.Sprintf("%s %s", verb, path)
	}
	ep.RequiresBearerAuth = inheritedAuth || isAuthHook(options["preHandler"]) || isAuthHook(options["onRequest"])
	s.endpoints = append(s.endpoints, ep)
}

func optionsSchema(options map[string]string, key string) (string, bool) {
	fields := jscommon.ParseObjectLiteral(options["schema"])
	value, ok := fields[strings.ToLower(key)]
	return value, ok
}

func sortedSchemaKeys(m map[string]*shared.SchemaNode) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func hasAuthHook(tokens []jscommon.Token, src []byte) bool {
	for i := 0; i+5 < len(tokens); i++ {
		if tokens[i].Text != "addHook" || tokens[i+1].Kind != jscommon.TokLParen {
			continue
		}
		args, _ := jscommon.SplitCallArgs(src, tokens, i+1)
		if len(args) >= 2 && strings.Contains(args[0].Raw, "onRequest") && isAuthHook(args[1].Raw) {
			return true
		}
	}
	return false
}

func isAuthHook(raw string) bool {
	lower := strings.ToLower(raw)
	for _, name := range []string{"authenticate", "verifyjwt", "requireauth", "authguard"} {
		if strings.Contains(lower, name) {
			return true
		}
	}
	return false
}

func quoteURL(raw string) string { return "'" + strings.ReplaceAll(raw, "'", "\\'") + "'" }

func typescriptSeparators(raw string) string {
	var b strings.Builder
	parens, braces, brackets, angles := 0, 0, 0, 0
	var quote byte
	escape := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if quote != 0 {
			b.WriteByte(c)
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
			b.WriteByte(c)
			continue
		}
		switch c {
		case '(':
			parens++
		case ')':
			parens--
		case '{':
			braces++
		case '}':
			braces--
		case '[':
			brackets++
		case ']':
			brackets--
		case '<':
			angles++
		case '>':
			if angles > 0 {
				angles--
			}
		case ';':
			if parens == 0 && braces <= 1 && brackets == 0 && angles == 0 {
				b.WriteByte(',')
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}
