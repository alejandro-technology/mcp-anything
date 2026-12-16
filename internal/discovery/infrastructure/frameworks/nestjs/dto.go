package nestjs

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// DTOResolver statically resolves TypeScript type expressions (DTOs, enums,
// interfaces, classes and utility/mapped types) into canonical SchemaNodes.
type DTOResolver struct {
	rootDir    string
	baseURLDir string
	paths      map[string][]string
	files      map[string]*ParsedFile
}

// NewDTOResolver creates a resolver rooted at rootDir, loading tsconfig.json
// compilerOptions.baseUrl and compilerOptions.paths when present.
func NewDTOResolver(rootDir string) (*DTOResolver, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}
	absRoot = filepath.Clean(absRoot)
	r := &DTOResolver{
		rootDir:    absRoot,
		baseURLDir: absRoot,
		files:      map[string]*ParsedFile{},
	}
	raw, err := os.ReadFile(filepath.Join(absRoot, "tsconfig.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return r, nil
		}
		return nil, err
	}
	var cfg struct {
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(stripJSONC(raw), &cfg); err != nil {
		return nil, fmt.Errorf("nestjs: parse tsconfig.json: %w", err)
	}
	base := strings.TrimSpace(cfg.CompilerOptions.BaseURL)
	if base == "" {
		base = "."
	}
	if filepath.IsAbs(base) {
		r.baseURLDir = filepath.Clean(base)
	} else {
		r.baseURLDir = filepath.Clean(filepath.Join(absRoot, base))
	}
	r.paths = cfg.CompilerOptions.Paths
	return r, nil
}

// ResolveType resolves a TypeScript type expression written in fromFile into a
// canonical SchemaNode. The returned node is always sanitized so it satisfies
// the IR validator's schema invariants.
func (r *DTOResolver) ResolveType(fromFile, typeExpr string, line int) (*shared.SchemaNode, shared.Diagnostics) {
	absFile := r.resolveFilePath(fromFile)
	ctx := &resolveCtx{r: r, visiting: map[string]bool{}, cycleTargets: map[string]bool{}}
	node := ctx.resolve(absFile, strings.TrimSpace(typeExpr), line)
	return sanitizeSchema(node), ctx.diags
}

// GuardRequiresBearerAuth reports whether a NestJS guard expression requires
// Bearer authentication by checking its name or walking its class inheritance.
func (r *DTOResolver) GuardRequiresBearerAuth(fromFile, guardExpr string) bool {
	curName := cleanGuardName(guardExpr)
	if curName == "" {
		return false
	}
	low := strings.ToLower(curName)
	if strings.Contains(low, "jwt") || strings.Contains(low, "auth") {
		return true
	}
	if r == nil {
		return false
	}
	curFile := r.resolveFilePath(fromFile)
	visited := map[string]bool{}
	for depth := 0; depth < 10 && curName != ""; depth++ {
		key := curFile + "#" + curName
		if visited[key] {
			return false
		}
		visited[key] = true
		sym, ok := r.findSymbol(curFile, curName, map[string]bool{})
		if !ok || sym.kind != symClass || sym.class == nil {
			return false
		}
		ext := strings.TrimSpace(sym.class.Extends)
		if ext == "" {
			return false
		}
		extLow := strings.ToLower(ext)
		if strings.Contains(extLow, "jwt") || strings.Contains(extLow, "auth") {
			return true
		}
		curName = cleanGuardName(ext)
		curFile = sym.file
	}
	return false
}

func cleanGuardName(expr string) string {
	s := strings.TrimSpace(expr)
	s = strings.TrimPrefix(s, "new ")
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "<("); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func (r *DTOResolver) resolveFilePath(p string) string {
	if strings.TrimSpace(p) == "" {
		return r.rootDir
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return filepath.Clean(filepath.Join(r.rootDir, p))
}

func (r *DTOResolver) relPath(abs string) string {
	rel, err := filepath.Rel(r.rootDir, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(rel)
}

func (r *DTOResolver) loadFile(abs string) *ParsedFile {
	if pf, ok := r.files[abs]; ok {
		return pf
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		r.files[abs] = nil
		return nil
	}
	pf, err := ParseFile(abs, data)
	if err != nil {
		pf = nil
	}
	r.files[abs] = pf
	return pf
}

func (r *DTOResolver) resolveModule(fromFileAbs, module string) string {
	module = strings.TrimSpace(module)
	if module == "" {
		return ""
	}
	dir := filepath.Dir(fromFileAbs)
	if strings.HasPrefix(module, ".") || filepath.IsAbs(module) {
		base := module
		if !filepath.IsAbs(base) {
			base = filepath.Join(dir, module)
		}
		return candidateFile(base)
	}
	patterns := make([]string, 0, len(r.paths))
	for p := range r.paths {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)
	for _, pat := range patterns {
		targets := r.paths[pat]
		if strings.Contains(pat, "*") {
			idx := strings.Index(pat, "*")
			pre, suf := pat[:idx], pat[idx+1:]
			if len(module) < len(pre)+len(suf) || !strings.HasPrefix(module, pre) || !strings.HasSuffix(module, suf) {
				continue
			}
			star := module[len(pre) : len(module)-len(suf)]
			for _, t := range targets {
				cand := strings.Replace(t, "*", star, 1)
				if !filepath.IsAbs(cand) {
					cand = filepath.Join(r.baseURLDir, cand)
				}
				if p := candidateFile(cand); p != "" {
					return p
				}
			}
		} else if pat == module {
			for _, t := range targets {
				cand := t
				if !filepath.IsAbs(cand) {
					cand = filepath.Join(r.baseURLDir, cand)
				}
				if p := candidateFile(cand); p != "" {
					return p
				}
			}
		}
	}
	base := module
	if !filepath.IsAbs(base) {
		base = filepath.Join(r.baseURLDir, module)
	}
	return candidateFile(base)
}

func candidateFile(base string) string {
	base = filepath.Clean(base)
	var candidates []string
	if strings.HasSuffix(base, ".ts") {
		candidates = append(candidates, base)
	}
	candidates = append(candidates, base+".ts", filepath.Join(base, "index.ts"))
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return filepath.Clean(c)
		}
	}
	return ""
}

type symbolKind int

const (
	symClass symbolKind = iota
	symInterface
	symEnum
	symAlias
)

type resolvedSymbol struct {
	kind  symbolKind
	name  string
	file  string
	class *ClassDecl
	iface *InterfaceDecl
	enum  *EnumDecl
	alias *TypeAliasDecl
}

func findLocalSymbol(pf *ParsedFile, name string) (*resolvedSymbol, bool) {
	for i := range pf.Classes {
		if pf.Classes[i].Name == name {
			return &resolvedSymbol{kind: symClass, name: name, file: pf.File, class: &pf.Classes[i]}, true
		}
	}
	for i := range pf.Interfaces {
		if pf.Interfaces[i].Name == name {
			return &resolvedSymbol{kind: symInterface, name: name, file: pf.File, iface: &pf.Interfaces[i]}, true
		}
	}
	for i := range pf.Enums {
		if pf.Enums[i].Name == name {
			return &resolvedSymbol{kind: symEnum, name: name, file: pf.File, enum: &pf.Enums[i]}, true
		}
	}
	for i := range pf.TypeAliases {
		if pf.TypeAliases[i].Name == name {
			return &resolvedSymbol{kind: symAlias, name: name, file: pf.File, alias: &pf.TypeAliases[i]}, true
		}
	}
	return nil, false
}

func (r *DTOResolver) findSymbol(fileAbs, name string, seen map[string]bool) (*resolvedSymbol, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, false
	}
	key := fileAbs + "#" + name
	if seen[key] {
		return nil, false
	}
	seen[key] = true
	pf := r.loadFile(fileAbs)
	if pf == nil {
		return nil, false
	}
	if sym, ok := findLocalSymbol(pf, name); ok {
		return sym, true
	}
	if i := strings.Index(name, "."); i > 0 {
		ns, member := name[:i], name[i+1:]
		for _, imp := range pf.Imports {
			if imp.NamespaceImport == ns {
				if target := r.resolveModule(fileAbs, imp.Module); target != "" {
					if sym, ok := r.findSymbol(target, member, seen); ok {
						return sym, true
					}
				}
			}
		}
	}
	for _, imp := range pf.Imports {
		for _, sp := range imp.Specifiers {
			local := sp.Alias
			if local == "" {
				local = sp.Name
			}
			if local != name {
				continue
			}
			target := r.resolveModule(fileAbs, imp.Module)
			if target == "" {
				continue
			}
			if sym, ok := r.findSymbol(target, sp.Name, seen); ok {
				return sym, true
			}
		}
		if imp.DefaultImport == name {
			target := r.resolveModule(fileAbs, imp.Module)
			if target != "" {
				if sym, ok := r.findSymbol(target, name, seen); ok {
					return sym, true
				}
			}
		}
	}
	for _, re := range pf.ReExports {
		if re.Module == "" {
			continue
		}
		target := r.resolveModule(fileAbs, re.Module)
		if target == "" {
			continue
		}
		if re.Wildcard {
			if sym, ok := r.findSymbol(target, name, seen); ok {
				return sym, true
			}
			continue
		}
		for _, sp := range re.Names {
			local := sp.Alias
			if local == "" {
				local = sp.Name
			}
			if local != name {
				continue
			}
			if sym, ok := r.findSymbol(target, sp.Name, seen); ok {
				return sym, true
			}
		}
	}
	return nil, false
}

type resolveCtx struct {
	r            *DTOResolver
	visiting     map[string]bool
	cycleTargets map[string]bool
	diags        shared.Diagnostics
}

func (c *resolveCtx) warn(code, file string, line int, format string, args ...any) {
	d := shared.NewWarning(code, "", format, args...)
	d.File = c.r.relPath(file)
	d.Line = line
	c.diags = append(c.diags, d)
}

func anyNode() *shared.SchemaNode {
	return &shared.SchemaNode{Type: shared.TypeAny}
}

func (c *resolveCtx) resolve(file, expr string, line int) *shared.SchemaNode {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return anyNode()
	}
	if strings.HasPrefix(expr, "readonly ") {
		expr = strings.TrimSpace(expr[len("readonly "):])
		if expr == "" {
			return anyNode()
		}
	}
	if strings.HasPrefix(expr, "|") {
		expr = strings.TrimSpace(expr[1:])
	}
	if strings.HasSuffix(expr, "|") {
		expr = strings.TrimSpace(expr[:len(expr)-1])
	}
	if strings.HasPrefix(expr, "&") {
		expr = strings.TrimSpace(expr[1:])
	}
	if strings.HasSuffix(expr, "&") {
		expr = strings.TrimSpace(expr[:len(expr)-1])
	}
	if expr == "" {
		return anyNode()
	}
	if parts := SplitTopLevel(expr, '|'); len(parts) > 1 {
		return c.resolveUnion(file, expr, parts, line)
	}
	if parts := SplitTopLevel(expr, '&'); len(parts) > 1 {
		return c.resolveIntersection(file, expr, parts, line)
	}
	if inner, ok := stripArraySuffix(expr); ok {
		item := c.resolve(file, inner, line)
		if item == nil {
			item = anyNode()
		}
		return &shared.SchemaNode{Type: shared.TypeArray, Items: item}
	}
	if inner, ok := unwrapDelimited(expr, '(', ')'); ok {
		return c.resolve(file, inner, line)
	}
	if inner, ok := unwrapDelimited(expr, '{', '}'); ok {
		return c.resolveInlineObject(file, inner, line)
	}
	if n, ok := primitiveType(expr); ok {
		return n
	}
	if s, ok := ParseStringLiteral(expr); ok {
		return &shared.SchemaNode{Type: shared.TypeString, Enum: []any{s}}
	}
	if n, ok := numericLiteralSchema(expr); ok {
		return n
	}
	if expr == "true" || expr == "false" {
		return &shared.SchemaNode{Type: shared.TypeBoolean, Enum: []any{expr == "true"}}
	}
	if isComplexTypeExpr(expr) {
		c.warn(shared.CodeUnsupportedType, file, line, "tipo complejo %q no soportado; se degrada a any", expr)
		return anyNode()
	}
	if head, args, ok := splitGeneric(expr); ok {
		return c.resolveGeneric(file, head, args, expr, line)
	}
	return c.resolveNamed(file, expr, line)
}

func isComplexTypeExpr(expr string) bool {
	s := strings.TrimSpace(expr)
	if strings.HasPrefix(s, "keyof ") || strings.Contains(s, "keyof ") {
		return true
	}
	if strings.Contains(s, " in ") && strings.Contains(s, "[") {
		return true
	}
	if strings.Contains(s, "infer ") {
		return true
	}
	if strings.Contains(s, " extends ") && strings.Contains(s, "?") {
		return true
	}
	return false
}

func primitiveType(expr string) (*shared.SchemaNode, bool) {
	switch expr {
	case "string":
		return &shared.SchemaNode{Type: shared.TypeString}, true
	case "number":
		return &shared.SchemaNode{Type: shared.TypeNumber}, true
	case "boolean":
		return &shared.SchemaNode{Type: shared.TypeBoolean}, true
	case "Date":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}, true
	case "any", "unknown", "object", "Object", "symbol", "void", "never":
		return anyNode(), true
	case "bigint":
		return &shared.SchemaNode{Type: shared.TypeInteger}, true
	case "null":
		return &shared.SchemaNode{Type: shared.TypeAny, Nullable: true}, true
	case "undefined":
		return anyNode(), true
	}
	return nil, false
}

func numericLiteralSchema(expr string) (*shared.SchemaNode, bool) {
	s := strings.TrimSpace(expr)
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return &shared.SchemaNode{Type: shared.TypeInteger, Enum: []any{int(n)}}, true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return &shared.SchemaNode{Type: shared.TypeNumber, Enum: []any{f}}, true
	}
	return nil, false
}

func (c *resolveCtx) resolveUnion(file, baseExpr string, parts []string, line int) *shared.SchemaNode {
	var clean []string
	hasNull := false
	for _, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		switch p {
		case "undefined":
			continue
		case "null":
			hasNull = true
			continue
		}
		clean = append(clean, p)
	}
	if len(clean) == 0 {
		n := anyNode()
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	if len(clean) == 1 {
		n := c.resolve(file, clean[0], line)
		if n == nil {
			n = anyNode()
		}
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	if vals, ok := stringLiteralUnion(clean); ok {
		n := &shared.SchemaNode{Type: shared.TypeString, Enum: vals}
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	if n, ok := numericLiteralUnion(clean); ok {
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	if vals, ok := boolLiteralUnion(clean); ok {
		n := &shared.SchemaNode{Type: shared.TypeBoolean, Enum: vals}
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	branches := make([]*shared.SchemaNode, 0, len(clean))
	for _, p := range clean {
		b := c.resolve(file, p, line)
		if b == nil {
			continue
		}
		if b.Type == shared.TypeAny && len(b.AnyOf) > 0 {
			branches = append(branches, b.AnyOf...)
			continue
		}
		branches = append(branches, b)
	}
	if len(branches) == 0 {
		n := anyNode()
		if hasNull {
			n.Nullable = true
		}
		return n
	}
	if len(branches) == 1 {
		if hasNull {
			branches[0].Nullable = true
		}
		return branches[0]
	}
	return &shared.SchemaNode{Type: shared.TypeAny, AnyOf: branches, Nullable: hasNull}
}

func (c *resolveCtx) resolveIntersection(file, baseExpr string, parts []string, line int) *shared.SchemaNode {
	var members []*shared.SchemaNode
	for _, raw := range parts {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		m := c.resolve(file, p, line)
		if m != nil {
			members = append(members, m)
		}
	}
	if len(members) == 0 {
		return anyNode()
	}
	props := map[string]*shared.SchemaNode{}
	req := map[string]bool{}
	hasObject := false
	allPlainAny := true
	for _, m := range members {
		switch {
		case m.Type == shared.TypeObject:
			hasObject = true
			allPlainAny = false
			for k, v := range m.Properties {
				props[k] = v
				if m.IsRequired(k) {
					req[k] = true
				} else {
					delete(req, k)
				}
			}
		case m.Type == shared.TypeAny && len(m.AnyOf) == 0:
			// Plain any/unknown member does not block merging object members.
		default:
			c.warn(shared.CodeUnsupportedType, file, line, "intersection type %q no soportada; se degrada a any", baseExpr)
			return anyNode()
		}
	}
	if hasObject {
		return objectNode(props, req)
	}
	if allPlainAny {
		return anyNode()
	}
	c.warn(shared.CodeUnsupportedType, file, line, "intersection type %q no soportada; se degrada a any", baseExpr)
	return anyNode()
}

func stringLiteralUnion(parts []string) ([]any, bool) {
	vals := make([]any, 0, len(parts))
	for _, p := range parts {
		v, ok := ParseStringLiteral(strings.TrimSpace(p))
		if !ok {
			return nil, false
		}
		vals = append(vals, v)
	}
	return vals, len(vals) > 0
}

func numericLiteralUnion(parts []string) (*shared.SchemaNode, bool) {
	hasFloat := false
	vals := make([]any, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if strings.ContainsAny(s, ".eE") {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil, false
			}
			hasFloat = true
			vals = append(vals, f)
			continue
		}
		if n, err := strconv.ParseInt(s, 0, 64); err == nil {
			vals = append(vals, int(n))
			continue
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, false
		}
		hasFloat = true
		vals = append(vals, f)
	}
	if hasFloat {
		conv := make([]any, 0, len(vals))
		for _, v := range vals {
			switch x := v.(type) {
			case int:
				conv = append(conv, float64(x))
			case float64:
				conv = append(conv, x)
			}
		}
		return &shared.SchemaNode{Type: shared.TypeNumber, Enum: conv}, true
	}
	return &shared.SchemaNode{Type: shared.TypeInteger, Enum: vals}, true
}

func boolLiteralUnion(parts []string) ([]any, bool) {
	vals := make([]any, 0, len(parts))
	for _, p := range parts {
		switch strings.TrimSpace(p) {
		case "true":
			vals = append(vals, true)
		case "false":
			vals = append(vals, false)
		default:
			return nil, false
		}
	}
	return vals, len(vals) > 0
}

func stripArraySuffix(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasSuffix(s, "[]") {
		return "", false
	}
	prefix := strings.TrimSpace(s[:len(s)-2])
	if prefix == "" || !isTopLevelComplete(prefix) {
		return "", false
	}
	return prefix, true
}

func isTopLevelComplete(s string) bool {
	par, br, brace, angle := 0, 0, 0, 0
	var quote byte
	esc := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '(':
			par++
		case ')':
			par--
			if par < 0 {
				return false
			}
		case '[':
			br++
		case ']':
			br--
			if br < 0 {
				return false
			}
		case '{':
			brace++
		case '}':
			brace--
			if brace < 0 {
				return false
			}
		case '<':
			angle++
		case '>':
			if i > 0 && s[i-1] == '=' {
				continue
			}
			if angle > 0 {
				angle--
			}
		}
	}
	return quote == 0 && par == 0 && br == 0 && brace == 0 && angle == 0
}

func unwrapDelimited(s string, open, close byte) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != open || s[len(s)-1] != close {
		return "", false
	}
	depth := 0
	var quote byte
	esc := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case open:
			depth++
		case close:
			depth--
			if depth == 0 && i != len(s)-1 {
				return "", false
			}
			if depth < 0 {
				return "", false
			}
		}
	}
	if depth != 0 || quote != 0 {
		return "", false
	}
	return strings.TrimSpace(s[1 : len(s)-1]), true
}

func splitGeneric(s string) (string, []string, bool) {
	s = strings.TrimSpace(s)
	open := -1
	var quote byte
	esc := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '<':
			open = i
		case '|', '&', '{', '}', '(', ')', '[', ']', ';', ',', '?', ':', '=':
			return "", nil, false
		}
		if open >= 0 {
			break
		}
	}
	if open <= 0 {
		return "", nil, false
	}
	head := strings.TrimSpace(s[:open])
	if !isSimpleTypeHead(head) {
		return "", nil, false
	}
	depth := 0
	closeIdx := -1
	quote = 0
	esc = false
	for i := open; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '<':
			depth++
		case '>':
			if i > 0 && s[i-1] == '=' {
				continue
			}
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx < 0 || strings.TrimSpace(s[closeIdx+1:]) != "" {
		return "", nil, false
	}
	inner := s[open+1 : closeIdx]
	var args []string
	for _, a := range SplitTopLevel(inner, ',') {
		a = strings.TrimSpace(a)
		if a != "" {
			args = append(args, a)
		}
	}
	return head, args, true
}

func isSimpleTypeHead(head string) bool {
	if head == "" {
		return false
	}
	for i := 0; i < len(head); i++ {
		c := head[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func (c *resolveCtx) resolveGeneric(file, head string, args []string, fullExpr string, line int) *shared.SchemaNode {
	resolveArg := func(i int) *shared.SchemaNode {
		if i < 0 || i >= len(args) {
			return anyNode()
		}
		n := c.resolve(file, args[i], line)
		if n == nil {
			return anyNode()
		}
		return n
	}
	switch head {
	case "Promise", "Readonly", "NonNullable":
		return resolveArg(0)
	case "Array", "ReadonlyArray":
		item := resolveArg(0)
		return &shared.SchemaNode{Type: shared.TypeArray, Items: item}
	case "Partial":
		n := resolveArg(0)
		if n.Type == shared.TypeObject {
			n.Required = nil
		}
		return n
	case "Required":
		n := resolveArg(0)
		if n.Type == shared.TypeObject {
			req := make([]string, 0, len(n.Properties))
			for k := range n.Properties {
				req = append(req, k)
			}
			sort.Strings(req)
			n.Required = req
		}
		return n
	case "Pick":
		n := resolveArg(0)
		if n.Type == shared.TypeObject && len(args) > 1 {
			if keys, ok := parseKeyList(args[1]); ok {
				pickKeys(n, keys)
			}
		}
		return n
	case "Omit":
		n := resolveArg(0)
		if n.Type == shared.TypeObject && len(args) > 1 {
			if keys, ok := parseKeyList(args[1]); ok {
				omitKeys(n, keys)
			}
		}
		return n
	case "Record":
		if len(args) >= 2 {
			if keys, ok := parseKeyList(args[0]); ok {
				val := resolveArg(1)
				props := make(map[string]*shared.SchemaNode, len(keys))
				req := make(map[string]bool, len(keys))
				for _, k := range keys {
					cp := *val
					props[k] = &cp
					req[k] = true
				}
				return objectNode(props, req)
			}
		}
		return &shared.SchemaNode{
			Type:                 shared.TypeObject,
			AdditionalProperties: shared.Ptr(true),
		}
	}
	sym, ok := c.r.findSymbol(file, head, map[string]bool{})
	if !ok {
		c.warn(shared.CodeUnsupportedType, file, line, "tipo genérico %q no resuelto; se degrada a any", fullExpr)
		return anyNode()
	}
	switch sym.kind {
	case symAlias:
		if len(sym.alias.TypeParams) > 0 || looksComplexAlias(sym.alias.TypeExpr) {
			c.warn(shared.CodeUnsupportedType, file, line, "alias de tipo genérico %q no soportado; se degrada a any", head)
			return anyNode()
		}
	case symClass:
		if len(sym.class.TypeParams) > 0 {
			c.warn(shared.CodeUnsupportedType, file, line, "tipo genérico %q no soportado; se degrada a any", head)
			return anyNode()
		}
	case symInterface:
		if len(sym.iface.TypeParams) > 0 {
			c.warn(shared.CodeUnsupportedType, file, line, "tipo genérico %q no soportado; se degrada a any", head)
			return anyNode()
		}
	}
	return c.resolveSymbol(file, head, sym, line)
}

func looksComplexAlias(expr string) bool {
	s := strings.TrimSpace(expr)
	if s == "" {
		return false
	}
	if strings.Contains(s, " in ") || strings.Contains(s, "keyof ") || strings.Contains(s, "infer ") {
		return true
	}
	if strings.Contains(s, " extends ") && strings.Contains(s, "?") {
		return true
	}
	return false
}

func (c *resolveCtx) resolveNamed(file, name string, line int) *shared.SchemaNode {
	name = strings.TrimSpace(name)
	sym, ok := c.r.findSymbol(file, name, map[string]bool{})
	if !ok {
		c.warn(shared.CodeUnsupportedType, file, line, "tipo %q no resuelto; se degrada a any", name)
		return anyNode()
	}
	return c.resolveSymbol(file, name, sym, line)
}

func (c *resolveCtx) resolveSymbol(file, name string, sym *resolvedSymbol, line int) *shared.SchemaNode {
	key := sym.file + "#" + sym.name
	if c.visiting[key] {
		c.cycleTargets[key] = true
		c.warn(shared.CodePartialDTO, file, line, "referencia cíclica a %q; se degrada a any", name)
		return anyNode()
	}
	c.visiting[key] = true
	defer delete(c.visiting, key)
	var node *shared.SchemaNode
	switch sym.kind {
	case symEnum:
		return enumSchema(sym.enum)
	case symAlias:
		if len(sym.alias.TypeParams) > 0 || looksComplexAlias(sym.alias.TypeExpr) {
			c.warn(shared.CodeUnsupportedType, file, line, "alias de tipo complejo %q no soportado; se degrada a any", name)
			return anyNode()
		}
		if strings.TrimSpace(sym.alias.TypeExpr) == "" {
			return anyNode()
		}
		node = c.resolve(sym.file, sym.alias.TypeExpr, sym.alias.Line)
	case symInterface:
		node = c.resolveInterface(sym)
	case symClass:
		node = c.resolveClass(sym)
	}
	if node == nil {
		node = anyNode()
	}
	if c.cycleTargets[key] {
		return anyNode()
	}
	return node
}

func enumSchema(e *EnumDecl) *shared.SchemaNode {
	if e == nil || len(e.Members) == 0 {
		return anyNode()
	}
	vals := make([]any, 0, len(e.Members))
	allString, allInt, allNumeric := true, true, true
	for _, m := range e.Members {
		v := m.Value
		vals = append(vals, v)
		switch v.(type) {
		case string:
			allInt = false
			allNumeric = false
		case int:
			allString = false
		case float64:
			allString = false
			allInt = false
		default:
			allString = false
			allInt = false
			allNumeric = false
		}
	}
	switch {
	case allString:
		return &shared.SchemaNode{Type: shared.TypeString, Enum: vals}
	case allInt:
		return &shared.SchemaNode{Type: shared.TypeInteger, Enum: vals}
	case allNumeric:
		conv := make([]any, 0, len(vals))
		for _, v := range vals {
			switch x := v.(type) {
			case int:
				conv = append(conv, float64(x))
			case float64:
				conv = append(conv, x)
			}
		}
		return &shared.SchemaNode{Type: shared.TypeNumber, Enum: conv}
	default:
		return &shared.SchemaNode{Type: shared.TypeAny, Enum: vals}
	}
}

func (c *resolveCtx) resolveInterface(sym *resolvedSymbol) *shared.SchemaNode {
	iface := sym.iface
	props := map[string]*shared.SchemaNode{}
	req := map[string]bool{}
	for _, ext := range iface.Extends {
		base := c.resolve(sym.file, ext, iface.Line)
		mergeObjectInto(props, req, base)
	}
	for _, p := range iface.Properties {
		node, optional := c.resolveProperty(sym.file, p)
		props[p.Name] = node
		if optional {
			delete(req, p.Name)
		} else {
			req[p.Name] = true
		}
	}
	return objectNode(props, req)
}

func (c *resolveCtx) resolveClass(sym *resolvedSymbol) *shared.SchemaNode {
	cls := sym.class
	props := map[string]*shared.SchemaNode{}
	req := map[string]bool{}
	ext := strings.TrimSpace(cls.Extends)
	if ext != "" {
		if name, args, ok := parseCallExpr(ext); ok && isMappedTypeName(name) {
			base := c.resolveMappedExtends(sym.file, name, args, cls.Line)
			mergeObjectInto(props, req, base)
		} else {
			base := c.resolve(sym.file, ext, cls.Line)
			mergeObjectInto(props, req, base)
		}
	}
	for _, p := range cls.Properties {
		node, optional := c.resolveProperty(sym.file, p)
		props[p.Name] = node
		if optional {
			delete(req, p.Name)
		} else {
			req[p.Name] = true
		}
	}
	return objectNode(props, req)
}

func isMappedTypeName(name string) bool {
	switch name {
	case "PartialType", "PickType", "OmitType", "IntersectionType":
		return true
	}
	return false
}

func parseCallExpr(expr string) (string, []string, bool) {
	expr = strings.TrimSpace(expr)
	open := -1
	var quote byte
	esc := false
	for i := 0; i < len(expr); i++ {
		ch := expr[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '`' {
			quote = ch
			continue
		}
		if ch == '(' {
			open = i
			break
		}
	}
	if open <= 0 || !strings.HasSuffix(expr, ")") {
		return "", nil, false
	}
	head := strings.TrimSpace(expr[:open])
	if !isSimpleTypeHead(head) {
		return "", nil, false
	}
	depth := 0
	var q2 byte
	esc2 := false
	closeIdx := -1
	for i := open; i < len(expr); i++ {
		ch := expr[i]
		if q2 != 0 {
			if esc2 {
				esc2 = false
			} else if ch == '\\' {
				esc2 = true
			} else if ch == q2 {
				q2 = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			q2 = ch
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx != len(expr)-1 {
		return "", nil, false
	}
	inner := expr[open+1 : closeIdx]
	var args []string
	for _, a := range SplitTopLevel(inner, ',') {
		a = strings.TrimSpace(a)
		if a != "" {
			args = append(args, a)
		}
	}
	return head, args, true
}

func (c *resolveCtx) resolveMappedExtends(file, name string, args []string, line int) *shared.SchemaNode {
	props := map[string]*shared.SchemaNode{}
	req := map[string]bool{}
	resolveObj := func(i int) (*shared.SchemaNode, bool) {
		if i < 0 || i >= len(args) {
			return nil, false
		}
		n := c.resolve(file, args[i], line)
		if n == nil || n.Type != shared.TypeObject {
			return nil, false
		}
		return n, true
	}
	switch name {
	case "PartialType":
		if n, ok := resolveObj(0); ok {
			for k, v := range n.Properties {
				props[k] = v
			}
		}
		req = map[string]bool{}
	case "PickType":
		if n, ok := resolveObj(0); ok {
			keys := []string{}
			if len(args) > 1 {
				if ks, ok := parseKeyList(args[1]); ok {
					keys = ks
				}
			}
			set := map[string]bool{}
			for _, k := range keys {
				set[k] = true
			}
			for k, v := range n.Properties {
				if set[k] {
					props[k] = v
				}
			}
			for _, r := range n.Required {
				if props[r] != nil {
					req[r] = true
				}
			}
		}
	case "OmitType":
		if n, ok := resolveObj(0); ok {
			keys := []string{}
			if len(args) > 1 {
				if ks, ok := parseKeyList(args[1]); ok {
					keys = ks
				}
			}
			set := map[string]bool{}
			for _, k := range keys {
				set[k] = true
			}
			for k, v := range n.Properties {
				if !set[k] {
					props[k] = v
				}
			}
			for _, r := range n.Required {
				if props[r] != nil {
					req[r] = true
				}
			}
		}
	case "IntersectionType":
		for i := range args {
			if n, ok := resolveObj(i); ok {
				mergeObjectInto(props, req, n)
			}
		}
	}
	return objectNode(props, req)
}

func parseKeyList(expr string) ([]string, bool) {
	s := strings.TrimSpace(expr)
	if s == "" {
		return nil, false
	}
	if strings.HasPrefix(s, "[") {
		return ParseStringArray(s)
	}
	parts := SplitTopLevel(s, '|')
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		v, ok := ParseStringLiteral(p)
		if !ok {
			return nil, false
		}
		out = append(out, v)
	}
	return out, len(out) > 0
}

func pickKeys(node *shared.SchemaNode, keys []string) {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	props := map[string]*shared.SchemaNode{}
	for k, v := range node.Properties {
		if set[k] {
			props[k] = v
		}
	}
	node.Properties = props
	var req []string
	for _, r := range node.Required {
		if props[r] != nil {
			req = append(req, r)
		}
	}
	sort.Strings(req)
	node.Required = req
}

func omitKeys(node *shared.SchemaNode, keys []string) {
	set := map[string]bool{}
	for _, k := range keys {
		set[k] = true
	}
	for k := range node.Properties {
		if set[k] {
			delete(node.Properties, k)
		}
	}
	var req []string
	for _, r := range node.Required {
		if node.Properties[r] != nil {
			req = append(req, r)
		}
	}
	sort.Strings(req)
	node.Required = req
}

func mergeObjectInto(props map[string]*shared.SchemaNode, req map[string]bool, src *shared.SchemaNode) {
	if src == nil || src.Type != shared.TypeObject {
		return
	}
	for k, v := range src.Properties {
		props[k] = v
	}
	for _, r := range src.Required {
		if props[r] != nil {
			req[r] = true
		}
	}
}

func objectNode(props map[string]*shared.SchemaNode, req map[string]bool) *shared.SchemaNode {
	if props == nil {
		props = map[string]*shared.SchemaNode{}
	}
	required := make([]string, 0, len(req))
	for k := range req {
		if _, ok := props[k]; ok {
			required = append(required, k)
		}
	}
	sort.Strings(required)
	return &shared.SchemaNode{Type: shared.TypeObject, Properties: props, Required: required}
}

func (c *resolveCtx) resolveInlineObject(file, body string, line int) *shared.SchemaNode {
	props := map[string]*shared.SchemaNode{}
	req := map[string]bool{}
	for _, member := range splitObjectMembers(body) {
		member = strings.TrimSpace(member)
		if member == "" {
			continue
		}
		for _, mod := range []string{"readonly ", "public ", "private ", "protected "} {
			if strings.HasPrefix(member, mod) {
				member = strings.TrimSpace(member[len(mod):])
			}
		}
		idx := findTopLevelColon(member)
		if idx < 0 {
			continue
		}
		namePart := strings.TrimSpace(member[:idx])
		typePart := strings.TrimSpace(member[idx+1:])
		optional := false
		if strings.HasSuffix(namePart, "?") {
			optional = true
			namePart = strings.TrimSpace(namePart[:len(namePart)-1])
		}
		if strings.HasPrefix(namePart, "[") || strings.Contains(namePart, "(") {
			continue
		}
		if v, ok := ParseStringLiteral(namePart); ok {
			namePart = v
		}
		if namePart == "" {
			continue
		}
		var node *shared.SchemaNode
		if typePart == "" {
			node = anyNode()
			optional = true
		} else {
			node = c.resolve(file, typePart, line)
			if node == nil {
				node = anyNode()
			}
			if typeExprHasUndefined(typePart) {
				optional = true
			}
		}
		props[namePart] = node
		if optional {
			delete(req, namePart)
		} else {
			req[namePart] = true
		}
	}
	return objectNode(props, req)
}

func splitObjectMembers(body string) []string {
	var out []string
	start := 0
	par, br, brace, angle := 0, 0, 0, 0
	var quote byte
	esc := false
	for i := 0; i < len(body); i++ {
		ch := body[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '(':
			par++
		case ')':
			par--
		case '[':
			br++
		case ']':
			br--
		case '{':
			brace++
		case '}':
			brace--
		case '<':
			angle++
		case '>':
			if i > 0 && body[i-1] == '=' {
			} else if angle > 0 {
				angle--
			}
		case ';', ',':
			if par == 0 && br == 0 && brace == 0 && angle == 0 {
				out = append(out, strings.TrimSpace(body[start:i]))
				start = i + 1
			}
		case '\n':
			if par == 0 && br == 0 && brace == 0 && angle == 0 {
				seg := strings.TrimSpace(body[start:i])
				if seg != "" && strings.Contains(seg, ":") && !strings.HasSuffix(seg, ":") && !strings.HasSuffix(seg, "|") && !strings.HasSuffix(seg, "&") {
					out = append(out, seg)
					start = i + 1
				}
			}
		}
	}
	if seg := strings.TrimSpace(body[start:]); seg != "" {
		out = append(out, seg)
	}
	return out
}

func findTopLevelColon(s string) int {
	par, br, brace, angle := 0, 0, 0, 0
	var quote byte
	esc := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"', '`':
			quote = ch
		case '(':
			par++
		case ')':
			par--
		case '[':
			br++
		case ']':
			br--
		case '{':
			brace++
		case '}':
			brace--
		case '<':
			angle++
		case '>':
			if i > 0 && s[i-1] == '=' {
			} else if angle > 0 {
				angle--
			}
		case ':':
			if par == 0 && br == 0 && brace == 0 && angle == 0 {
				return i
			}
		}
	}
	return -1
}

func (c *resolveCtx) resolveProperty(file string, p PropertyDecl) (*shared.SchemaNode, bool) {
	expr := strings.TrimSpace(p.TypeExpr)
	var node *shared.SchemaNode
	if expr == "" {
		node = anyNode()
	} else {
		node = c.resolve(file, expr, p.Line)
		if node == nil {
			node = anyNode()
		}
	}
	optional := p.Optional || typeExprHasUndefined(expr)
	for _, d := range p.Decorators {
		c.applyTypeDecorator(file, node, d, p.Line)
	}
	for _, d := range p.Decorators {
		if c.applyModifierDecorator(file, node, d, p.Line) {
			optional = true
		}
	}
	if node.Description == "" && strings.TrimSpace(p.JSDoc) != "" {
		node.Description = p.JSDoc
	}
	return sanitizeSchema(node), optional
}

func decoratorBase(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i+1:]
	}
	return name
}

func decoratorEach(d Decorator) bool {
	for _, a := range d.Args {
		trimmed := strings.TrimSpace(a)
		if !strings.HasPrefix(trimmed, "{") {
			continue
		}
		opts := ParseObjectLiteral(trimmed)
		if v, ok := opts["each"]; ok {
			trimmed = strings.TrimSpace(v)
			return trimmed == "true" || trimmed == "1"
		}
	}
	return false
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return strings.TrimSpace(args[0])
}

func argAt(args []string, i int) string {
	if i < 0 || i >= len(args) {
		return ""
	}
	return strings.TrimSpace(args[i])
}

func (c *resolveCtx) applyTypeDecorator(file string, node *shared.SchemaNode, d Decorator, line int) {
	base := decoratorBase(d.Name)
	applyTarget := func(fn func(*shared.SchemaNode)) {
		target := node
		if node.Type == shared.TypeArray {
			if node.Items == nil {
				node.Items = anyNode()
			}
			target = node.Items
		}
		fn(target)
	}
	switch base {
	case "IsString":
		applyTarget(func(t *shared.SchemaNode) { t.Type = shared.TypeString })
	case "IsNumber":
		applyTarget(func(t *shared.SchemaNode) { t.Type = shared.TypeNumber })
	case "IsInt":
		applyTarget(func(t *shared.SchemaNode) { t.Type = shared.TypeInteger })
	case "IsBoolean":
		applyTarget(func(t *shared.SchemaNode) { t.Type = shared.TypeBoolean })
	case "IsEmail":
		applyTarget(func(t *shared.SchemaNode) {
			t.Type = shared.TypeString
			t.Format = "email"
		})
	case "IsUUID":
		applyTarget(func(t *shared.SchemaNode) {
			t.Type = shared.TypeString
			t.Format = "uuid"
		})
	case "IsUrl":
		applyTarget(func(t *shared.SchemaNode) {
			t.Type = shared.TypeString
			t.Format = "uri"
		})
	case "IsArray":
		if node.Type != shared.TypeArray {
			node.Type = shared.TypeArray
			node.Items = anyNode()
		} else if node.Items == nil {
			node.Items = anyNode()
		}
	case "IsEnum":
		arg := firstArg(d.Args)
		if arg == "" {
			return
		}
		enumNode := c.resolve(file, arg, line)
		if enumNode == nil || (len(enumNode.Enum) == 0 && enumNode.Type == shared.TypeAny) {
			return
		}
		target := node
		if node.Type == shared.TypeArray {
			if node.Items == nil {
				node.Items = anyNode()
			}
			target = node.Items
		}
		if decoratorEach(d) || node.Type == shared.TypeArray {
			if node.Type == shared.TypeArray {
				if node.Items == nil {
					node.Items = anyNode()
				}
				target = node.Items
			}
		}
		target.Type = enumNode.Type
		target.Enum = append([]any(nil), enumNode.Enum...)
	}
}

func (c *resolveCtx) applyModifierDecorator(file string, node *shared.SchemaNode, d Decorator, line int) bool {
	base := decoratorBase(d.Name)
	optional := false
	switch base {
	case "IsOptional":
		optional = true
	case "ApiPropertyOptional":
		optional = true
		c.applyApiOptions(file, line, node, d)
	case "ApiProperty":
		if c.applyApiOptions(file, line, node, d) {
			optional = true
		}
	case "Min":
		if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
			if f, err := strconv.ParseFloat(firstArg(d.Args), 64); err == nil {
				node.Minimum = shared.Ptr(f)
			}
		}
	case "Max":
		if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
			if f, err := strconv.ParseFloat(firstArg(d.Args), 64); err == nil {
				node.Maximum = shared.Ptr(f)
			}
		}
	case "MinLength":
		if node.Type == shared.TypeString {
			if n, err := strconv.Atoi(firstArg(d.Args)); err == nil {
				node.MinLength = shared.Ptr(n)
			}
		}
	case "MaxLength":
		if node.Type == shared.TypeString {
			if n, err := strconv.Atoi(firstArg(d.Args)); err == nil {
				node.MaxLength = shared.Ptr(n)
			}
		}
	}
	return optional
}

func (c *resolveCtx) applyApiOptions(file string, line int, node *shared.SchemaNode, d Decorator) bool {
	opts := map[string]string{}
	if d.HasParens && len(d.Args) > 0 {
		arg := strings.TrimSpace(d.Args[0])
		if strings.HasPrefix(arg, "{") {
			opts = ParseObjectLiteral(arg)
		}
	}
	if opts == nil {
		return false
	}
	requiredFalse := false
	if v, ok := opts["description"]; ok {
		if s, ok := ParseStringLiteral(v); ok {
			node.Description = s
		}
	}
	if v, ok := opts["format"]; ok {
		if s, ok := ParseStringLiteral(v); ok {
			node.Format = s
		}
	}
	if v, ok := opts["nullable"]; ok {
		switch strings.TrimSpace(v) {
		case "true":
			node.Nullable = true
		case "false":
			node.Nullable = false
		}
	}
	if v, ok := opts["default"]; ok {
		if def, ok := parseLiteralValue(v); ok {
			node.Default = def
		}
	}
	if v, ok := opts["minimum"]; ok {
		if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				node.Minimum = shared.Ptr(f)
			}
		}
	}
	if v, ok := opts["maximum"]; ok {
		if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				node.Maximum = shared.Ptr(f)
			}
		}
	}
	if v, ok := opts["minLength"]; ok {
		if node.Type == shared.TypeString {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				node.MinLength = shared.Ptr(n)
			}
		}
	}
	if v, ok := opts["maxLength"]; ok {
		if node.Type == shared.TypeString {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				node.MaxLength = shared.Ptr(n)
			}
		}
	}
	if v, ok := opts["required"]; ok {
		if strings.TrimSpace(v) == "false" {
			requiredFalse = true
		}
	}
	if v, ok := opts["enum"]; ok {
		trimmed := strings.TrimSpace(v)
		if vals := parseEnumArray(trimmed); len(vals) > 0 {
			node.Enum = vals
		} else if isSimpleTypeHead(trimmed) {
			if enumNode := c.resolve(file, trimmed, line); enumNode != nil && len(enumNode.Enum) > 0 {
				if node.Type == shared.TypeAny || node.Type == enumNode.Type {
					node.Type = enumNode.Type
				}
				node.Enum = append([]any(nil), enumNode.Enum...)
			}
		}
	}
	return requiredFalse
}

func parseLiteralValue(raw string) (any, bool) {
	s := strings.TrimSpace(raw)
	if st, ok := ParseStringLiteral(s); ok {
		return st, true
	}
	switch s {
	case "true":
		return true, true
	case "false":
		return false, true
	case "null":
		return nil, false
	}
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return int(n), true
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	return nil, false
}

func parseEnumArray(raw string) []any {
	s := strings.TrimSpace(raw)
	if k := strings.Index(s, " as "); k >= 0 {
		s = strings.TrimSpace(s[:k])
	}
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil
	}
	body := strings.TrimSpace(s[1 : len(s)-1])
	if body == "" {
		return nil
	}
	var out []any
	for _, part := range SplitTopLevel(body, ',') {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if st, ok := ParseStringLiteral(p); ok {
			out = append(out, st)
			continue
		}
		switch p {
		case "true":
			out = append(out, true)
			continue
		case "false":
			out = append(out, false)
			continue
		}
		if n, err := strconv.ParseInt(p, 0, 64); err == nil {
			out = append(out, int(n))
			continue
		}
		if f, err := strconv.ParseFloat(p, 64); err == nil {
			out = append(out, f)
			continue
		}
		return nil
	}
	return out
}

func typeExprHasUndefined(expr string) bool {
	for _, p := range SplitTopLevel(strings.TrimSpace(expr), '|') {
		if strings.TrimSpace(p) == "undefined" {
			return true
		}
	}
	return false
}

func sanitizeSchema(n *shared.SchemaNode) *shared.SchemaNode {
	if n == nil {
		return anyNode()
	}
	if !n.Type.Valid() {
		n.Type = shared.TypeAny
	}
	isString := n.Type == shared.TypeString
	isNumeric := n.Type == shared.TypeNumber || n.Type == shared.TypeInteger
	if !isString {
		n.MinLength = nil
		n.MaxLength = nil
	} else {
		if n.MinLength != nil && *n.MinLength < 0 {
			n.MinLength = nil
		}
		if n.MaxLength != nil && *n.MaxLength < 0 {
			n.MaxLength = nil
		}
		if n.MinLength != nil && n.MaxLength != nil && *n.MinLength > *n.MaxLength {
			n.MaxLength = nil
		}
	}
	if !isNumeric {
		n.Minimum = nil
		n.Maximum = nil
	} else if n.Minimum != nil && n.Maximum != nil && *n.Minimum > *n.Maximum {
		n.Maximum = nil
	}
	if n.Type == shared.TypeArray {
		if n.Items == nil {
			n.Items = anyNode()
		} else {
			n.Items = sanitizeSchema(n.Items)
		}
	} else {
		n.Items = nil
	}
	if n.Type == shared.TypeAny && len(n.AnyOf) > 0 {
		for i, sub := range n.AnyOf {
			n.AnyOf[i] = sanitizeSchema(sub)
		}
	} else {
		n.AnyOf = nil
	}
	if n.Type != shared.TypeObject {
		n.Properties = nil
		n.Required = nil
		n.AdditionalProperties = nil
	} else {
		for k, v := range n.Properties {
			if v == nil {
				n.Properties[k] = anyNode()
			} else {
				n.Properties[k] = sanitizeSchema(v)
			}
		}
		if len(n.Required) > 0 {
			seen := map[string]bool{}
			var required []string
			for _, r := range n.Required {
				if seen[r] {
					continue
				}
				if _, ok := n.Properties[r]; !ok {
					continue
				}
				seen[r] = true
				required = append(required, r)
			}
			sort.Strings(required)
			if len(required) == 0 {
				n.Required = nil
			} else {
				n.Required = required
			}
		} else {
			n.Required = nil
		}
	}
	if len(n.Enum) > 0 {
		valid := true
		for _, v := range n.Enum {
			if !enumValueMatchesType(n.Type, v) {
				valid = false
				break
			}
		}
		if !valid {
			n.Enum = nil
		}
	}
	return n
}

func enumValueMatchesType(t shared.SchemaType, e any) bool {
	switch t {
	case shared.TypeString:
		_, ok := e.(string)
		return ok
	case shared.TypeBoolean:
		_, ok := e.(bool)
		return ok
	case shared.TypeInteger, shared.TypeNumber:
		var f float64
		switch n := e.(type) {
		case json.Number:
			v, err := n.Float64()
			if err != nil {
				return false
			}
			f = v
		case float64:
			f = n
		case float32:
			f = float64(n)
		case int:
			f = float64(n)
		case int32:
			f = float64(n)
		case int64:
			f = float64(n)
		default:
			return false
		}
		return t == shared.TypeNumber || f == float64(int64(f))
	case shared.TypeAny:
		return true
	}
	return false
}

func stripJSONC(src []byte) []byte {
	var out []byte
	inStr, escape, lineComment, blockComment := false, false, false, false
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if lineComment {
			if ch == '\n' {
				lineComment = false
				out = append(out, ch)
			}
			continue
		}
		if blockComment {
			if ch == '*' && i+1 < len(src) && src[i+1] == '/' {
				blockComment = false
				i++
			}
			continue
		}
		if inStr {
			out = append(out, ch)
			if escape {
				escape = false
			} else if ch == '\\' {
				escape = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			out = append(out, ch)
			continue
		}
		if ch == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				lineComment = true
				i++
				continue
			}
			if src[i+1] == '*' {
				blockComment = true
				i++
				continue
			}
		}
		out = append(out, ch)
	}
	return stripTrailingCommas(out)
}

func stripTrailingCommas(src []byte) []byte {
	var out []byte
	inStr, escape := false, false
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inStr {
			out = append(out, ch)
			if escape {
				escape = false
			} else if ch == '\\' {
				escape = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		if ch == '"' {
			inStr = true
			out = append(out, ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < len(src) && (src[j] == '}' || src[j] == ']') {
				continue
			}
		}
		out = append(out, ch)
	}
	return out
}
