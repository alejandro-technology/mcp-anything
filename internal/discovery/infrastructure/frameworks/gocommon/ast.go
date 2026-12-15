package gocommon

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ParsedGoFile holds a parsed Go source file and its resolved import table.
type ParsedGoFile struct {
	Path    string
	RelPath string
	Package string
	AST     *ast.File
	Imports map[string]string // local alias (or base pkg name) -> import path
}

// StructInfo indexes a named Go struct declaration.
type StructInfo struct {
	Name    string
	Package string
	RelFile string
	Line    int
	Doc     string
	Type    *ast.StructType
	File    *ParsedGoFile
}

// FuncInfo indexes a Go function or method declaration.
type FuncInfo struct {
	Name     string
	Receiver string // receiver struct type name (without *), empty for top-level func
	Package  string
	RelFile  string
	Line     int
	Doc      string
	Decl     *ast.FuncDecl
	File     *ParsedGoFile
}

// ParsedProject is an indexed Go AST snapshot of a local repository.
type ParsedProject struct {
	RootDir      string
	GoMod        *GoModInfo
	FileSet      *token.FileSet
	Files        []*ParsedGoFile
	Structs      map[string]*StructInfo // keyed by "pkg.Name" and "Name"
	NamedTypes   map[string]ast.Expr    // keyed by "pkg.Name" and "Name"
	Funcs        map[string]*FuncInfo   // keyed by "pkg.Name", "Recv.Name", and "Name"
	StringConsts map[string]string      // keyed by "pkg.Name" and "Name"
}

var skipGoDirs = map[string]bool{
	"vendor":       true,
	"testdata":     true,
	"node_modules": true,
	".git":         true,
	"dist":         true,
	"build":        true,
}

// ParseProject parses all non-test .go files under rootDir in deterministic
// lexicographical order and indexes structs, named types, functions, and string constants.
func ParseProject(ctx context.Context, rootDir string) (*ParsedProject, error) {
	cleanRoot := filepath.Clean(rootDir)
	mod, _ := ReadGoMod(cleanRoot)

	var goFiles []string
	err := filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != cleanRoot && (skipGoDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		goFiles = append(goFiles, filepath.Clean(path))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(goFiles)

	fset := token.NewFileSet()
	proj := &ParsedProject{
		RootDir:      cleanRoot,
		GoMod:        mod,
		FileSet:      fset,
		Structs:      map[string]*StructInfo{},
		NamedTypes:   map[string]ast.Expr{},
		Funcs:        map[string]*FuncInfo{},
		StringConsts: map[string]string{},
	}

	for _, fullPath := range goFiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		af, err := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
		if err != nil {
			// Skip unparseable files rather than aborting entire project
			continue
		}
		rel, err := filepath.Rel(cleanRoot, fullPath)
		if err != nil {
			rel = fullPath
		}
		pf := &ParsedGoFile{
			Path:    fullPath,
			RelPath: filepath.ToSlash(rel),
			Package: af.Name.Name,
			AST:     af,
			Imports: extractImports(af),
		}
		proj.Files = append(proj.Files, pf)
		proj.indexFile(pf)
	}
	return proj, nil
}

func extractImports(af *ast.File) map[string]string {
	out := map[string]string{}
	for _, imp := range af.Imports {
		pathVal, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		var alias string
		if imp.Name != nil && imp.Name.Name != "_" && imp.Name.Name != "." {
			alias = imp.Name.Name
		} else {
			parts := strings.Split(pathVal, "/")
			alias = parts[len(parts)-1]
			// Handle major version suffix like github.com/labstack/echo/v4 -> echo
			if len(alias) >= 2 && alias[0] == 'v' && alias[1] >= '0' && alias[1] <= '9' && len(parts) >= 2 {
				alias = parts[len(parts)-2]
			}
		}
		if alias != "" {
			out[alias] = pathVal
		}
	}
	return out
}

func (p *ParsedProject) indexFile(pf *ParsedGoFile) {
	for _, decl := range pf.AST.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					doc := s.Doc
					if doc == nil {
						doc = d.Doc
					}
					if st, ok := s.Type.(*ast.StructType); ok {
						info := &StructInfo{
							Name:    s.Name.Name,
							Package: pf.Package,
							RelFile: pf.RelPath,
							Line:    p.LineOf(s.Pos()),
							Doc:     CleanGoDoc(doc),
							Type:    st,
							File:    pf,
						}
						p.Structs[pf.Package+"."+s.Name.Name] = info
						if _, exists := p.Structs[s.Name.Name]; !exists {
							p.Structs[s.Name.Name] = info
						}
					} else {
						p.NamedTypes[pf.Package+"."+s.Name.Name] = s.Type
						if _, exists := p.NamedTypes[s.Name.Name]; !exists {
							p.NamedTypes[s.Name.Name] = s.Type
						}
					}
				case *ast.ValueSpec:
					if d.Tok == token.CONST || d.Tok == token.VAR {
						for i, name := range s.Names {
							if i < len(s.Values) {
								if val, ok := evalBasicString(s.Values[i]); ok {
									p.StringConsts[pf.Package+"."+name.Name] = val
									if _, exists := p.StringConsts[name.Name]; !exists {
										p.StringConsts[name.Name] = val
									}
								}
							}
						}
					}
				}
			}
		case *ast.FuncDecl:
			recv := receiverTypeName(d.Recv)
			fi := &FuncInfo{
				Name:     d.Name.Name,
				Receiver: recv,
				Package:  pf.Package,
				RelFile:  pf.RelPath,
				Line:     p.LineOf(d.Pos()),
				Doc:      CleanGoDoc(d.Doc),
				Decl:     d,
				File:     pf,
			}
			if recv != "" {
				p.Funcs[pf.Package+"."+recv+"."+d.Name.Name] = fi
				p.Funcs[recv+"."+d.Name.Name] = fi
				if _, exists := p.Funcs[d.Name.Name]; !exists {
					p.Funcs[d.Name.Name] = fi
				}
			} else {
				p.Funcs[pf.Package+"."+d.Name.Name] = fi
				if _, exists := p.Funcs[d.Name.Name]; !exists {
					p.Funcs[d.Name.Name] = fi
				}
			}
		}
	}
}

func receiverTypeName(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	t := fl.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if idx, ok := t.(*ast.IndexExpr); ok {
		t = idx.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// LineOf returns the 1-based line number of pos.
func (p *ParsedProject) LineOf(pos token.Pos) int {
	if !pos.IsValid() || p.FileSet == nil {
		return 0
	}
	return p.FileSet.Position(pos).Line
}

// EvalStringExpr evaluates string literals, string constants, and string `+` concatenation.
func (p *ParsedProject) EvalStringExpr(expr ast.Expr, pf *ParsedGoFile) (string, bool) {
	if expr == nil {
		return "", false
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		}
	case *ast.Ident:
		if pf != nil {
			if v, ok := p.StringConsts[pf.Package+"."+e.Name]; ok {
				return v, true
			}
		}
		if v, ok := p.StringConsts[e.Name]; ok {
			return v, true
		}
	case *ast.SelectorExpr:
		if pkgIdent, ok := e.X.(*ast.Ident); ok {
			if v, ok := p.StringConsts[pkgIdent.Name+"."+e.Sel.Name]; ok {
				return v, true
			}
		}
		if v, ok := p.StringConsts[e.Sel.Name]; ok {
			return v, true
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			l, lok := p.EvalStringExpr(e.X, pf)
			r, rok := p.EvalStringExpr(e.Y, pf)
			if lok && rok {
				return l + r, true
			}
		}
	case *ast.ParenExpr:
		return p.EvalStringExpr(e.X, pf)
	}
	return "", false
}

func evalBasicString(expr ast.Expr) (string, bool) {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		s, err := strconv.Unquote(lit.Value)
		return s, err == nil
	}
	return "", false
}

// ResolveHandler resolves a handler AST expression (`createUser`, `h.CreateUser`,
// `http.HandlerFunc(fn)`, or inline `func(...) { ... }`) into its *FuncInfo,
// inline *ast.FuncLit, and display name.
func (p *ParsedProject) ResolveHandler(expr ast.Expr, pf *ParsedGoFile) (*FuncInfo, *ast.FuncLit, string) {
	if expr == nil {
		return nil, nil, ""
	}
	switch e := expr.(type) {
	case *ast.FuncLit:
		return nil, e, ""
	case *ast.Ident:
		if pf != nil {
			if fi, ok := p.Funcs[pf.Package+"."+e.Name]; ok {
				return fi, nil, fi.Name
			}
		}
		if fi, ok := p.Funcs[e.Name]; ok {
			return fi, nil, fi.Name
		}
		return nil, nil, e.Name
	case *ast.SelectorExpr:
		methodName := e.Sel.Name
		if pkgOrVar, ok := e.X.(*ast.Ident); ok {
			// Try pkg.Func
			if fi, ok := p.Funcs[pkgOrVar.Name+"."+methodName]; ok {
				return fi, nil, fi.Name
			}
		}
		// Try receiver method by name across structs
		for _, fi := range p.Funcs {
			if fi.Name == methodName && fi.Receiver != "" {
				return fi, nil, fi.Name
			}
		}
		if fi, ok := p.Funcs[methodName]; ok {
			return fi, nil, fi.Name
		}
		return nil, nil, methodName
	case *ast.CallExpr:
		// Unwrap adapters like http.HandlerFunc(createUser) or authMiddleware(createUser)
		if len(e.Args) > 0 {
			for i := len(e.Args) - 1; i >= 0; i-- {
				if fi, lit, name := p.ResolveHandler(e.Args[i], pf); fi != nil || lit != nil {
					return fi, lit, name
				}
			}
		}
	}
	return nil, nil, ""
}

// FindStruct looks up a struct declaration by name, preferring currentPkg.
func (p *ParsedProject) FindStruct(name, currentPkg string) *StructInfo {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if strings.Contains(name, ".") {
		if st, ok := p.Structs[name]; ok {
			return st
		}
		parts := strings.Split(name, ".")
		name = parts[len(parts)-1]
	}
	if currentPkg != "" {
		if st, ok := p.Structs[currentPkg+"."+name]; ok {
			return st
		}
	}
	return p.Structs[name]
}

// DetectListenPort inspects AST calls and http.Server literals for address
// strings like ":8080" or "localhost:3000". Returns defaultPort if none found.
func (p *ParsedProject) DetectListenPort(defaultPort int) int {
	if defaultPort <= 0 {
		defaultPort = 8080
	}
	for _, pf := range p.Files {
		found := 0
		ast.Inspect(pf.AST, func(n ast.Node) bool {
			if found > 0 {
				return false
			}
			switch x := n.(type) {
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "ListenAndServe", "ListenAndServeTLS", "Run", "Start", "Listen":
					if len(x.Args) > 0 {
						if addr, ok := p.EvalStringExpr(x.Args[0], pf); ok {
							if port := extractPortFromAddr(addr); port > 0 {
								found = port
								return false
							}
						}
					}
				}
			case *ast.KeyValueExpr:
				if id, ok := x.Key.(*ast.Ident); ok && id.Name == "Addr" {
					if addr, ok := p.EvalStringExpr(x.Value, pf); ok {
						if port := extractPortFromAddr(addr); port > 0 {
							found = port
							return false
						}
					}
				}
			}
			return true
		})
		if found > 0 {
			return found
		}
	}
	return defaultPort
}

func extractPortFromAddr(addr string) int {
	addr = strings.TrimSpace(addr)
	idx := strings.LastIndexByte(addr, ':')
	if idx < 0 || idx+1 >= len(addr) {
		return 0
	}
	n, err := strconv.Atoi(addr[idx+1:])
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}

// CleanGoDoc normalizes a Go comment group into trimmed documentation text.
func CleanGoDoc(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	text := strings.TrimSpace(cg.Text())
	if text == "" {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, " ")
}

// SplitSummaryDescription splits a Go doc comment into a concise 1-line summary
// and full description.
func SplitSummaryDescription(doc string) (string, string) {
	doc = strings.TrimSpace(doc)
	if doc == "" {
		return "", ""
	}
	summary := doc
	if idx := strings.Index(doc, ". "); idx > 0 {
		summary = doc[:idx+1]
	} else if len(summary) > 120 {
		summary = summary[:117] + "..."
	}
	return summary, doc
}

// LooksLikeAuthName reports whether a middleware or function identifier suggests
// bearer/JWT authentication.
func LooksLikeAuthName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, kw := range []string{"auth", "jwt", "bearer", "requireauth", "protected", "token"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// ExprName returns the trailing identifier of an Ident, SelectorExpr, or CallExpr.
func ExprName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		return ExprName(e.Fun)
	default:
		return ""
	}
}

// CollectLocalVarTypes scans a function body for local variable declarations
// (`var req CreateUserReq`, `req := CreateUserReq{}`, `req := &CreateUserReq{}`,
// `req := new(CreateUserReq)`) and maps variable name -> type name.
func CollectLocalVarTypes(body *ast.BlockStmt) map[string]string {
	out := map[string]string{}
	if body == nil {
		return out
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.ValueSpec:
			typeName := TypeExprName(s.Type)
			for i, name := range s.Names {
				if typeName != "" {
					out[name.Name] = typeName
				} else if i < len(s.Values) {
					if tn := InferExprTypeName(s.Values[i]); tn != "" {
						out[name.Name] = tn
					}
				}
			}
		case *ast.AssignStmt:
			for i, lhs := range s.Lhs {
				id, ok := lhs.(*ast.Ident)
				if !ok || i >= len(s.Rhs) {
					continue
				}
				if tn := InferExprTypeName(s.Rhs[i]); tn != "" {
					out[id.Name] = tn
				}
			}
		}
		return true
	})
	return out
}

// TypeExprName extracts the named type identifier from `T`, `*T`, `pkg.T`, `*pkg.T`.
func TypeExprName(expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok {
			return pkg.Name + "." + t.Sel.Name
		}
		return t.Sel.Name
	default:
		return ""
	}
}

// InferExprTypeName infers the struct type name from `T{}`, `&T{}`, or `new(T)`.
func InferExprTypeName(expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	if unary, ok := expr.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expr = unary.X
	}
	switch e := expr.(type) {
	case *ast.CompositeLit:
		return TypeExprName(e.Type)
	case *ast.CallExpr:
		if id, ok := e.Fun.(*ast.Ident); ok && id.Name == "new" && len(e.Args) == 1 {
			return TypeExprName(e.Args[0])
		}
	}
	return ""
}

// UnwrapAddrIdent returns the variable name from `&req` or `req`.
func UnwrapAddrIdent(expr ast.Expr) string {
	if expr == nil {
		return ""
	}
	if unary, ok := expr.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expr = unary.X
	}
	if id, ok := expr.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}
