package echo

import (
	"context"
	"go/ast"
	"go/token"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/gocommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer statically extracts Echo routes into the canonical IR.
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

// NewAnalyzer creates a static Echo framework analyzer.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

func (a *Analyzer) Name() string { return "echo" }

// Detect reports whether rootDir's go.mod requires Echo.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return gocommon.DetectGoDependency(ctx, rootDir, "echo.detect", "github.com/labstack/echo")
}

// Analyze parses a local Go project and emits its validated IR v1.0.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "echo.analyze", err, "analysis canceled")
	}
	root, err := filepath.Abs(filepath.Clean(strings.TrimSpace(rootDir)))
	if err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, "echo.analyze", err, "resolve project root")
	}
	proj, err := gocommon.ParseProject(ctx, root)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, "echo.analyze", err, "parse Go project")
	}
	endpoints, err := extractEndpoints(ctx, proj)
	if err != nil {
		return nil, err
	}
	return gocommon.BuildIR(gocommon.BuildOptions{
		Framework:   "echo",
		RootDir:     root,
		GoMod:       proj.GoMod,
		Port:        proj.DetectListenPort(1323),
		Endpoints:   endpoints,
		GeneratedAt: a.now(),
	})
}

type routeGroup struct {
	prefix string
	parent string
	auth   bool
}

func extractEndpoints(ctx context.Context, proj *gocommon.ParsedProject) ([]gocommon.EndpointSpec, error) {
	var endpoints []gocommon.EndpointSpec
	for _, file := range proj.Files {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindInternal, "echo.analyze", err, "analysis canceled")
		}
		instances, groups := indexFileRoutes(file)
		// Group.Use may appear after Group creation, so collect it after all groups exist.
		ast.Inspect(file.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || selector.Sel.Name != "Use" {
				return true
			}
			receiver, ok := selector.X.(*ast.Ident)
			if !ok || groups[receiver.Name] == nil {
				return true
			}
			for _, arg := range call.Args {
				if gocommon.LooksLikeAuthName(gocommon.ExprName(arg)) {
					groups[receiver.Name].auth = true
				}
			}
			return true
		})

		ast.Inspect(file.AST, func(n ast.Node) bool {
			if err := ctx.Err(); err != nil {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			receiver, ok := selector.X.(*ast.Ident)
			if !ok {
				return true
			}
			group, grouped := groups[receiver.Name]
			if !instances[receiver.Name] && !grouped {
				return true
			}
			verb, pathExpr, handlerExpr, middlewareStart, ok := routeCall(selector.Sel.Name, call.Args, proj, file)
			if !ok {
				return true
			}
			path, valid := proj.EvalStringExpr(pathExpr, file)
			if !valid {
				return true
			}
			prefix := ""
			inheritedAuth := false
			if grouped {
				prefix = group.prefix
				inheritedAuth = groupHasAuth(receiver.Name, groups, map[string]bool{})
			}
			fullPath := gocommon.NormalizeRoutePath(prefix, path)
			requiresAuth := inheritedAuth
			for _, middleware := range call.Args[middlewareStart:] {
				if gocommon.LooksLikeAuthName(gocommon.ExprName(middleware)) {
					requiresAuth = true
				}
			}
			ep := endpointFromHandler(proj, file, call, verb, fullPath, handlerExpr, requiresAuth)
			endpoints = append(endpoints, ep)
			return true
		})
	}
	gocommon.SortEndpoints(endpoints)
	return endpoints, nil
}

func indexFileRoutes(file *gocommon.ParsedGoFile) (map[string]bool, map[string]*routeGroup) {
	instances := map[string]bool{}
	groups := map[string]*routeGroup{}
	// First pass identifies Echo values regardless of declaration order.
	ast.Inspect(file.AST, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, rhs := range assign.Rhs {
			if i >= len(assign.Lhs) {
				break
			}
			if isEchoNew(rhs, file) {
				if id, ok := assign.Lhs[i].(*ast.Ident); ok {
					instances[id.Name] = true
				}
			}
		}
		return true
	})
	// Resolve nested groups to a fixed point. Each group records its parent so
	// middleware attached to an ancestor protects all descendants.
	var assigns []*ast.AssignStmt
	ast.Inspect(file.AST, func(n ast.Node) bool {
		if a, ok := n.(*ast.AssignStmt); ok {
			assigns = append(assigns, a)
		}
		return true
	})
	sort.Slice(assigns, func(i, j int) bool { return assigns[i].Pos() < assigns[j].Pos() })
	for pass := 0; pass <= len(assigns); pass++ {
		changed := false
		for _, assign := range assigns {
			for i, rhs := range assign.Rhs {
				if i >= len(assign.Lhs) {
					break
				}
				call, ok := rhs.(*ast.CallExpr)
				if !ok {
					continue
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Group" || len(call.Args) == 0 {
					continue
				}
				id, ok := assign.Lhs[i].(*ast.Ident)
				if !ok {
					continue
				}
				parentID, ok := sel.X.(*ast.Ident)
				if !ok {
					continue
				}
				parentPrefix := ""
				parent := ""
				if parentGroup := groups[parentID.Name]; parentGroup != nil {
					parentPrefix, parent = parentGroup.prefix, parentID.Name
				} else if !instances[parentID.Name] {
					continue
				}
				part, ok := stringExpr(call.Args[0])
				if !ok {
					continue
				}
				newGroup := &routeGroup{prefix: gocommon.NormalizeRoutePath(parentPrefix, part), parent: parent}
				for _, middleware := range call.Args[1:] {
					if gocommon.LooksLikeAuthName(gocommon.ExprName(middleware)) {
						newGroup.auth = true
					}
				}
				if old := groups[id.Name]; old == nil || old.prefix != newGroup.prefix || old.parent != newGroup.parent || old.auth != newGroup.auth {
					groups[id.Name] = newGroup
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	return instances, groups
}

func isEchoNew(expr ast.Expr, file *gocommon.ParsedGoFile) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "New" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && file.Imports[id.Name] == "github.com/labstack/echo/v4" || ok && file.Imports[id.Name] == "github.com/labstack/echo"
}

func routeCall(name string, args []ast.Expr, proj *gocommon.ParsedProject, file *gocommon.ParsedGoFile) (shared.HTTPMethod, ast.Expr, ast.Expr, int, bool) {
	if name == "Add" {
		if len(args) < 3 {
			return "", nil, nil, 0, false
		}
		methodName, ok := proj.EvalStringExpr(args[0], file)
		if !ok {
			return "", nil, nil, 0, false
		}
		method, ok := gocommon.HTTPMethodFromName(methodName)
		return method, args[1], args[2], 3, ok
	}
	method, ok := gocommon.HTTPMethodFromName(name)
	if !ok || len(args) < 2 {
		return "", nil, nil, 0, false
	}
	return method, args[0], args[1], 2, true
}

func groupHasAuth(name string, groups map[string]*routeGroup, seen map[string]bool) bool {
	if seen[name] {
		return false
	}
	seen[name] = true
	g := groups[name]
	if g == nil {
		return false
	}
	return g.auth || g.parent != "" && groupHasAuth(g.parent, groups, seen)
}

func endpointFromHandler(proj *gocommon.ParsedProject, file *gocommon.ParsedGoFile, route *ast.CallExpr, method shared.HTTPMethod, path string, handler ast.Expr, requiresAuth bool) gocommon.EndpointSpec {
	ep := gocommon.EndpointSpec{
		Method:             method,
		Path:               path,
		Group:              gocommon.NormalizeGroup("", path),
		DescriptionSource:  shared.DescriptionSynthesized,
		RequiresBearerAuth: requiresAuth,
		RelFile:            file.RelPath,
		Line:               proj.LineOf(route.Pos()),
	}
	fi, lit, _ := proj.ResolveHandler(handler, file)
	var body *ast.BlockStmt
	var doc string
	if fi != nil {
		body, doc = fi.Decl.Body, fi.Doc
	} else if lit != nil {
		body = lit.Body
	}
	if doc != "" {
		ep.Summary, ep.Description = gocommon.SplitSummaryDescription(doc)
		ep.DescriptionSource = shared.DescriptionJSDoc
	}
	locals := gocommon.CollectLocalVarTypes(body)
	if body != nil {
		ast.Inspect(body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Bind":
				if len(call.Args) > 0 {
					varName := gocommon.UnwrapAddrIdent(call.Args[0])
					typeName := locals[varName]
					if typeName != "" {
						params, bodySchema, _ := proj.ExtractStructBinding(typeName, file.Package, gocommon.BindMixed)
						ep.Params = append(ep.Params, params...)
						if bodySchema == nil && isWriteMethod(method) && !structHasLocationTags(proj.FindStruct(typeName, file.Package)) {
							bodySchema, _ = proj.ResolveStructJSONSchema(typeName, file.Package)
						}
						if bodySchema != nil {
							ep.BodySchema = bodySchema
							ep.BodyRequired = isWriteMethod(method)
							ep.ContentType = shared.ContentTypeJSON
						}
					}
				}
			case "Param", "QueryParam":
				if len(call.Args) > 0 {
					name, ok := stringExpr(call.Args[0])
					if ok {
						loc := shared.ParamInPath
						if sel.Sel.Name == "QueryParam" {
							loc = shared.ParamInQuery
						}
						if loc == shared.ParamInPath {
							if !strings.Contains(path, "{"+name+"}") {
								return true
							}
						}
						ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: name, ArgName: name, In: loc, Required: loc == shared.ParamInPath, Schema: &shared.SchemaNode{Type: shared.TypeString}})
					}
				}
			case "Get":
				if isRequestHeaderGet(sel.X) && len(call.Args) > 0 {
					name, ok := stringExpr(call.Args[0])
					if ok {
						if strings.EqualFold(name, "Authorization") {
							ep.RequiresBearerAuth = true
						} else {
							ep.Params = append(ep.Params, gocommon.ParamSpec{WireName: name, ArgName: name, In: shared.ParamInHeader, Schema: &shared.SchemaNode{Type: shared.TypeString}})
						}
					}
				}
			}
			return true
		})
	}
	return ep
}

func isRequestHeaderGet(expr ast.Expr) bool {
	header, ok := expr.(*ast.SelectorExpr)
	if !ok || header.Sel.Name != "Header" {
		return false
	}
	request, ok := header.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	requestSel, ok := request.Fun.(*ast.SelectorExpr)
	return ok && requestSel.Sel.Name == "Request"
}

func isWriteMethod(method shared.HTTPMethod) bool {
	return method == shared.MethodPost || method == shared.MethodPut || method == shared.MethodPatch
}

func structHasLocationTags(info *gocommon.StructInfo) bool {
	if info == nil || info.Type == nil || info.Type.Fields == nil {
		return false
	}
	for _, field := range info.Type.Fields.List {
		if field.Tag == nil {
			continue
		}
		raw, err := strconv.Unquote(field.Tag.Value)
		if err != nil {
			continue
		}
		tag := reflect.StructTag(raw)
		for _, key := range []string{"uri", "param", "params", "path", "query", "form", "header"} {
			if _, ok := tag.Lookup(key); ok {
				return true
			}
		}
	}
	return false
}

func stringExpr(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}
