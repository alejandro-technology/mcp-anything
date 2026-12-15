package stdlib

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

func (*Analyzer) Name() string { return "go-stdlib" }

func (*Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	hasMod, err := gocommon.HasGoMod(ctx, rootDir, "go-stdlib.detect")
	if err != nil || !hasMod {
		return false, err
	}
	mod, err := gocommon.ReadGoMod(rootDir)
	if err != nil {
		return false, err
	}
	if mod.HasAnyDependency("github.com/gin-gonic/gin", "github.com/labstack/echo", "github.com/gofiber/fiber", "github.com/go-chi/chi") {
		return false, nil
	}
	proj, err := gocommon.ParseProject(ctx, rootDir)
	if err != nil {
		return false, err
	}
	for _, pf := range proj.Files {
		aliases := httpAliases(pf)
		muxVars := serveMuxVars(pf, aliases)
		found := false
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if ok && registration(pf, call, aliases, muxVars) {
				found = true
				return false
			}
			return !found
		})
		if found {
			return true, nil
		}
	}
	return false, nil
}

func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	proj, err := gocommon.ParseProject(ctx, rootDir)
	if err != nil {
		return nil, err
	}
	var endpoints []gocommon.EndpointSpec
	for _, pf := range proj.Files {
		aliases := httpAliases(pf)
		muxVars := serveMuxVars(pf, aliases)
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !registration(pf, call, aliases, muxVars) || len(call.Args) < 2 {
				return true
			}
			pattern, ok := proj.EvalStringExpr(call.Args[0], pf)
			if !ok {
				return true
			}
			method, path, hasMethod := gocommon.ParseGo122Pattern(pattern)
			fi, lit, name := proj.ResolveHandler(call.Args[1], pf)
			body, doc, line := handlerBody(fi, lit), handlerDoc(fi), proj.LineOf(call.Pos())
			if !hasMethod {
				method = inferMethod(body)
			}
			if method == "" {
				method = shared.MethodGet
			}
			ep := gocommon.EndpointSpec{
				Method: method, Path: path, OperationHint: name,
				DescriptionSource: shared.DescriptionSynthesized,
				ContentType:       shared.ContentTypeJSON, RelFile: pf.RelPath, Line: line,
			}
			if doc != "" {
				ep.Summary, ep.Description = gocommon.SplitSummaryDescription(doc)
				ep.DescriptionSource = shared.DescriptionJSDoc
			}
			analyzeHandler(proj, pf, body, path, &ep)
			ep.RequiresBearerAuth = ep.RequiresBearerAuth || wrappedWithAuth(call.Args[1])
			endpoints = append(endpoints, ep)
			return true
		})
	}
	gocommon.SortEndpoints(endpoints)
	return gocommon.BuildIR(gocommon.BuildOptions{
		Framework: "go-stdlib", RootDir: rootDir, GoMod: proj.GoMod,
		Port: proj.DetectListenPort(8080), Endpoints: endpoints, GeneratedAt: a.now(),
	})
}

func httpAliases(pf *gocommon.ParsedGoFile) map[string]bool {
	out := map[string]bool{}
	for alias, path := range pf.Imports {
		if path == "net/http" {
			out[alias] = true
		}
	}
	return out
}

func serveMuxVars(pf *gocommon.ParsedGoFile, aliases map[string]bool) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(pf.AST, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.AssignStmt:
			for i, rhs := range stmt.Rhs {
				if i < len(stmt.Lhs) && containsServeMux(rhs, aliases) {
					if id, ok := stmt.Lhs[i].(*ast.Ident); ok {
						out[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for i, rhs := range stmt.Values {
				if i < len(stmt.Names) && containsServeMux(rhs, aliases) {
					out[stmt.Names[i].Name] = true
				}
			}
		}
		return true
	})
	return out
}

func containsServeMux(expr ast.Expr, aliases map[string]bool) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if ok && isHTTPCall(call, aliases, "NewServeMux") {
			found = true
			return false
		}
		return !found
	})
	return found
}

func registration(pf *gocommon.ParsedGoFile, call *ast.CallExpr, aliases, muxVars map[string]bool) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
		return false
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		return aliases[id.Name] || muxVars[id.Name]
	}
	return false
}

func isHTTPCall(call *ast.CallExpr, aliases map[string]bool, method string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != method {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && aliases[id.Name]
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

func handlerDoc(fi *gocommon.FuncInfo) string {
	if fi == nil {
		return ""
	}
	return fi.Doc
}

func inferMethod(body *ast.BlockStmt) shared.HTTPMethod {
	if body == nil {
		return shared.MethodGet
	}
	var methods []shared.HTTPMethod
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.CaseClause:
			for _, expr := range s.List {
				if m := methodExpr(expr); m != "" {
					methods = append(methods, m)
				}
			}
		case *ast.BinaryExpr:
			if s.Op == token.EQL {
				if m := methodExpr(s.X); m != "" {
					methods = append(methods, m)
				} else if m := methodExpr(s.Y); m != "" {
					methods = append(methods, m)
				}
			}
		}
		return true
	})
	for _, preferred := range []shared.HTTPMethod{shared.MethodPost, shared.MethodPut, shared.MethodPatch, shared.MethodDelete, shared.MethodHead, shared.MethodOptions, shared.MethodGet} {
		for _, got := range methods {
			if got == preferred {
				return got
			}
		}
	}
	return shared.MethodGet
}

func methodExpr(expr ast.Expr) shared.HTTPMethod {
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		if e.Sel.Name == "MethodGet" {
			return shared.MethodGet
		}
		if e.Sel.Name == "MethodPost" {
			return shared.MethodPost
		}
		if e.Sel.Name == "MethodPut" {
			return shared.MethodPut
		}
		if e.Sel.Name == "MethodPatch" {
			return shared.MethodPatch
		}
		if e.Sel.Name == "MethodDelete" {
			return shared.MethodDelete
		}
		if e.Sel.Name == "MethodHead" {
			return shared.MethodHead
		}
		if e.Sel.Name == "MethodOptions" {
			return shared.MethodOptions
		}
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			value := strings.Trim(e.Value, "\"`")
			if method, ok := gocommon.HTTPMethodFromName(value); ok {
				return method
			}
		}
	}
	return ""
}

func analyzeHandler(proj *gocommon.ParsedProject, pf *gocommon.ParsedGoFile, body *ast.BlockStmt, path string, ep *gocommon.EndpointSpec) {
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
			if i >= len(assign.Lhs) {
				continue
			}
			id, ok := assign.Lhs[i].(*ast.Ident)
			if ok && isURLQuery(rhs) {
				queryVars[id.Name] = true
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
		switch x := n.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if sel.Sel.Name == "PathValue" && len(x.Args) > 0 {
					if key, ok := proj.EvalStringExpr(x.Args[0], pf); ok && !pathSeen[key] {
						pathSeen[key] = true
						ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInPath, Required: true, Schema: &shared.SchemaNode{Type: shared.TypeString}})
					}
				}
				if sel.Sel.Name == "Get" && len(x.Args) > 0 {
					key, ok := proj.EvalStringExpr(x.Args[0], pf)
					if !ok {
						break
					}
					if isHeaderGet(sel.X) {
						if strings.EqualFold(key, "Authorization") {
							ep.RequiresBearerAuth = true
						} else if !headerSeen[strings.ToLower(key)] {
							headerSeen[strings.ToLower(key)] = true
							ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInHeader, Schema: &shared.SchemaNode{Type: shared.TypeString}})
						}
					} else if isQueryGet(sel.X, queryVars) && !querySeen[key] {
						querySeen[key] = true
						ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: key, In: shared.ParamInQuery, Schema: &shared.SchemaNode{Type: shared.TypeString}})
					}
				}
				if gocommon.LooksLikeAuthName(gocommon.ExprName(x.Fun)) {
					ep.RequiresBearerAuth = true
				}
				if isJSONDecode(x) && len(x.Args) > 0 {
					if variable := gocommon.UnwrapAddrIdent(x.Args[len(x.Args)-1]); variable != "" {
						if typ := vars[variable]; typ != "" {
							schema, _ := proj.ResolveStructJSONSchema(typ, pf.Package)
							ep.BodySchema, ep.BodyRequired, ep.ContentType = schema, true, shared.ContentTypeJSON
						}
					}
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
