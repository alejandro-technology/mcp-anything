package chi

import (
	"context"
	"go/ast"
	"go/token"
	"strings"
	"time"

	domain "github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/gocommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

type Option func(*Analyzer)

func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

type Analyzer struct{ now func() time.Time }

func NewAnalyzer(options ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, option := range options {
		if option != nil {
			option(a)
		}
	}
	return a
}

func (*Analyzer) Name() string { return "chi" }

func (*Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	return gocommon.DetectGoDependency(ctx, rootDir, "chi.detect", "github.com/go-chi/chi")
}

func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	proj, err := gocommon.ParseProject(ctx, rootDir)
	if err != nil {
		return nil, err
	}
	w := &routeWalker{proj: proj}
	called := calledFunctionNames(proj)
	for _, pf := range proj.Files {
		aliases := chiAliases(pf)
		if len(aliases) == 0 {
			continue
		}
		for _, decl := range pf.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if called[fn.Name.Name] {
				continue
			}
			roots := newRouterVars(fn.Body, aliases)
			if len(roots) == 0 {
				continue
			}
			w.walkBlock(pf, fn.Body, aliases, roots, "", false, map[string]bool{})
		}
	}
	gocommon.SortEndpoints(w.endpoints)
	return gocommon.BuildIR(gocommon.BuildOptions{
		Framework: "chi", RootDir: rootDir, GoMod: proj.GoMod,
		Port: proj.DetectListenPort(8080), Endpoints: w.endpoints, GeneratedAt: a.now(),
	})
}

func calledFunctionNames(proj *gocommon.ParsedProject) map[string]bool {
	called := map[string]bool{}
	for _, pf := range proj.Files {
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				called[fn.Name] = true
			case *ast.SelectorExpr:
				called[fn.Sel.Name] = true
			}
			return true
		})
	}
	return called
}

type routeWalker struct {
	proj      *gocommon.ParsedProject
	endpoints []gocommon.EndpointSpec
}

func chiAliases(pf *gocommon.ParsedGoFile) map[string]bool {
	out := map[string]bool{}
	for alias, path := range pf.Imports {
		if path == "github.com/go-chi/chi" || strings.HasPrefix(path, "github.com/go-chi/chi/") {
			out[alias] = true
		}
	}
	return out
}

func newRouterVars(body *ast.BlockStmt, aliases map[string]bool) map[string]bool {
	vars := map[string]bool{}
	if body == nil {
		return vars
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			for i, rhs := range s.Rhs {
				if i >= len(s.Lhs) || !isNewRouter(rhs, aliases) {
					continue
				}
				if id, ok := s.Lhs[i].(*ast.Ident); ok {
					vars[id.Name] = true
				}
			}
		case *ast.ValueSpec:
			for i, rhs := range s.Values {
				if i < len(s.Names) && isNewRouter(rhs, aliases) {
					vars[s.Names[i].Name] = true
				}
			}
		}
		return true
	})
	return vars
}

func isNewRouter(expr ast.Expr, aliases map[string]bool) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "NewRouter" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && aliases[id.Name]
}

func (w *routeWalker) walkBlock(pf *gocommon.ParsedGoFile, block *ast.BlockStmt, aliases, routers map[string]bool, prefix string, inheritedAuth bool, visited map[string]bool) {
	if block == nil {
		return
	}
	activeAuth := inheritedAuth
	for _, stmt := range block.List {
		var calls []*ast.CallExpr
		ast.Inspect(stmt, func(n ast.Node) bool {
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			if call, ok := n.(*ast.CallExpr); ok {
				calls = append(calls, call)
			}
			return true
		})
		for _, call := range calls {
			sel, receiver, direct := routeCall(call)
			if !direct || !routerReceiver(receiver, routers) {
				continue
			}
			switch sel.Sel.Name {
			case "Use":
				if middlewareAuth(call.Args) {
					activeAuth = true
				}
			case "Route", "Group":
				lit := lastFuncLit(call.Args)
				if lit == nil {
					continue
				}
				nestedPrefix := prefix
				if sel.Sel.Name == "Route" && len(call.Args) > 0 {
					if part, ok := w.proj.EvalStringExpr(call.Args[0], pf); ok {
						nestedPrefix = gocommon.NormalizeRoutePath(prefix, part)
					}
				}
				nestedRouters := callbackRouterVars(lit, aliases)
				w.walkBlock(pf, lit.Body, aliases, nestedRouters, nestedPrefix, activeAuth, visited)
			case "Mount":
				if len(call.Args) > 1 {
					w.walkMount(pf, call.Args[0], call.Args[1], aliases, routers, prefix, activeAuth, visited)
				}
			case "Method":
				if len(call.Args) >= 3 {
					if method, ok := routeMethod(w.proj, call.Args[0], pf); ok {
						w.addEndpoint(pf, call.Args[1], call.Args[2], aliases, prefix, method, activeAuth || withAuth(call), call.Pos())
					}
				}
			default:
				if method, ok := gocommon.HTTPMethodFromName(sel.Sel.Name); ok && len(call.Args) >= 2 {
					w.addEndpoint(pf, call.Args[len(call.Args)-2], call.Args[len(call.Args)-1], aliases, prefix, method, activeAuth || withAuth(call), call.Pos())
				}
			}
		}
	}
}

func routeMethod(proj *gocommon.ParsedProject, expr ast.Expr, pf *gocommon.ParsedGoFile) (shared.HTTPMethod, bool) {
	if raw, ok := proj.EvalStringExpr(expr, pf); ok {
		return gocommon.HTTPMethodFromName(raw)
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		switch sel.Sel.Name {
		case "MethodGet":
			return shared.MethodGet, true
		case "MethodPost":
			return shared.MethodPost, true
		case "MethodPut":
			return shared.MethodPut, true
		case "MethodPatch":
			return shared.MethodPatch, true
		case "MethodDelete":
			return shared.MethodDelete, true
		case "MethodHead":
			return shared.MethodHead, true
		case "MethodOptions":
			return shared.MethodOptions, true
		}
	}
	return "", false
}

func routeCall(call *ast.CallExpr) (*ast.SelectorExpr, ast.Expr, bool) {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		return sel, sel.X, true
	}
	return nil, nil, false
}

func routerReceiver(expr ast.Expr, routers map[string]bool) bool {
	if id, ok := expr.(*ast.Ident); ok {
		return routers[id.Name]
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "With" {
			return routerReceiver(sel.X, routers)
		}
	}
	return false
}

func callbackRouterVars(lit *ast.FuncLit, aliases map[string]bool) map[string]bool {
	vars := map[string]bool{}
	if lit == nil || lit.Type.Params == nil {
		return vars
	}
	for _, field := range lit.Type.Params.List {
		selector, ok := field.Type.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Router" {
			continue
		}
		pkg, ok := selector.X.(*ast.Ident)
		if !ok || !aliases[pkg.Name] {
			continue
		}
		for _, id := range field.Names {
			vars[id.Name] = true
		}
	}
	return vars
}

func lastFuncLit(args []ast.Expr) *ast.FuncLit {
	for i := len(args) - 1; i >= 0; i-- {
		if lit, ok := args[i].(*ast.FuncLit); ok {
			return lit
		}
	}
	return nil
}

func middlewareAuth(args []ast.Expr) bool {
	for _, arg := range args {
		if gocommon.LooksLikeAuthName(gocommon.ExprName(arg)) {
			return true
		}
	}
	return false
}

func withAuth(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	with, ok := sel.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	withSel, ok := with.Fun.(*ast.SelectorExpr)
	return ok && withSel.Sel.Name == "With" && middlewareAuth(with.Args)
}

func (w *routeWalker) walkMount(pf *gocommon.ParsedGoFile, pathExpr, handlerExpr ast.Expr, aliases map[string]bool, routers map[string]bool, prefix string, auth bool, visited map[string]bool) {
	part, ok := w.proj.EvalStringExpr(pathExpr, pf)
	if !ok {
		return
	}
	fi, name := w.resolveMountHandler(handlerExpr, pf)
	if fi == nil || fi.Decl == nil || visited[name] {
		return
	}
	visited[name] = true
	defer delete(visited, name)
	nested := newRouterVars(fi.Decl.Body, aliases)
	w.walkBlock(fi.File, fi.Decl.Body, aliases, nested, gocommon.NormalizeRoutePath(prefix, part), auth, visited)
}

func (w *routeWalker) resolveMountHandler(expr ast.Expr, pf *gocommon.ParsedGoFile) (*gocommon.FuncInfo, string) {
	if call, ok := expr.(*ast.CallExpr); ok {
		expr = call.Fun
	}
	name := gocommon.ExprName(expr)
	if name == "" {
		return nil, ""
	}
	if fi, ok := w.proj.Funcs[pf.Package+"."+name]; ok {
		return fi, name
	}
	if fi, ok := w.proj.Funcs[name]; ok {
		return fi, name
	}
	return nil, name
}

func (w *routeWalker) addEndpoint(pf *gocommon.ParsedGoFile, patternExpr, handlerExpr ast.Expr, aliases map[string]bool, prefix string, method shared.HTTPMethod, inheritedAuth bool, pos token.Pos) {
	pattern, ok := w.proj.EvalStringExpr(patternExpr, pf)
	if !ok {
		return
	}
	path := gocommon.NormalizeRoutePath(prefix, pattern)
	fi, lit, name := w.proj.ResolveHandler(handlerExpr, pf)
	body := handlerBody(fi, lit)
	ep := gocommon.EndpointSpec{Method: method, Path: path, OperationHint: name, DescriptionSource: shared.DescriptionSynthesized, ContentType: shared.ContentTypeJSON, RelFile: pf.RelPath, Line: w.proj.LineOf(pos), RequiresBearerAuth: inheritedAuth || wrappedWithAuth(handlerExpr)}
	if fi != nil && fi.Doc != "" {
		ep.Summary, ep.Description = gocommon.SplitSummaryDescription(fi.Doc)
		ep.DescriptionSource = shared.DescriptionJSDoc
	}
	w.inspectHandler(pf, body, aliases, path, &ep)
	w.endpoints = append(w.endpoints, ep)
}

func handlerBody(fi *gocommon.FuncInfo, lit *ast.FuncLit) *ast.BlockStmt {
	if fi != nil && fi.Decl != nil {
		return fi.Decl.Body
	}
	if lit != nil {
		return lit.Body
	}
	return nil
}

func wrappedWithAuth(expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && gocommon.LooksLikeAuthName(gocommon.ExprName(call.Fun)) {
			found = true
			return false
		}
		return !found
	})
	return found
}

func (w *routeWalker) inspectHandler(pf *gocommon.ParsedGoFile, body *ast.BlockStmt, aliases map[string]bool, path string, ep *gocommon.EndpointSpec) {
	if body == nil {
		return
	}
	vars := gocommon.CollectLocalVarTypes(body)
	queryVars := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, rhs := range assign.Rhs {
			if i < len(assign.Lhs) && isURLQuery(rhs) {
				if id, ok := assign.Lhs[i].(*ast.Ident); ok {
					queryVars[id.Name] = true
				}
			}
		}
		return true
	})
	pathSeen, querySeen, headerSeen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, name := range gocommon.ExtractPathPlaceholders(path) {
		pathSeen[name] = true
		ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: name, In: shared.ParamInPath, Required: true, Schema: &shared.SchemaNode{Type: shared.TypeString}})
	}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && aliases[id.Name] && sel.Sel.Name == "URLParam" && len(call.Args) > 1 {
				if key, ok := w.proj.EvalStringExpr(call.Args[1], pf); ok && !pathSeen[key] {
					pathSeen[key] = true
					ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInPath, Required: true, Schema: &shared.SchemaNode{Type: shared.TypeString}})
				}
			}
			if sel.Sel.Name == "Get" && len(call.Args) > 0 {
				key, ok := w.proj.EvalStringExpr(call.Args[0], pf)
				if ok && isHeaderGet(sel.X) {
					if strings.EqualFold(key, "Authorization") {
						ep.RequiresBearerAuth = true
					} else if !headerSeen[strings.ToLower(key)] {
						headerSeen[strings.ToLower(key)] = true
						ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInHeader, Schema: &shared.SchemaNode{Type: shared.TypeString}})
					}
				} else if ok && isQueryGet(sel.X, queryVars) && !querySeen[key] {
					querySeen[key] = true
					ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInQuery, Schema: &shared.SchemaNode{Type: shared.TypeString}})
				}
			}
		}
		if isJSONDecode(call) && len(call.Args) > 0 {
			if variable := gocommon.UnwrapAddrIdent(call.Args[len(call.Args)-1]); variable != "" {
				if typ := vars[variable]; typ != "" {
					schema, _ := w.proj.ResolveStructJSONSchema(typ, pf.Package)
					ep.BodySchema, ep.BodyRequired, ep.ContentType = schema, true, shared.ContentTypeJSON
				}
			}
		}
		return true
	})
}

func isURLQuery(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Query"
}

func isQueryGet(expr ast.Expr, vars map[string]bool) bool {
	if call, ok := expr.(*ast.CallExpr); ok {
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Query" {
			return true
		}
	}
	if id, ok := expr.(*ast.Ident); ok {
		return vars[id.Name]
	}
	return false
}

func isHeaderGet(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Header"
}

func isJSONDecode(call *ast.CallExpr) bool {
	name := gocommon.ExprName(call.Fun)
	return name == "Decode" || name == "Unmarshal"
}
