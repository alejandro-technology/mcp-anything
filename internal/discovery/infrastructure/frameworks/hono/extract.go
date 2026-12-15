package hono

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/jscommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var defaultAuthFuncs = map[string]bool{
	"bearerAuth":     true,
	"jwt":            true,
	"authMiddleware": true,
	"requireAuth":    true,
}

type appRef struct {
	name     string
	basePath string
	file     string
	line     int
}

type useDef struct {
	receiver string
	pattern  string
	line     int
	auth     bool
}

type mountDef struct {
	receiver string
	prefix   string
	child    string
	line     int
}

type routeDef struct {
	receiver string
	method   string
	path     string
	line     int
	jsdoc    string
	args     []jscommon.CallArg
}

type fileModel struct {
	path           string
	rel            string
	src            []byte
	tokens         []jscommon.Token
	imports        []jscommon.ImportBinding
	apps           map[string]*appRef
	uses           []useDef
	mounts         []mountDef
	routes         []routeDef
	exports        map[string]string
	handlers       map[string]string
	handlerDocs    map[string]string
	authFuncs      map[string]bool
	validatorFuncs map[string]bool
	honoCtors      map[string]bool
}

type reqAccess struct {
	kind string
	name string
}

type nodeKey struct {
	file string
	name string
}

type nodeInfo struct {
	key nodeKey
	fm  *fileModel
	app *appRef
}

type resolvedMount struct {
	prefix string
	child  nodeKey
	line   int
}

// extractEndpoints parses all JS/TS source files, resolves sub-app mounts, and
// emits framework-agnostic EndpointSpecs for jscommon.BuildIR.
func extractEndpoints(
	ctx context.Context,
	rootDir string,
	files []string,
	resolver *jscommon.SchemaResolver,
) ([]jscommon.EndpointSpec, shared.Diagnostics, error) {
	var warnings shared.Diagnostics
	models := make([]*fileModel, 0, len(files))
	modelByPath := make(map[string]*fileModel, len(files))

	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, shared.WrapErr(shared.KindInternal, "hono.analyze", err, "analysis canceled")
		}
		src, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, shared.WrapErr(shared.KindIO, "hono.analyze", err, "read source file")
		}
		fm := parseFileModel(rootDir, f, src)
		models = append(models, fm)
		modelByPath[filepath.Clean(f)] = fm
	}

	modules := jscommon.NewModuleResolver(rootDir)

	nodes := map[nodeKey]*nodeInfo{}
	for _, fm := range models {
		for name, app := range fm.apps {
			key := nodeKey{file: fm.path, name: name}
			nodes[key] = &nodeInfo{key: key, fm: fm, app: app}
		}
	}

	mounted := map[nodeKey]bool{}
	mountsByParent := map[nodeKey][]resolvedMount{}

	for _, fm := range models {
		for _, m := range fm.mounts {
			parentKey := nodeKey{file: fm.path, name: m.receiver}
			if _, ok := nodes[parentKey]; !ok {
				continue
			}
			childKey, ok := resolveMountChild(fm, m.child, modelByPath, modules)
			if !ok {
				warnings = append(warnings, jscommon.FormatWarning(
					shared.CodePartialDTO, fm.rel, m.line,
					"could not resolve Hono sub-app %q mounted at %q", m.child, m.prefix,
				))
				continue
			}
			if _, ok := nodes[childKey]; !ok {
				continue
			}
			mounted[childKey] = true
			mountsByParent[parentKey] = append(mountsByParent[parentKey], resolvedMount{
				prefix: m.prefix,
				child:  childKey,
				line:   m.line,
			})
		}
	}

	// Roots: every app instance not mounted into another app, in deterministic order.
	var roots []nodeKey
	for _, fm := range models {
		names := make([]string, 0, len(fm.apps))
		for name := range fm.apps {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			key := nodeKey{file: fm.path, name: name}
			if !mounted[key] {
				roots = append(roots, key)
			}
		}
	}

	var endpoints []jscommon.EndpointSpec
	active := map[nodeKey]bool{}

	var visit func(key nodeKey, prefix string, inheritedAuth []string)
	visit = func(key nodeKey, prefix string, inheritedAuth []string) {
		if active[key] {
			return
		}
		node := nodes[key]
		if node == nil {
			return
		}
		active[key] = true
		defer delete(active, key)

		curPrefix := joinPath(prefix, node.app.basePath)

		authPatterns := make([]string, 0, len(inheritedAuth)+len(node.fm.uses))
		authPatterns = append(authPatterns, inheritedAuth...)
		for _, u := range node.fm.uses {
			if u.receiver != node.app.name || !u.auth {
				continue
			}
			if u.pattern == "*" {
				authPatterns = append(authPatterns, joinPath(curPrefix, "*"))
			} else {
				authPatterns = append(authPatterns, joinPath(curPrefix, u.pattern))
			}
		}

		for _, rd := range node.fm.routes {
			if rd.receiver != node.app.name {
				continue
			}
			fullPath := joinPath(curPrefix, rd.path)
			ep := buildEndpoint(node.fm, rd, fullPath, authPatterns, resolver, &warnings)
			endpoints = append(endpoints, ep)
		}

		for _, m := range mountsByParent[key] {
			child := nodes[m.child]
			if child == nil {
				continue
			}
			childPrefix := joinPath(curPrefix, m.prefix)
			visit(m.child, childPrefix, authPatterns)
		}
	}

	for _, root := range roots {
		visit(root, "", nil)
	}

	return endpoints, warnings, nil
}

func resolveMountChild(
	fm *fileModel,
	childIdent string,
	models map[string]*fileModel,
	modules *jscommon.ModuleResolver,
) (nodeKey, bool) {
	if _, ok := fm.apps[childIdent]; ok {
		return nodeKey{file: fm.path, name: childIdent}, true
	}
	for _, imp := range fm.imports {
		if imp.LocalName != childIdent {
			continue
		}
		targetPath := modules.Resolve(fm.path, imp.Module)
		if targetPath == "" {
			continue
		}
		targetPath = filepath.Clean(targetPath)
		targetModel, ok := models[targetPath]
		if !ok {
			continue
		}
		if imp.ImportedName == "default" {
			if local, ok := targetModel.exports["default"]; ok {
				if _, ok := targetModel.apps[local]; ok {
					return nodeKey{file: targetPath, name: local}, true
				}
			}
			if _, ok := targetModel.apps[childIdent]; ok {
				return nodeKey{file: targetPath, name: childIdent}, true
			}
			if len(targetModel.apps) == 1 {
				for name := range targetModel.apps {
					return nodeKey{file: targetPath, name: name}, true
				}
			}
			continue
		}
		if local, ok := targetModel.exports[imp.ImportedName]; ok {
			if _, ok := targetModel.apps[local]; ok {
				return nodeKey{file: targetPath, name: local}, true
			}
		}
		if _, ok := targetModel.apps[imp.ImportedName]; ok {
			return nodeKey{file: targetPath, name: imp.ImportedName}, true
		}
	}
	return nodeKey{}, false
}

func buildEndpoint(
	fm *fileModel,
	rd routeDef,
	fullPath string,
	authPatterns []string,
	resolver *jscommon.SchemaResolver,
	warnings *shared.Diagnostics,
) jscommon.EndpointSpec {
	method, _ := jscommon.HTTPMethodFromName(rd.method)
	normPath := jscommon.NormalizeRoutePath(fullPath)

	ep := jscommon.EndpointSpec{
		Method:            method,
		Path:              normPath,
		DescriptionSource: shared.DescriptionSynthesized,
		RelFile:           fm.rel,
		Line:              rd.line,
	}

	docRaw := rd.jsdoc
	applyJSDoc := func(raw string) {
		if raw == "" {
			return
		}
		info := jscommon.ParseJSDoc(raw)
		if strings.TrimSpace(info.Description) == "" {
			return
		}
		ep.Description = info.Description
		ep.Summary = info.Summary
		ep.DescriptionSource = shared.DescriptionJSDoc
	}
	applyJSDoc(docRaw)

	covered := map[string]bool{}
	var handlerBodies []string

	for _, arg := range rd.args {
		raw := strings.TrimSpace(arg.Raw)
		if raw == "" {
			continue
		}
		if target, schemaExpr, ok := parseValidatorCall(raw, fm.validatorFuncs); ok {
			applyValidator(&ep, target, schemaExpr, fm.path, rd.line, resolver, warnings, covered)
			continue
		}
		if isInlineHandler(raw) {
			handlerBodies = append(handlerBodies, raw)
			continue
		}
		if isAuthExpr(raw, fm.authFuncs) {
			ep.RequiresBearerAuth = true
			continue
		}
		if isSimpleIdentifier(raw) {
			if body, ok := fm.handlers[raw]; ok {
				handlerBodies = append(handlerBodies, body)
			}
			if docRaw == "" {
				if hd := fm.handlerDocs[raw]; hd != "" {
					docRaw = hd
					applyJSDoc(hd)
				}
			}
		}
	}

	for _, pat := range authPatterns {
		if pathMatchesPattern(pat, normPath) {
			ep.RequiresBearerAuth = true
			break
		}
	}

	for _, body := range handlerBodies {
		for _, acc := range extractReqAccesses(body) {
			applyReqAccess(&ep, acc, rd.line, covered)
		}
	}

	return ep
}

func applyValidator(
	ep *jscommon.EndpointSpec,
	target string,
	schemaExpr string,
	file string,
	line int,
	resolver *jscommon.SchemaResolver,
	warnings *shared.Diagnostics,
	covered map[string]bool,
) {
	node, diags := resolver.ResolveZodExpr(file, schemaExpr, line)
	if warnings != nil {
		*warnings = append(*warnings, diags...)
	}
	switch target {
	case "json":
		ep.BodySchema = node
		ep.BodyRequired = true
		ep.ContentType = shared.ContentTypeJSON
	case "form":
		ep.BodySchema = node
		ep.BodyRequired = true
		ep.ContentType = shared.ContentTypeMultipart
	case "query", "param", "header":
		var loc shared.ParamLocation
		switch target {
		case "query":
			loc = shared.ParamInQuery
		case "param":
			loc = shared.ParamInPath
		case "header":
			loc = shared.ParamInHeader
		}
		if node == nil || node.Type != shared.TypeObject || len(node.Properties) == 0 {
			return
		}
		keys := make([]string, 0, len(node.Properties))
		for k := range node.Properties {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := node.Properties[k]
			required := node.IsRequired(k)
			if loc == shared.ParamInPath {
				required = true
			}
			desc := ""
			if child != nil {
				desc = child.Description
			}
			ep.Params = append(ep.Params, jscommon.ParamSpec{
				WireName:    k,
				ArgName:     k,
				In:          loc,
				Required:    required,
				Schema:      child,
				Description: desc,
				Line:        line,
			})
			covered[coveredKey(loc, k)] = true
		}
	}
}

func applyReqAccess(ep *jscommon.EndpointSpec, acc reqAccess, line int, covered map[string]bool) {
	var loc shared.ParamLocation
	var required bool
	switch acc.kind {
	case "query":
		loc = shared.ParamInQuery
	case "param":
		loc = shared.ParamInPath
		required = true
	case "header":
		loc = shared.ParamInHeader
	default:
		return
	}
	key := coveredKey(loc, acc.name)
	if covered[key] {
		return
	}
	covered[key] = true
	ep.Params = append(ep.Params, jscommon.ParamSpec{
		WireName: acc.name,
		ArgName:  acc.name,
		In:       loc,
		Required: required,
		Schema:   &shared.SchemaNode{Type: shared.TypeString},
		Line:     line,
	})
}

func coveredKey(loc shared.ParamLocation, wire string) string {
	if loc == shared.ParamInHeader {
		wire = strings.ToLower(wire)
	}
	return string(loc) + "|" + wire
}

func parseFileModel(rootDir, file string, src []byte) *fileModel {
	rel, err := filepath.Rel(rootDir, file)
	if err != nil {
		rel = file
	}
	rel = filepath.ToSlash(rel)
	fm := &fileModel{
		path:           filepath.Clean(file),
		rel:            rel,
		src:            src,
		tokens:         jscommon.Lex(file, src),
		imports:        jscommon.ParseImports(file, src),
		apps:           map[string]*appRef{},
		exports:        map[string]string{},
		handlers:       map[string]string{},
		handlerDocs:    map[string]string{},
		authFuncs:      map[string]bool{},
		validatorFuncs: map[string]bool{},
		honoCtors:      map[string]bool{},
	}
	fm.initImportFuncs()
	fm.scanAppVars()
	fm.scanDecls()
	fm.scanCalls()
	return fm
}

func (fm *fileModel) initImportFuncs() {
	fm.honoCtors["Hono"] = true
	fm.validatorFuncs["zValidator"] = true
	for name := range defaultAuthFuncs {
		fm.authFuncs[name] = true
	}
	for _, imp := range fm.imports {
		lowerMod := strings.ToLower(imp.Module)
		if imp.ImportedName == "Hono" || (lowerMod == "hono" && imp.ImportedName == "default") {
			fm.honoCtors[imp.LocalName] = true
		}
		if strings.Contains(lowerMod, "bearer-auth") || strings.HasSuffix(lowerMod, "/jwt") || lowerMod == "hono/jwt" {
			fm.authFuncs[imp.LocalName] = true
		}
		if defaultAuthFuncs[imp.ImportedName] {
			fm.authFuncs[imp.LocalName] = true
		}
		if strings.Contains(lowerMod, "zod-validator") || imp.ImportedName == "zValidator" {
			fm.validatorFuncs[imp.LocalName] = true
		}
	}
}

func (fm *fileModel) scanAppVars() {
	tokens := fm.tokens
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.Kind != jscommon.TokIdent {
			continue
		}
		if t.Text != "const" && t.Text != "let" && t.Text != "var" {
			continue
		}
		if i+1 >= len(tokens) || tokens[i+1].Kind != jscommon.TokIdent {
			continue
		}
		name := tokens[i+1].Text
		eq := findEquals(tokens, i+2)
		if eq < 0 {
			continue
		}
		valStart := eq + 1
		valEnd := scanExprEnd(tokens, valStart)
		if valEnd <= valStart {
			continue
		}

		isApp := false
		base := ""
		j := valStart
		if tokens[j].Kind == jscommon.TokIdent && tokens[j].Text == "new" &&
			j+1 < valEnd && tokens[j+1].Kind == jscommon.TokIdent {
			ctor := tokens[j+1].Text
			if (fm.honoCtors[ctor] || ctor == "Hono") && j+2 < valEnd && tokens[j+2].Kind == jscommon.TokLParen {
				isApp = true
				closeParen := jscommon.MatchClose(tokens, j+2, jscommon.TokLParen, jscommon.TokRParen)
				if closeParen > 0 {
					base = basePathAfterHono(fm.src, tokens, closeParen, valEnd)
				}
			}
		} else if tokens[j].Kind == jscommon.TokIdent {
			recv := tokens[j].Text
			if _, ok := fm.apps[recv]; ok &&
				j+3 < valEnd && tokens[j+1].Kind == jscommon.TokDot &&
				tokens[j+2].Kind == jscommon.TokIdent && tokens[j+2].Text == "basePath" &&
				tokens[j+3].Kind == jscommon.TokLParen {
				isApp = true
				base = firstStringArg(fm.src, tokens, j+3)
			}
		}

		if isApp {
			if _, exists := fm.apps[name]; !exists {
				fm.apps[name] = &appRef{
					name:     name,
					basePath: base,
					file:     fm.path,
					line:     t.Line,
				}
			}
		}
	}
}

func (fm *fileModel) scanDecls() {
	tokens := fm.tokens
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.Kind != jscommon.TokIdent {
			continue
		}
		switch t.Text {
		case "export":
			if i+1 < len(tokens) && tokens[i+1].Kind == jscommon.TokIdent && tokens[i+1].Text == "default" {
				if i+2 < len(tokens) && tokens[i+2].Kind == jscommon.TokIdent {
					fm.exports["default"] = tokens[i+2].Text
				}
			} else if i+1 < len(tokens) && tokens[i+1].Kind == jscommon.TokIdent {
				next := tokens[i+1].Text
				if (next == "const" || next == "let" || next == "var") && i+2 < len(tokens) && tokens[i+2].Kind == jscommon.TokIdent {
					name := tokens[i+2].Text
					if _, ok := fm.apps[name]; ok {
						fm.exports[name] = name
					}
				}
			} else if i+1 < len(tokens) && tokens[i+1].Kind == jscommon.TokLBrace {
				closeIdx := jscommon.MatchClose(tokens, i+1, jscommon.TokLBrace, jscommon.TokRBrace)
				if closeIdx > i+1 {
					for j := i + 2; j < closeIdx; j++ {
						if tokens[j].Kind != jscommon.TokIdent {
							continue
						}
						local := tokens[j].Text
						exported := local
						k := j + 1
						if k+1 < closeIdx && tokens[k].Kind == jscommon.TokIdent && tokens[k].Text == "as" &&
							tokens[k+1].Kind == jscommon.TokIdent {
							exported = tokens[k+1].Text
							j = k + 1
						}
						if _, ok := fm.apps[local]; ok {
							fm.exports[exported] = local
						}
					}
				}
			}

		case "function":
			if i+1 >= len(tokens) || tokens[i+1].Kind != jscommon.TokIdent {
				continue
			}
			name := tokens[i+1].Text
			j := i + 2
			for j < len(tokens) && tokens[j].Kind != jscommon.TokLParen && tokens[j].Kind != jscommon.TokEOF {
				j++
			}
			if j >= len(tokens) || tokens[j].Kind != jscommon.TokLParen {
				continue
			}
			closeP := jscommon.MatchClose(tokens, j, jscommon.TokLParen, jscommon.TokRParen)
			if closeP < 0 {
				continue
			}
			b := closeP + 1
			for b < len(tokens) && tokens[b].Kind != jscommon.TokLBrace && tokens[b].Kind != jscommon.TokSemi && tokens[b].Kind != jscommon.TokEOF {
				b++
			}
			if b >= len(tokens) || tokens[b].Kind != jscommon.TokLBrace {
				continue
			}
			closeB := jscommon.MatchClose(tokens, b, jscommon.TokLBrace, jscommon.TokRBrace)
			if closeB <= b {
				continue
			}
			body := string(fm.src[tokens[b].Start:tokens[closeB].End])
			if _, exists := fm.handlers[name]; !exists {
				fm.handlers[name] = body
			}
			if _, exists := fm.handlerDocs[name]; !exists {
				if doc := jscommon.PrecedingJSDoc(tokens, i); doc != "" {
					fm.handlerDocs[name] = doc
				}
			}

		case "const", "let", "var":
			if i+1 >= len(tokens) || tokens[i+1].Kind != jscommon.TokIdent {
				continue
			}
			name := tokens[i+1].Text
			eq := findEquals(tokens, i+2)
			if eq < 0 {
				continue
			}
			valStart := eq + 1
			valEnd := scanExprEnd(tokens, valStart)
			if valEnd <= valStart {
				continue
			}
			raw := strings.TrimSpace(string(fm.src[tokens[valStart].Start:tokens[valEnd-1].End]))
			if isFunctionExpr(raw) {
				if _, exists := fm.handlers[name]; !exists {
					fm.handlers[name] = raw
				}
				if _, exists := fm.handlerDocs[name]; !exists {
					if doc := jscommon.PrecedingJSDoc(tokens, i); doc != "" {
						fm.handlerDocs[name] = doc
					}
				}
			}
		}
	}
}

func (fm *fileModel) scanCalls() {
	tokens := fm.tokens
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind != jscommon.TokIdent {
			continue
		}
		recv := tokens[i].Text
		if _, ok := fm.apps[recv]; !ok {
			continue
		}
		if i+2 >= len(tokens) || tokens[i+1].Kind != jscommon.TokDot || tokens[i+2].Kind != jscommon.TokIdent {
			continue
		}
		j := i + 1
		lastClose := i
		first := true
		for j+2 < len(tokens) &&
			tokens[j].Kind == jscommon.TokDot &&
			tokens[j+1].Kind == jscommon.TokIdent &&
			tokens[j+2].Kind == jscommon.TokLParen {
			method := tokens[j+1].Text
			lparen := j + 2
			args, closeIdx := jscommon.SplitCallArgs(fm.src, tokens, lparen)
			if closeIdx < 0 {
				break
			}
			receiverTok := -1
			if first {
				receiverTok = i
			}
			fm.handleCall(recv, method, args, receiverTok, tokens[i].Line)
			first = false
			lastClose = closeIdx
			j = closeIdx + 1
		}
		if lastClose > i {
			i = lastClose
		}
	}
}

func (fm *fileModel) handleCall(receiver, method string, args []jscommon.CallArg, receiverTok, line int) {
	switch method {
	case "get", "post", "put", "patch", "delete", "head", "options":
		if len(args) == 0 {
			return
		}
		path, ok := jscommon.ParseStringLiteral(args[0].Raw)
		if !ok {
			return
		}
		jsdoc := ""
		if receiverTok >= 0 && receiverTok < len(fm.tokens) {
			jsdoc = jscommon.PrecedingJSDoc(fm.tokens, receiverTok)
		}
		fm.routes = append(fm.routes, routeDef{
			receiver: receiver,
			method:   method,
			path:     path,
			line:     line,
			jsdoc:    jsdoc,
			args:     args[1:],
		})

	case "route":
		if len(args) < 2 {
			return
		}
		prefix, ok := jscommon.ParseStringLiteral(args[0].Raw)
		if !ok {
			return
		}
		child := strings.TrimSpace(args[1].Raw)
		if !isSimpleIdentifier(child) {
			return
		}
		fm.mounts = append(fm.mounts, mountDef{
			receiver: receiver,
			prefix:   prefix,
			child:    child,
			line:     line,
		})

	case "use":
		if len(args) < 2 {
			return
		}
		pattern, ok := jscommon.ParseStringLiteral(args[0].Raw)
		if !ok {
			return
		}
		auth := false
		for _, a := range args[1:] {
			if isAuthExpr(a.Raw, fm.authFuncs) {
				auth = true
				break
			}
		}
		if auth {
			fm.uses = append(fm.uses, useDef{
				receiver: receiver,
				pattern:  pattern,
				line:     line,
				auth:     true,
			})
		}
	}
}

func parseValidatorCall(raw string, validatorFuncs map[string]bool) (string, string, bool) {
	toks := jscommon.Lex("arg", []byte(raw))
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != jscommon.TokIdent {
			continue
		}
		name := toks[i].Text
		isValidator := validatorFuncs[name] || name == "zValidator" || strings.HasSuffix(name, "Validator")
		if !isValidator {
			continue
		}
		j := i + 1
		if j < len(toks) && toks[j].Kind == jscommon.TokLAngle {
			if closeIdx := jscommon.MatchClose(toks, j, jscommon.TokLAngle, jscommon.TokRAngle); closeIdx > j {
				j = closeIdx + 1
			}
		}
		if j >= len(toks) || toks[j].Kind != jscommon.TokLParen {
			continue
		}
		args, _ := jscommon.SplitCallArgs([]byte(raw), toks, j)
		if len(args) < 2 {
			return "", "", false
		}
		target, ok := jscommon.ParseStringLiteral(args[0].Raw)
		if !ok {
			return "", "", false
		}
		return strings.ToLower(strings.TrimSpace(target)), args[1].Raw, true
	}
	return "", "", false
}

func extractReqAccesses(raw string) []reqAccess {
	toks := jscommon.Lex("handler", []byte(raw))
	var out []reqAccess
	for i := 0; i+6 < len(toks); i++ {
		if toks[i].Kind != jscommon.TokIdent {
			continue
		}
		if toks[i+1].Kind != jscommon.TokDot ||
			toks[i+2].Kind != jscommon.TokIdent || toks[i+2].Text != "req" ||
			toks[i+3].Kind != jscommon.TokDot ||
			toks[i+4].Kind != jscommon.TokIdent ||
			toks[i+5].Kind != jscommon.TokLParen ||
			toks[i+6].Kind != jscommon.TokString {
			continue
		}
		kind := toks[i+4].Text
		if kind != "query" && kind != "param" && kind != "header" {
			continue
		}
		name, ok := jscommon.ParseStringLiteral(toks[i+6].Text)
		if !ok {
			continue
		}
		out = append(out, reqAccess{kind: kind, name: name})
		i += 6
	}
	return out
}

func isAuthExpr(raw string, authFuncs map[string]bool) bool {
	toks := jscommon.Lex("arg", []byte(raw))
	for i, t := range toks {
		if t.Kind != jscommon.TokIdent {
			continue
		}
		if authFuncs[t.Text] {
			return true
		}
		lower := strings.ToLower(t.Text)
		if strings.Contains(lower, "auth") || strings.Contains(lower, "bearer") {
			if i+1 < len(toks) && toks[i+1].Kind == jscommon.TokDot {
				continue
			}
			return true
		}
	}
	return false
}

func isInlineHandler(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.Contains(s, "=>") {
		return true
	}
	if strings.HasPrefix(s, "function") {
		return true
	}
	if strings.HasPrefix(s, "async") {
		rest := strings.TrimSpace(strings.TrimPrefix(s, "async"))
		if strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "function") {
			return true
		}
	}
	return false
}

func isFunctionExpr(raw string) bool {
	if isInlineHandler(raw) {
		return true
	}
	s := strings.TrimSpace(raw)
	return strings.HasPrefix(s, "function")
}

func isSimpleIdentifier(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$') {
				return false
			}
			continue
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$') {
			return false
		}
	}
	return true
}

func findEquals(tokens []jscommon.Token, from int) int {
	depth := 0
	for j := from; j < len(tokens) && tokens[j].Kind != jscommon.TokEOF; j++ {
		switch tokens[j].Kind {
		case jscommon.TokLParen, jscommon.TokLBrace, jscommon.TokLBracket, jscommon.TokLAngle:
			depth++
		case jscommon.TokRParen, jscommon.TokRBrace, jscommon.TokRBracket, jscommon.TokRAngle:
			if depth > 0 {
				depth--
			}
		case jscommon.TokSemi:
			if depth == 0 {
				return -1
			}
		case jscommon.TokEquals:
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func scanExprEnd(tokens []jscommon.Token, start int) int {
	par, brace, brk := 0, 0, 0
	for i := start; i < len(tokens); i++ {
		k := tokens[i].Kind
		if k == jscommon.TokEOF {
			return i
		}
		if i > start && par == 0 && brace == 0 && brk == 0 && tokens[i].Line > tokens[i-1].Line {
			if k == jscommon.TokIdent {
				txt := tokens[i].Text
				switch txt {
				case "export", "const", "let", "var", "function", "interface", "type", "class", "enum", "import":
					return i
				}
				if i+1 < len(tokens) && tokens[i+1].Kind == jscommon.TokDot {
					return i
				}
			}
		}
		switch k {
		case jscommon.TokLParen:
			par++
		case jscommon.TokRParen:
			if par == 0 {
				return i
			}
			par--
		case jscommon.TokLBrace:
			brace++
		case jscommon.TokRBrace:
			if brace == 0 {
				return i
			}
			brace--
		case jscommon.TokLBracket:
			brk++
		case jscommon.TokRBracket:
			if brk == 0 {
				return i
			}
			brk--
		case jscommon.TokSemi:
			if par == 0 && brace == 0 && brk == 0 {
				return i
			}
		}
	}
	return len(tokens)
}

func basePathAfterHono(src []byte, tokens []jscommon.Token, closeParen, end int) string {
	base := ""
	pos := closeParen + 1
	for pos+2 < end &&
		tokens[pos].Kind == jscommon.TokDot &&
		tokens[pos+1].Kind == jscommon.TokIdent && tokens[pos+1].Text == "basePath" &&
		tokens[pos+2].Kind == jscommon.TokLParen {
		val := firstStringArg(src, tokens, pos+2)
		if val != "" {
			base = val
		}
		closeIdx := jscommon.MatchClose(tokens, pos+2, jscommon.TokLParen, jscommon.TokRParen)
		if closeIdx < 0 {
			break
		}
		pos = closeIdx + 1
	}
	return base
}

func firstStringArg(src []byte, tokens []jscommon.Token, lparen int) string {
	args, _ := jscommon.SplitCallArgs(src, tokens, lparen)
	if len(args) == 0 {
		return ""
	}
	v, ok := jscommon.ParseStringLiteral(args[0].Raw)
	if !ok {
		return ""
	}
	return v
}

func joinPath(parts ...string) string {
	var segs []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		for _, raw := range strings.Split(p, "/") {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			segs = append(segs, raw)
		}
	}
	if len(segs) == 0 {
		return "/"
	}
	return "/" + strings.Join(segs, "/")
}

func pathMatchesPattern(pattern, path string) bool {
	pSegs := splitPatternSegments(pattern)
	tSegs := splitPatternSegments(path)
	for i, p := range pSegs {
		if p == "*" {
			return true
		}
		if i >= len(tSegs) {
			return false
		}
		if strings.HasPrefix(p, ":") || (strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}")) {
			continue
		}
		if strings.HasSuffix(p, "*") {
			if !strings.HasPrefix(tSegs[i], strings.TrimSuffix(p, "*")) {
				return false
			}
			continue
		}
		if p != tSegs[i] {
			return false
		}
	}
	return len(pSegs) == len(tSegs)
}

func splitPatternSegments(p string) []string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		seg = strings.TrimSpace(seg)
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}
