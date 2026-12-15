package gin

import (
	"context"
	"go/ast"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/gocommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer statically extracts Gin routes from Go source files.
type Analyzer struct{ now func() time.Time }

// Option configures an Analyzer.
type Option func(*Analyzer)

// WithClock supplies the timestamp source used for GeneratedAt.
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer creates a Gin analyzer.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

func (a *Analyzer) Name() string { return "gin" }

// Detect reports whether rootDir declares the Gin module dependency.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return gocommon.DetectGoDependency(ctx, rootDir, "gin.detect", "github.com/gin-gonic/gin")
}

// Analyze builds a validated canonical IR from a Gin project.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	const op = "gin.analyze"
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}
	root, err := filepath.Abs(filepath.Clean(strings.TrimSpace(rootDir)))
	if err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, op, err, "resolve project root")
	}
	proj, err := gocommon.ParseProject(ctx, root)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, op, err, "parse Go project")
	}
	endpoints := scanEndpoints(proj)
	gocommon.SortEndpoints(endpoints)
	ir, err := gocommon.BuildIR(gocommon.BuildOptions{
		Framework: "gin", RootDir: root, GoMod: proj.GoMod,
		Port: proj.DetectListenPort(8080), Endpoints: endpoints, GeneratedAt: a.now(),
	})
	if err != nil {
		return nil, err
	}
	return ir, nil
}

type scanEvent struct {
	pos  token.Pos
	stmt ast.Node
	call *ast.CallExpr
}

type routerInfo struct {
	prefix string
	auth   bool
}

func scanEndpoints(proj *gocommon.ParsedProject) []gocommon.EndpointSpec {
	var endpoints []gocommon.EndpointSpec
	for _, pf := range proj.Files {
		routers := map[string]routerInfo{}
		var events []scanEvent
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				events = append(events, scanEvent{pos: x.End(), stmt: x})
			case *ast.ValueSpec:
				events = append(events, scanEvent{pos: x.End(), stmt: x})
			case *ast.CallExpr:
				events = append(events, scanEvent{pos: x.Pos(), call: x})
			}
			return true
		})
		sort.SliceStable(events, func(i, j int) bool { return events[i].pos < events[j].pos })
		for _, ev := range events {
			if ev.stmt != nil {
				bindRouterAliases(proj, ev.stmt, pf, routers)
				continue
			}
			call := ev.call
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			recv, ok := sel.X.(*ast.Ident)
			if !ok {
				continue
			}
			info, tracked := routers[recv.Name]
			if !tracked {
				continue
			}
			switch sel.Sel.Name {
			case "Use":
				for _, arg := range call.Args {
					if gocommon.LooksLikeAuthName(gocommon.ExprName(arg)) {
						info.auth = true
					}
				}
				routers[recv.Name] = info
			case "Group":
				// Group aliases are captured at their assignment statement so the
				// declared variable can inherit this prefix and middleware state.
			case "Handle":
				if len(call.Args) < 3 {
					continue
				}
				methodText, ok := proj.EvalStringExpr(call.Args[0], pf)
				if !ok {
					continue
				}
				method, valid := gocommon.HTTPMethodFromName(methodText)
				if !valid {
					continue
				}
				ep, ok := endpointFromRoute(proj, pf, call, method, 1, info)
				if ok {
					endpoints = append(endpoints, ep)
				}
			default:
				method, valid := gocommon.HTTPMethodFromName(sel.Sel.Name)
				if !valid || len(call.Args) < 2 {
					continue
				}
				ep, ok := endpointFromRoute(proj, pf, call, method, 0, info)
				if ok {
					endpoints = append(endpoints, ep)
				}
			}
		}
	}
	return endpoints
}

func bindRouterAliases(proj *gocommon.ParsedProject, stmt ast.Node, pf *gocommon.ParsedGoFile, routers map[string]routerInfo) {
	var names []string
	var values []ast.Expr
	switch x := stmt.(type) {
	case *ast.AssignStmt:
		values = x.Rhs
		for _, lhs := range x.Lhs {
			if id, ok := lhs.(*ast.Ident); ok {
				names = append(names, id.Name)
			}
		}
	case *ast.ValueSpec:
		values = x.Values
		for _, name := range x.Names {
			names = append(names, name.Name)
		}
	}
	for i, name := range names {
		if i >= len(values) {
			continue
		}
		switch value := values[i].(type) {
		case *ast.CallExpr:
			sel, ok := value.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			id, receiverIsIdent := sel.X.(*ast.Ident)
			if receiverIsIdent && sel.Sel.Name == "Group" {
				parent, found := routers[id.Name]
				if !found || len(value.Args) == 0 {
					continue
				}
				prefix, ok := proj.EvalStringExpr(value.Args[0], pf)
				if !ok {
					continue
				}
				child := routerInfo{prefix: gocommon.NormalizeRoutePath(parent.prefix, prefix), auth: parent.auth}
				for _, arg := range value.Args[1:] {
					if gocommon.LooksLikeAuthName(gocommon.ExprName(arg)) {
						child.auth = true
					}
				}
				routers[name] = child
				continue
			}
			if receiverIsIdent && (sel.Sel.Name == "Default" || sel.Sel.Name == "New") {
				// Gin aliases are identified by their imported module path, not
				// the local import name.
				if pf.Imports[idName(sel.X)] == "github.com/gin-gonic/gin" {
					routers[name] = routerInfo{}
				}
			}
		case *ast.Ident:
			if info, ok := routers[value.Name]; ok {
				routers[name] = info
			}
		}
	}
}

func idName(expr ast.Expr) string {
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func endpointFromRoute(proj *gocommon.ParsedProject, pf *gocommon.ParsedGoFile, call *ast.CallExpr, method shared.HTTPMethod, pathIndex int, router routerInfo) (gocommon.EndpointSpec, bool) {
	if pathIndex >= len(call.Args) {
		return gocommon.EndpointSpec{}, false
	}
	rawPath, ok := proj.EvalStringExpr(call.Args[pathIndex], pf)
	if !ok {
		return gocommon.EndpointSpec{}, false
	}
	path := gocommon.NormalizeRoutePath(router.prefix, rawPath)
	if pathIndex+1 >= len(call.Args) {
		return gocommon.EndpointSpec{}, false
	}
	handlerExpr := call.Args[len(call.Args)-1]
	fi, inline, handlerName := proj.ResolveHandler(handlerExpr, pf)
	var handlerFile = pf
	var body *ast.BlockStmt
	var doc string
	if fi != nil {
		handlerFile, body, doc = fi.File, fi.Decl.Body, fi.Doc
	} else if inline != nil {
		body = inline.Body
	}
	ep := gocommon.EndpointSpec{
		Method: method, Path: path, Group: routerGroup(router.prefix),
		OperationHint: handlerName, RelFile: pf.RelPath, Line: proj.LineOf(call.Pos()),
		RequiresBearerAuth: router.auth,
	}
	for _, middleware := range call.Args[pathIndex+1 : len(call.Args)-1] {
		if gocommon.LooksLikeAuthName(gocommon.ExprName(middleware)) {
			ep.RequiresBearerAuth = true
		}
	}
	if doc != "" {
		ep.Summary, ep.Description = gocommon.SplitSummaryDescription(doc)
		ep.DescriptionSource = shared.DescriptionJSDoc
	} else {
		ep.DescriptionSource = shared.DescriptionSynthesized
	}
	if body == nil {
		return ep, true
	}
	locals := gocommon.CollectLocalVarTypes(body)
	var diags shared.Diagnostics
	ast.Inspect(body, func(n ast.Node) bool {
		callExpr, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := callExpr.Fun.(*ast.SelectorExpr)
		if !ok || len(callExpr.Args) == 0 {
			return true
		}
		ctxName := gocommon.ExprName(sel.X)
		arg := callExpr.Args[0]
		switch sel.Sel.Name {
		case "ShouldBindJSON", "BindJSON":
			if ctxName == "" {
				return true
			}
			if typeName := locals[gocommon.UnwrapAddrIdent(arg)]; typeName != "" {
				ep.BodySchema, diags = proj.ResolveStructJSONSchema(typeName, handlerFile.Package)
				ep.BodyRequired = true
				ep.ContentType = shared.ContentTypeJSON
			}
		case "ShouldBindQuery", "BindQuery", "ShouldBindUri", "BindUri", "ShouldBindHeader":
			if ctxName == "" {
				return true
			}
			typeName := locals[gocommon.UnwrapAddrIdent(arg)]
			if typeName == "" {
				return true
			}
			mode := gocommon.BindQuery
			if sel.Sel.Name == "ShouldBindUri" || sel.Sel.Name == "BindUri" {
				mode = gocommon.BindPath
			} else if sel.Sel.Name == "ShouldBindHeader" {
				mode = gocommon.BindHeader
			}
			params, _, warnings := proj.ExtractStructBinding(typeName, handlerFile.Package, mode)
			ep.Params = append(ep.Params, params...)
			diags = append(diags, warnings...)
		case "Param", "Query", "DefaultQuery", "GetHeader":
			if len(callExpr.Args) == 0 {
				return true
			}
			wire, valid := proj.EvalStringExpr(callExpr.Args[0], handlerFile)
			if !valid || wire == "" {
				return true
			}
			if sel.Sel.Name == "GetHeader" && strings.EqualFold(wire, "Authorization") {
				ep.RequiresBearerAuth = true
				return true
			}
			location := shared.ParamInQuery
			required := false
			if sel.Sel.Name == "Param" {
				location, required = shared.ParamInPath, true
			} else if sel.Sel.Name == "GetHeader" {
				location = shared.ParamInHeader
			}
			schema := &shared.SchemaNode{Type: shared.TypeString}
			if sel.Sel.Name == "DefaultQuery" && len(callExpr.Args) > 1 {
				if def, ok := proj.EvalStringExpr(callExpr.Args[1], handlerFile); ok {
					schema.Default = def
				}
			}
			ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: wire, In: location, Required: required, Schema: schema, Line: proj.LineOf(callExpr.Pos())})
		}
		return true
	})
	_ = diags // BuildIR's route contract currently carries endpoint warnings only.
	return ep, true
}

func routerGroup(prefix string) string {
	parts := strings.Split(strings.Trim(prefix, "/"), "/")
	if len(parts) == 0 || parts[len(parts)-1] == "" {
		return ""
	}
	return parts[len(parts)-1]
}
