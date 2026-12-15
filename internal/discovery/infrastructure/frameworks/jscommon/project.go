package jscommon

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// PackageJSON holds metadata and dependency maps parsed from package.json.
type PackageJSON struct {
	Name             string                     `json:"name"`
	Version          string                     `json:"version"`
	Description      string                     `json:"description"`
	Homepage         string                     `json:"homepage"`
	Main             string                     `json:"main"`
	Dependencies     map[string]json.RawMessage `json:"dependencies"`
	DevDependencies  map[string]json.RawMessage `json:"devDependencies"`
	PeerDependencies map[string]json.RawMessage `json:"peerDependencies"`
}

// HasDep reports whether pkg declares name in dependencies, devDependencies,
// or peerDependencies.
func (p *PackageJSON) HasDep(name string) bool {
	if p == nil {
		return false
	}
	if _, ok := p.Dependencies[name]; ok {
		return true
	}
	if _, ok := p.DevDependencies[name]; ok {
		return true
	}
	if _, ok := p.PeerDependencies[name]; ok {
		return true
	}
	return false
}

// HasAnyDep reports whether pkg declares any of the given package names.
func (p *PackageJSON) HasAnyDep(names ...string) bool {
	for _, n := range names {
		if p.HasDep(n) {
			return true
		}
	}
	return false
}

// ReadPackageJSON reads and decodes package.json from rootDir.
func ReadPackageJSON(rootDir string) (*PackageJSON, error) {
	b, err := os.ReadFile(filepath.Join(rootDir, "package.json"))
	if err != nil {
		return nil, err
	}
	var pkg PackageJSON
	if err := json.Unmarshal(b, &pkg); err != nil {
		return nil, err
	}
	return &pkg, nil
}

// DetectDependency checks that rootDir is a directory containing a valid
// package.json declaring at least one of depNames.
func DetectDependency(ctx context.Context, rootDir, op string, depNames ...string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	info, err := os.Stat(rootDir)
	if err != nil {
		return false, shared.WrapErr(shared.KindIO, op, err, "stat project root")
	}
	if !info.IsDir() {
		return false, shared.NewErr(shared.KindInvalidInput, op, "project root is not a directory: %s", rootDir)
	}
	pkg, err := ReadPackageJSON(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		if errors.As(err, &syn) || errors.As(err, &typ) {
			return false, nil
		}
		return false, shared.WrapErr(shared.KindIO, op, err, "read package.json")
	}
	return pkg.HasAnyDep(depNames...), nil
}

var skipJSDirs = map[string]bool{
	"node_modules": true,
	"dist":         true,
	"build":        true,
	".git":         true,
	".next":        true,
	"coverage":     true,
	".turbo":       true,
	".cache":       true,
	"vendor":       true,
}

// WalkSourceFiles returns all JS/TS source files under rootDir in deterministic
// lexicographical order, excluding tests, declaration files, and build outputs.
func WalkSourceFiles(ctx context.Context, rootDir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != rootDir && (skipJSDirs[name] || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isSourceFile(name) {
			return nil
		}
		files = append(files, filepath.Clean(path))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

func isSourceFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".d.ts") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") {
		return false
	}
	switch filepath.Ext(lower) {
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

// DetectPort scans JS/TS files (prioritizing conventional entrypoints) for
// server port declarations such as `.listen(3000)`, `{ port: 3000 }`, or
// `const PORT = process.env.PORT || 8080`. Returns defaultPort if none found.
func DetectPort(rootDir string, files []string, defaultPort int) int {
	if defaultPort <= 0 {
		defaultPort = 3000
	}
	// Prioritize entrypoints first.
	ordered := make([]string, 0, len(files))
	rest := make([]string, 0, len(files))
	for _, f := range files {
		base := strings.ToLower(filepath.Base(f))
		if base == "main.ts" || base == "index.ts" || base == "server.ts" || base == "app.ts" ||
			base == "main.js" || base == "index.js" || base == "server.js" || base == "app.js" ||
			base == "index.mjs" || base == "server.mjs" {
			ordered = append(ordered, f)
		} else {
			rest = append(rest, f)
		}
	}
	ordered = append(ordered, rest...)

	for _, f := range ordered {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if port, ok := detectPortInSource(f, src); ok {
			return port
		}
	}
	return defaultPort
}

func detectPortInSource(file string, src []byte) (int, bool) {
	tokens := Lex(file, src)
	constPorts := map[string]int{}

	for i := 0; i+3 < len(tokens); i++ {
		if (tokens[i].Text == "const" || tokens[i].Text == "let" || tokens[i].Text == "var") &&
			tokens[i+1].Kind == TokIdent && tokens[i+2].Kind == TokEquals {
			name := tokens[i+1].Text
			// Scan up to newline/semi for a fallback numeric literal
			endLine := tokens[i+1].Line
			var lastNum int
			hasNum := false
			for j := i + 3; j < len(tokens) && tokens[j].Kind != TokSemi && tokens[j].Line == endLine; j++ {
				if tokens[j].Kind == TokNumber {
					if n, err := strconv.Atoi(tokens[j].Text); err == nil && n > 0 && n <= 65535 {
						lastNum = n
						hasNum = true
					}
				}
			}
			if hasNum {
				constPorts[name] = lastNum
			}
		}
	}

	// Look for .listen(...) or serve({ port: ... })
	for i := 0; i+1 < len(tokens); i++ {
		if (tokens[i].Text == "listen" || tokens[i].Text == "serve") && tokens[i+1].Kind == TokLParen {
			closeIdx := MatchClose(tokens, i+1, TokLParen, TokRParen)
			if closeIdx < 0 {
				continue
			}
			// Check object literal `{ port: ... }`
			if lbrace := FindToken(tokens, i+2, closeIdx, TokLBrace); lbrace >= 0 {
				if rbrace := MatchClose(tokens, lbrace, TokLBrace, TokRBrace); rbrace > lbrace && rbrace < closeIdx {
					obj := ParseObjectLiteral(string(src[tokens[lbrace].Start:tokens[rbrace].End]))
					if p, ok := resolvePortExpr(obj["port"], constPorts); ok {
						return p, true
					}
				}
			}
			// Direct positional first argument
			args, _ := SplitCallArgs(src, tokens, i+1)
			if len(args) > 0 {
				if p, ok := resolvePortExpr(args[0].Raw, constPorts); ok {
					return p, true
				}
			}
		}
	}
	return 0, false
}

func resolvePortExpr(expr string, constPorts map[string]int) (int, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(expr); err == nil && n > 0 && n <= 65535 {
		return n, true
	}
	if n, ok := constPorts[expr]; ok && n > 0 && n <= 65535 {
		return n, true
	}
	toks := Lex("port", []byte(expr))
	fallback := -1
	for _, tk := range toks {
		if tk.Kind == TokIdent {
			if n, ok := constPorts[tk.Text]; ok && tk.Text != "process" && tk.Text != "env" && tk.Text != "Number" {
				return n, true
			}
		}
		if tk.Kind == TokNumber {
			if n, err := strconv.Atoi(tk.Text); err == nil && n > 0 && n <= 65535 {
				fallback = n
			}
		}
	}
	if fallback > 0 {
		return fallback, true
	}
	return 0, false
}

// ImportBinding represents a local identifier imported from another JS/TS module.
type ImportBinding struct {
	LocalName    string
	ImportedName string // "default", "*", or named export
	Module       string
}

// ParseImports extracts ESM `import ... from '...'` and CommonJS
// `const x = require('...')` / `const { a, b } = require('...')` bindings.
func ParseImports(file string, src []byte) []ImportBinding {
	tokens := Lex(file, src)
	var out []ImportBinding

	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind == TokIdent && tokens[i].Text == "import" {
			j := i + 1
			if j < len(tokens) && tokens[j].Text == "type" {
				j++
			}
			if j >= len(tokens) || tokens[j].Kind == TokString {
				continue
			}
			// Find `from` keyword
			fromIdx := -1
			for k := j; k < len(tokens) && tokens[k].Kind != TokSemi && tokens[k].Kind != TokEOF; k++ {
				if tokens[k].Kind == TokIdent && tokens[k].Text == "from" {
					fromIdx = k
					break
				}
			}
			if fromIdx < 0 || fromIdx+1 >= len(tokens) || tokens[fromIdx+1].Kind != TokString {
				continue
			}
			mod, ok := ParseStringLiteral(tokens[fromIdx+1].Text)
			if !ok {
				continue
			}
			// Parse clause between j and fromIdx
			k := j
			for k < fromIdx {
				switch {
				case tokens[k].Text == "*" && k+2 < fromIdx && tokens[k+1].Text == "as":
					out = append(out, ImportBinding{LocalName: tokens[k+2].Text, ImportedName: "*", Module: mod})
					k += 3
				case tokens[k].Kind == TokLBrace:
					rb := MatchClose(tokens, k, TokLBrace, TokRBrace)
					if rb < 0 || rb > fromIdx {
						k = fromIdx
						break
					}
					for m := k + 1; m < rb; m++ {
						if tokens[m].Text == "type" && m+1 < rb && tokens[m+1].Kind == TokIdent {
							m++
						}
						if tokens[m].Kind != TokIdent {
							continue
						}
						orig := tokens[m].Text
						local := orig
						if m+2 < rb && tokens[m+1].Text == "as" && tokens[m+2].Kind == TokIdent {
							local = tokens[m+2].Text
							m += 2
						}
						out = append(out, ImportBinding{LocalName: local, ImportedName: orig, Module: mod})
					}
					k = rb + 1
				case tokens[k].Kind == TokIdent:
					out = append(out, ImportBinding{LocalName: tokens[k].Text, ImportedName: "default", Module: mod})
					k++
				default:
					k++
				}
			}
			i = fromIdx + 1
			continue
		}

		// CommonJS: const x = require('./foo') or const { a, b: c } = require('./foo')
		if tokens[i].Kind == TokIdent && (tokens[i].Text == "const" || tokens[i].Text == "let" || tokens[i].Text == "var") {
			if i+5 < len(tokens) && tokens[i+1].Kind == TokIdent && tokens[i+2].Kind == TokEquals &&
				tokens[i+3].Text == "require" && tokens[i+4].Kind == TokLParen && tokens[i+5].Kind == TokString {
				if mod, ok := ParseStringLiteral(tokens[i+5].Text); ok {
					out = append(out, ImportBinding{LocalName: tokens[i+1].Text, ImportedName: "default", Module: mod})
				}
			} else if i+1 < len(tokens) && tokens[i+1].Kind == TokLBrace {
				rb := MatchClose(tokens, i+1, TokLBrace, TokRBrace)
				if rb > 0 && rb+4 < len(tokens) && tokens[rb+1].Kind == TokEquals &&
					tokens[rb+2].Text == "require" && tokens[rb+3].Kind == TokLParen && tokens[rb+4].Kind == TokString {
					if mod, ok := ParseStringLiteral(tokens[rb+4].Text); ok {
						for m := i + 2; m < rb; m++ {
							if tokens[m].Kind != TokIdent {
								continue
							}
							orig := tokens[m].Text
							local := orig
							if m+2 < rb && tokens[m+1].Kind == TokColon && tokens[m+2].Kind == TokIdent {
								local = tokens[m+2].Text
								m += 2
							}
							out = append(out, ImportBinding{LocalName: local, ImportedName: orig, Module: mod})
						}
					}
				}
			}
		}
	}
	return out
}

// ModuleResolver resolves JS/TS relative and tsconfig.json path-aliased imports.
type ModuleResolver struct {
	RootDir    string
	BaseURLDir string
	Paths      map[string][]string
}

// NewModuleResolver initializes a resolver rooted at rootDir, reading
// tsconfig.json compilerOptions.{baseUrl,paths} if present.
func NewModuleResolver(rootDir string) *ModuleResolver {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		absRoot = filepath.Clean(rootDir)
	}
	r := &ModuleResolver{
		RootDir:    filepath.Clean(absRoot),
		BaseURLDir: filepath.Clean(absRoot),
	}
	raw, err := os.ReadFile(filepath.Join(r.RootDir, "tsconfig.json"))
	if err != nil {
		return r
	}
	var cfg struct {
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(StripJSONC(raw), &cfg); err != nil {
		return r
	}
	base := strings.TrimSpace(cfg.CompilerOptions.BaseURL)
	if base != "" {
		if filepath.IsAbs(base) {
			r.BaseURLDir = filepath.Clean(base)
		} else {
			r.BaseURLDir = filepath.Clean(filepath.Join(r.RootDir, base))
		}
	}
	r.Paths = cfg.CompilerOptions.Paths
	return r
}

// Resolve resolves module specifier written in fromFile to an existing file path,
// or returns "" if unresolved (e.g. external npm package).
func (r *ModuleResolver) Resolve(fromFile, module string) string {
	module = strings.TrimSpace(module)
	if module == "" {
		return ""
	}
	fromAbs := fromFile
	if !filepath.IsAbs(fromAbs) {
		fromAbs = filepath.Join(r.RootDir, fromFile)
	}
	dir := filepath.Dir(fromAbs)

	// Strip ESM .js/.mjs extension when TypeScript source uses .ts
	stripJSExt := func(p string) []string {
		out := []string{p}
		for _, ext := range []string{".js", ".mjs", ".cjs"} {
			if strings.HasSuffix(p, ext) {
				out = append(out, strings.TrimSuffix(p, ext))
			}
		}
		return out
	}

	if strings.HasPrefix(module, ".") || filepath.IsAbs(module) {
		base := module
		if !filepath.IsAbs(base) {
			base = filepath.Join(dir, module)
		}
		for _, cand := range stripJSExt(base) {
			if hit := candidateJSFile(cand); hit != "" {
				return hit
			}
		}
		return ""
	}

	patterns := make([]string, 0, len(r.Paths))
	for p := range r.Paths {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)
	for _, pat := range patterns {
		targets := r.Paths[pat]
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
					cand = filepath.Join(r.BaseURLDir, cand)
				}
				if hit := candidateJSFile(cand); hit != "" {
					return hit
				}
			}
		} else if pat == module {
			for _, t := range targets {
				cand := t
				if !filepath.IsAbs(cand) {
					cand = filepath.Join(r.BaseURLDir, cand)
				}
				if hit := candidateJSFile(cand); hit != "" {
					return hit
				}
			}
		}
	}
	return ""
}

func candidateJSFile(base string) string {
	base = filepath.Clean(base)
	cands := []string{
		base,
		base + ".ts",
		base + ".tsx",
		base + ".mts",
		base + ".js",
		base + ".mjs",
		base + ".cjs",
		filepath.Join(base, "index.ts"),
		filepath.Join(base, "index.tsx"),
		filepath.Join(base, "index.js"),
		filepath.Join(base, "index.mjs"),
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return filepath.Clean(c)
		}
	}
	return ""
}
