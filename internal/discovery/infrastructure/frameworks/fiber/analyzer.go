package fiber

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/gocommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer statically extracts Fiber routes into the canonical IR.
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

// NewAnalyzer creates a Fiber framework analyzer.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

func (a *Analyzer) Name() string { return "fiber" }

// Detect reports whether rootDir requires Fiber.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return gocommon.DetectGoDependency(ctx, rootDir, "fiber.detect", "github.com/gofiber/fiber")
}

func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	const op = "fiber.analyze"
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

	s := &scanner{ctx: ctx, root: root, proj: proj, apps: map[string]bool{}, groups: map[string]groupInfo{}}
	s.indexApps()
	s.indexGroups()
	s.scanRoutes()
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}
	gocommon.SortEndpoints(s.endpoints)

	ir, err := gocommon.BuildIR(gocommon.BuildOptions{
		Framework:   "fiber",
		RootDir:     root,
		GoMod:       proj.GoMod,
		Port:        proj.DetectListenPort(3000),
		Endpoints:   s.endpoints,
		Warnings:    s.warnings,
		GeneratedAt: a.now(),
	})
	if err != nil {
		return nil, err
	}
	return ir, nil
}

type groupInfo struct {
	path string
	auth bool
}

type scanner struct {
	ctx       context.Context
	root      string
	proj      *gocommon.ParsedProject
	apps      map[string]bool
	groups    map[string]groupInfo
	endpoints []gocommon.EndpointSpec
	warnings  shared.Diagnostics
}

func (s *scanner) indexApps() {
	for _, pf := range s.proj.Files {
		for _, decl := range pf.AST.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range value.Names {
					if i < len(value.Values) && s.isFiberNew(value.Values[i], pf) {
						s.apps[name.Name] = true
					}
				}
			}
		}
		for _, decl := range pf.AST.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				assign, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, lhs := range assign.Lhs {
					id, ok := lhs.(*ast.Ident)
					if ok && i < len(assign.Rhs) && s.isFiberNew(assign.Rhs[i], pf) {
						s.apps[id.Name] = true
					}
				}
				return true
			})
		}
	}
}

func (s *scanner) isFiberNew(expr ast.Expr, pf *gocommon.ParsedGoFile) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "New" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	return strings.Contains(pf.Imports[id.Name], "github.com/gofiber/fiber")
}

// indexGroups reaches a fixed point so declarations can refer to parent groups
// declared elsewhere in a file or in another source file.
func (s *scanner) indexGroups() {
	for pass := 0; pass <= len(s.proj.Files); pass++ {
		changed := false
		for _, pf := range s.proj.Files {
			ast.Inspect(pf.AST, func(n ast.Node) bool {
				assign, ok := n.(*ast.AssignStmt)
				if !ok {
					return true
				}
				for i, lhs := range assign.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok || i >= len(assign.Rhs) {
						continue
					}
					call, ok := assign.Rhs[i].(*ast.CallExpr)
					if !ok {
						continue
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Group" || len(call.Args) == 0 {
						continue
					}
					recv, ok := sel.X.(*ast.Ident)
					if !ok {
						continue
					}
					parent, isApp := s.groups[recv.Name]
					if !isApp {
						if !s.apps[recv.Name] {
							continue
						}
						parent = groupInfo{path: "/"}
					}
					part, ok := s.proj.EvalStringExpr(call.Args[0], pf)
					if !ok {
						continue
					}
					next := groupInfo{path: gocommon.NormalizeRoutePath(parent.path, part), auth: parent.auth || hasAuthArgs(call.Args[1:], pf)}
					if previous, exists := s.groups[id.Name]; !exists || previous != next {
						s.groups[id.Name] = next
						changed = true
					}
				}
				return true
			})
		}
		if !changed {
			break
		}
	}
	// Group.Use(middleware) protects every route registered on that group.
	for _, pf := range s.proj.Files {
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Use" {
				return true
			}
			recv, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			info, exists := s.groups[recv.Name]
			if exists && hasAuthArgs(call.Args, pf) {
				info.auth = true
				s.groups[recv.Name] = info
			}
			return true
		})
	}
	for changed := true; changed; {
		changed = false
		for childName, child := range s.groups {
			if child.auth {
				continue
			}
			for parentName, parent := range s.groups {
				if parentName != childName && parent.auth && strings.HasPrefix(child.path, strings.TrimSuffix(parent.path, "/")+"/") {
					child.auth = true
					s.groups[childName] = child
					changed = true
					break
				}
			}
		}
	}
}

func (s *scanner) scanRoutes() {
	for _, pf := range s.proj.Files {
		if err := s.ctx.Err(); err != nil {
			return
		}
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			recv, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			base := groupInfo{path: "/"}
			if group, exists := s.groups[recv.Name]; exists {
				base = group
			} else if !s.apps[recv.Name] {
				return true
			}
			method, args, ok := routeCall(sel.Sel.Name, call.Args)
			if !ok || len(args) < 2 {
				return true
			}
			path, ok := s.proj.EvalStringExpr(args[0], pf)
			if !ok {
				return true
			}
			s.addRoute(pf, call, method, gocommon.NormalizeRoutePath(base.path, path), args[1:], base.auth)
			return true
		})
	}
}

func routeCall(name string, args []ast.Expr) (shared.HTTPMethod, []ast.Expr, bool) {
	if strings.EqualFold(name, "Add") {
		if len(args) < 3 {
			return "", nil, false
		}
		raw, ok := routeMethodExpr(args[0])
		if !ok {
			return "", nil, false
		}
		method, ok := gocommon.HTTPMethodFromName(raw)
		return method, args[1:], ok
	}
	method, ok := gocommon.HTTPMethodFromName(name)
	if !ok || len(args) < 2 {
		return "", nil, false
	}
	return method, args, true
}

func routeMethodExpr(expr ast.Expr) (string, bool) {
	if raw, ok := stringLiteral(expr); ok {
		return raw, true
	}
	name := gocommon.ExprName(expr)
	if strings.HasPrefix(name, "Method") {
		name = strings.TrimPrefix(name, "Method")
		if _, ok := gocommon.HTTPMethodFromName(name); ok {
			return name, true
		}
	}
	return "", false
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

func (s *scanner) addRoute(pf *gocommon.ParsedGoFile, call *ast.CallExpr, method shared.HTTPMethod, path string, args []ast.Expr, inheritedAuth bool) {
	if len(args) == 0 {
		return
	}
	fn, inline, handlerName := s.proj.ResolveHandler(args[len(args)-1], pf)
	if fn == nil && inline == nil {
		return
	}
	body := (*ast.BlockStmt)(nil)
	doc := ""
	if fn != nil {
		body, doc = fn.Decl.Body, fn.Doc
	} else {
		body = inline.Body
	}
	line := s.proj.LineOf(call.Pos())
	rel := pf.RelPath
	endpoint := gocommon.EndpointSpec{
		Method: method, Path: path, Group: gocommon.NormalizeGroup("", path),
		OperationHint: handlerName, RelFile: rel, Line: line,
		DescriptionSource: shared.DescriptionSynthesized,
	}
	if strings.TrimSpace(doc) != "" {
		endpoint.Summary, endpoint.Description = gocommon.SplitSummaryDescription(doc)
		endpoint.DescriptionSource = shared.DescriptionJSDoc
	} else {
		endpoint.Summary = fmt.Sprintf("%s %s", method, path)
		endpoint.Description = endpoint.Summary
	}
	endpoint.RequiresBearerAuth = inheritedAuth || hasAuthArgs(args[:len(args)-1], pf)

	localTypes := gocommon.CollectLocalVarTypes(body)
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		argName := ""
		if len(call.Args) > 0 {
			argName = gocommon.UnwrapAddrIdent(call.Args[0])
		}
		switch sel.Sel.Name {
		case "BodyParser":
			if typeName := localTypes[argName]; typeName != "" {
				endpoint.BodySchema, _ = s.proj.ResolveStructJSONSchema(typeName, fnPackage(fn, pf))
				endpoint.BodyRequired = true
				endpoint.ContentType = shared.ContentTypeJSON
			}
		case "QueryParser", "ParamsParser", "ReqHeaderParser":
			if typeName := localTypes[argName]; typeName != "" {
				mode := gocommon.BindQuery
				switch sel.Sel.Name {
				case "ParamsParser":
					mode = gocommon.BindPath
				case "ReqHeaderParser":
					mode = gocommon.BindHeader
				}
				params, _, _ := s.proj.ExtractStructBinding(typeName, fnPackage(fn, pf), mode)
				endpoint.Params = append(endpoint.Params, params...)
			}
		case "Params", "ParamsInt", "Query", "QueryInt", "QueryBool":
			if len(call.Args) > 0 {
				wire, ok := s.proj.EvalStringExpr(call.Args[0], pf)
				if ok && strings.TrimSpace(wire) != "" {
					loc, schemaType := shared.ParamInQuery, shared.TypeString
					if sel.Sel.Name == "Params" || sel.Sel.Name == "ParamsInt" {
						loc = shared.ParamInPath
					}
					if sel.Sel.Name == "ParamsInt" || sel.Sel.Name == "QueryInt" {
						schemaType = shared.TypeInteger
					} else if sel.Sel.Name == "QueryBool" {
						schemaType = shared.TypeBoolean
					}
					endpoint.Params = append(endpoint.Params, gocommon.ParamSpec{WireName: wire, ArgName: wire, In: loc, Required: loc == shared.ParamInPath, Schema: &shared.SchemaNode{Type: schemaType}, Line: s.proj.LineOf(call.Pos())})
				}
			}
		case "Get":
			if len(call.Args) > 0 {
				if header, ok := s.proj.EvalStringExpr(call.Args[0], pf); ok {
					if strings.EqualFold(header, "Authorization") {
						endpoint.RequiresBearerAuth = true
					} else {
						endpoint.Params = append(endpoint.Params, gocommon.ParamSpec{WireName: header, ArgName: header, In: shared.ParamInHeader, Schema: &shared.SchemaNode{Type: shared.TypeString}, Line: s.proj.LineOf(call.Pos())})
					}
				}
			}
		}
		return true
	})
	s.endpoints = append(s.endpoints, endpoint)
}

func fnPackage(fn *gocommon.FuncInfo, pf *gocommon.ParsedGoFile) string {
	if fn != nil {
		return fn.Package
	}
	return pf.Package
}

func hasAuthArgs(args []ast.Expr, pf *gocommon.ParsedGoFile) bool {
	for _, arg := range args {
		if gocommon.LooksLikeAuthName(gocommon.ExprName(arg)) {
			return true
		}
	}
	return false
}
