package jscommon

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// SchemaResolver resolves Zod expressions, JSON Schema object literals, and
// TypeScript type/interface/enum declarations into validated SchemaNodes.
type SchemaResolver struct {
	rootDir string
	modules *ModuleResolver
	cache   map[string]*fileIndex
}

type fileIndex struct {
	file    string
	src     []byte
	tokens  []Token
	imports []ImportBinding
	consts  map[string]string // const/let/var name -> raw initializer expr
	ifaces  map[string]string // interface/class name -> raw `{ ... }` body
	aliases map[string]string // type Name = rhs
	enums   map[string][]any  // enum Name { ... } -> values
}

// NewSchemaResolver creates a SchemaResolver rooted at rootDir.
func NewSchemaResolver(rootDir string) *SchemaResolver {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		absRoot = filepath.Clean(rootDir)
	}
	return &SchemaResolver{
		rootDir: filepath.Clean(absRoot),
		modules: NewModuleResolver(absRoot),
		cache:   map[string]*fileIndex{},
	}
}

func (r *SchemaResolver) loadFile(file string) *fileIndex {
	abs := file
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(r.rootDir, file)
	}
	abs = filepath.Clean(abs)
	if idx, ok := r.cache[abs]; ok {
		return idx
	}
	src, err := os.ReadFile(abs)
	if err != nil {
		r.cache[abs] = nil
		return nil
	}
	idx := indexFile(abs, src)
	r.cache[abs] = idx
	return idx
}

func indexFile(file string, src []byte) *fileIndex {
	tokens := Lex(file, src)
	idx := &fileIndex{
		file:    file,
		src:     src,
		tokens:  tokens,
		imports: ParseImports(file, src),
		consts:  map[string]string{},
		ifaces:  map[string]string{},
		aliases: map[string]string{},
		enums:   map[string][]any{},
	}

	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.Kind != TokIdent {
			continue
		}
		switch t.Text {
		case "const", "let", "var":
			// Only index top-level-like `const Name = <expr>`
			if i+2 >= len(tokens) || tokens[i+1].Kind != TokIdent {
				continue
			}
			name := tokens[i+1].Text
			eq := i + 2
			if tokens[eq].Kind == TokColon {
				// Skip type annotation until '='
				for eq < len(tokens) && tokens[eq].Kind != TokEquals && tokens[eq].Kind != TokSemi && tokens[eq].Kind != TokEOF {
					eq++
				}
			}
			if eq >= len(tokens) || tokens[eq].Kind != TokEquals {
				continue
			}
			valStart := eq + 1
			valEnd := scanExprEnd(tokens, valStart)
			if valEnd > valStart {
				raw := strings.TrimSpace(string(src[tokens[valStart].Start:tokens[valEnd-1].End]))
				if raw != "" {
					if _, exists := idx.consts[name]; !exists {
						idx.consts[name] = raw
					}
				}
			}

		case "interface", "class":
			if i+1 >= len(tokens) || tokens[i+1].Kind != TokIdent {
				continue
			}
			name := tokens[i+1].Text
			// Find opening '{'
			j := i + 2
			for j < len(tokens) && tokens[j].Kind != TokLBrace && tokens[j].Kind != TokSemi && tokens[j].Kind != TokEOF {
				j++
			}
			if j < len(tokens) && tokens[j].Kind == TokLBrace {
				rb := MatchClose(tokens, j, TokLBrace, TokRBrace)
				if rb > j {
					idx.ifaces[name] = string(src[tokens[j].Start:tokens[rb].End])
					i = rb
				}
			}

		case "type":
			if i+2 >= len(tokens) || tokens[i+1].Kind != TokIdent {
				continue
			}
			name := tokens[i+1].Text
			j := i + 2
			if tokens[j].Kind == TokLAngle {
				if closeA := MatchClose(tokens, j, TokLAngle, TokRAngle); closeA > j {
					j = closeA + 1
				}
			}
			if j >= len(tokens) || tokens[j].Kind != TokEquals {
				continue
			}
			valStart := j + 1
			valEnd := scanExprEnd(tokens, valStart)
			if valEnd > valStart {
				idx.aliases[name] = strings.TrimSpace(string(src[tokens[valStart].Start:tokens[valEnd-1].End]))
				i = valEnd - 1
			}

		case "enum":
			if i+2 >= len(tokens) || tokens[i+1].Kind != TokIdent {
				continue
			}
			name := tokens[i+1].Text
			j := i + 2
			if j < len(tokens) && tokens[j].Kind == TokLBrace {
				rb := MatchClose(tokens, j, TokLBrace, TokRBrace)
				if rb > j {
					idx.enums[name] = parseEnumBody(string(src[tokens[j+1].Start:tokens[rb].Start]))
					i = rb
				}
			}
		}
	}
	return idx
}

func scanExprEnd(tokens []Token, start int) int {
	par, brace, brk := 0, 0, 0
	for i := start; i < len(tokens); i++ {
		k := tokens[i].Kind
		if k == TokEOF {
			return i
		}
		switch k {
		case TokLParen:
			par++
		case TokRParen:
			if par == 0 {
				return i
			}
			par--
		case TokLBrace:
			brace++
		case TokRBrace:
			if brace == 0 {
				return i
			}
			brace--
		case TokLBracket:
			brk++
		case TokRBracket:
			if brk == 0 {
				return i
			}
			brk--
		case TokSemi:
			if par == 0 && brace == 0 && brk == 0 {
				return i
			}
		}
		// Detect statement boundary on newline when balanced
		if i > start && par == 0 && brace == 0 && brk == 0 && tokens[i].Line > tokens[i-1].Line {
			prev := tokens[i-1].Kind
			cur := tokens[i]
			if cur.Kind == TokIdent && (cur.Text == "export" || cur.Text == "const" || cur.Text == "let" || cur.Text == "var" ||
				cur.Text == "function" || cur.Text == "interface" || cur.Text == "type" || cur.Text == "class" || cur.Text == "enum" || cur.Text == "import") {
				return i
			}
			if (prev == TokRBrace || prev == TokRParen || prev == TokRBracket || prev == TokString || prev == TokNumber || prev == TokIdent) &&
				cur.Kind == TokIdent && cur.Text != "as" && cur.Text != "satisfies" {
				// Continue if next token starts a dot chain or binary op
				if cur.Kind != TokDot && cur.Kind != TokPipe && cur.Kind != TokAmp {
					// Check if next is a chain continuation on same line (not starting with dot)
					if i+1 < len(tokens) && tokens[i+1].Kind == TokDot && tokens[i].Line == tokens[i+1].Line {
						// Likely a new statement like `app.get(...)`
						return i
					}
				}
			}
		}
	}
	return len(tokens)
}

func parseEnumBody(body string) []any {
	var vals []any
	for _, entry := range SplitTopLevel(StripJSComments(body), ',') {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if eq := strings.IndexByte(entry, '='); eq >= 0 {
			rhs := strings.TrimSpace(entry[eq+1:])
			if s, ok := ParseStringLiteral(rhs); ok {
				vals = append(vals, s)
			} else if n, ok := ParseNumberLiteral(rhs); ok {
				vals = append(vals, n)
			}
		} else if isSimpleIdent(entry) {
			vals = append(vals, entry)
		}
	}
	return vals
}

func (r *SchemaResolver) lookupConst(fromFile, name string, visited map[string]bool) (string, string, bool) {
	idx := r.loadFile(fromFile)
	if idx == nil {
		return "", "", false
	}
	key := idx.file + "#const:" + name
	if visited[key] {
		return "", "", false
	}
	visited[key] = true
	if raw, ok := idx.consts[name]; ok {
		return raw, idx.file, true
	}
	for _, imp := range idx.imports {
		if imp.LocalName == name {
			target := r.modules.Resolve(idx.file, imp.Module)
			if target == "" {
				continue
			}
			lookupName := imp.ImportedName
			if lookupName == "default" {
				lookupName = name
			}
			if raw, f, ok := r.lookupConst(target, lookupName, visited); ok {
				return raw, f, true
			}
		}
	}
	return "", "", false
}

// ResolveZodExpr parses a Zod schema expression (or identifier referencing a
// const Zod schema) into a validated *shared.SchemaNode.
func (r *SchemaResolver) ResolveZodExpr(fromFile, expr string, line int) (*shared.SchemaNode, shared.Diagnostics) {
	node, _, diags := r.resolveZod(fromFile, strings.TrimSpace(expr), line, map[string]bool{})
	if node == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}, diags
	}
	return SanitizeSchema(node), diags
}

// resolveZod returns (schema, isOptional, diags).
func (r *SchemaResolver) resolveZod(fromFile, expr string, line int, visited map[string]bool) (*shared.SchemaNode, bool, shared.Diagnostics) {
	expr = strings.TrimSpace(StripJSComments(expr))
	if expr == "" {
		return &shared.SchemaNode{Type: shared.TypeAny}, false, nil
	}
	// Strip outer parentheses
	for len(expr) >= 2 && expr[0] == '(' && expr[len(expr)-1] == ')' && matchesOuterParen(expr) {
		expr = strings.TrimSpace(expr[1 : len(expr)-1])
	}

	// Split chained calls at top level: e.g. `z.string().min(3).email().optional().describe("...")`
	chain := splitDotChain(expr)
	if len(chain) == 0 {
		return &shared.SchemaNode{Type: shared.TypeAny}, false, nil
	}

	var diags shared.Diagnostics
	var node *shared.SchemaNode
	optional := false

	startIdx := 0
	// Handle `z.<base>` or `z.coerce.<base>`
	if chain[0] == "z" || chain[0] == "zod" {
		if len(chain) >= 3 && chain[1] == "coerce" {
			baseNode, d := r.parseZodBase(fromFile, chain[2], line, visited)
			node = baseNode
			diags = append(diags, d...)
			startIdx = 3
		} else if len(chain) >= 2 {
			baseNode, d := r.parseZodBase(fromFile, chain[1], line, visited)
			node = baseNode
			diags = append(diags, d...)
			startIdx = 2
		}
	} else {
		// Identifier reference like `CreateUserSchema` or `CreateUserSchema.partial()`
		baseIdent := chain[0]
		if isSimpleIdent(baseIdent) {
			if raw, targetFile, ok := r.lookupConst(fromFile, baseIdent, visited); ok {
				n, opt, d := r.resolveZod(targetFile, raw, line, visited)
				node = n
				optional = opt
				diags = append(diags, d...)
				startIdx = 1
			}
		}
	}

	if node == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}, false, diags
	}

	// Apply chained Zod modifiers
	for _, seg := range chain[startIdx:] {
		mName, mArgs := parseCallSegment(seg)
		switch mName {
		case "optional", "nullish":
			optional = true
			if mName == "nullish" {
				node.Nullable = true
			}
		case "nullable":
			node.Nullable = true
		case "describe":
			if len(mArgs) > 0 {
				if s, ok := ParseStringLiteral(mArgs[0]); ok {
					node.Description = s
				}
			}
		case "email":
			node.Format = "email"
		case "uuid", "cuid", "cuid2", "ulid":
			node.Format = "uuid"
		case "url":
			node.Format = "uri"
		case "datetime":
			node.Format = "date-time"
		case "int":
			if node.Type == shared.TypeNumber {
				node.Type = shared.TypeInteger
			}
		case "min", "gte", "positive", "nonnegative":
			if mName == "positive" {
				if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
					node.Minimum = shared.Ptr(1.0)
				}
			} else if mName == "nonnegative" {
				if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
					node.Minimum = shared.Ptr(0.0)
				}
			} else if len(mArgs) > 0 {
				if v, ok := ParseNumberLiteral(mArgs[0]); ok {
					if node.Type == shared.TypeString {
						iv := int(math.Round(v))
						if iv >= 0 {
							node.MinLength = shared.Ptr(iv)
						}
					} else if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
						node.Minimum = shared.Ptr(v)
					}
				}
			}
		case "max", "lte":
			if len(mArgs) > 0 {
				if v, ok := ParseNumberLiteral(mArgs[0]); ok {
					if node.Type == shared.TypeString {
						iv := int(math.Round(v))
						if iv >= 0 {
							node.MaxLength = shared.Ptr(iv)
						}
					} else if node.Type == shared.TypeNumber || node.Type == shared.TypeInteger {
						node.Maximum = shared.Ptr(v)
					}
				}
			}
		case "default":
			optional = true
			if len(mArgs) > 0 {
				if s, ok := ParseStringLiteral(mArgs[0]); ok {
					node.Default = s
				} else if b, ok := ParseBoolLiteral(mArgs[0]); ok {
					node.Default = b
				} else if n, ok := ParseNumberLiteral(mArgs[0]); ok {
					node.Default = n
				}
			}
		case "partial":
			if node.Type == shared.TypeObject {
				node.Required = nil
			}
		case "pick":
			if node.Type == shared.TypeObject && len(mArgs) > 0 {
				obj := ParseObjectLiteral(mArgs[0])
				keep := map[string]bool{}
				for k, v := range obj {
					if strings.TrimSpace(v) == "true" {
						keep[k] = true
					}
				}
				newProps := map[string]*shared.SchemaNode{}
				for k, v := range node.Properties {
					if keep[k] {
						newProps[k] = v
					}
				}
				node.Properties = newProps
				var newReq []string
				for _, rk := range node.Required {
					if keep[rk] {
						newReq = append(newReq, rk)
					}
				}
				node.Required = newReq
			}
		case "omit":
			if node.Type == shared.TypeObject && len(mArgs) > 0 {
				obj := ParseObjectLiteral(mArgs[0])
				drop := map[string]bool{}
				for k, v := range obj {
					if strings.TrimSpace(v) == "true" {
						drop[k] = true
					}
				}
				for k := range drop {
					delete(node.Properties, k)
				}
				var newReq []string
				for _, rk := range node.Required {
					if !drop[rk] {
						newReq = append(newReq, rk)
					}
				}
				node.Required = newReq
			}
		case "extend":
			if node.Type == shared.TypeObject && len(mArgs) > 0 {
				extNode, d := r.parseZodObjectLiteral(fromFile, mArgs[0], line, visited)
				diags = append(diags, d...)
				if node.Properties == nil {
					node.Properties = map[string]*shared.SchemaNode{}
				}
				reqSet := map[string]bool{}
				for _, rk := range node.Required {
					reqSet[rk] = true
				}
				for k, v := range extNode.Properties {
					node.Properties[k] = v
				}
				for _, rk := range extNode.Required {
					reqSet[rk] = true
				}
				node.Required = sortedKeys(reqSet)
			}
		case "merge":
			if node.Type == shared.TypeObject && len(mArgs) > 0 {
				other, _, d := r.resolveZod(fromFile, mArgs[0], line, visited)
				diags = append(diags, d...)
				if other != nil && other.Type == shared.TypeObject {
					if node.Properties == nil {
						node.Properties = map[string]*shared.SchemaNode{}
					}
					reqSet := map[string]bool{}
					for _, rk := range node.Required {
						reqSet[rk] = true
					}
					for k, v := range other.Properties {
						node.Properties[k] = v
					}
					for _, rk := range other.Required {
						reqSet[rk] = true
					}
					node.Required = sortedKeys(reqSet)
				}
			}
		}
	}
	return node, optional, diags
}

func (r *SchemaResolver) parseZodBase(fromFile, seg string, line int, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	name, args := parseCallSegment(seg)
	switch name {
	case "string":
		return &shared.SchemaNode{Type: shared.TypeString}, nil
	case "number":
		return &shared.SchemaNode{Type: shared.TypeNumber}, nil
	case "bigint":
		return &shared.SchemaNode{Type: shared.TypeInteger}, nil
	case "boolean":
		return &shared.SchemaNode{Type: shared.TypeBoolean}, nil
	case "date":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}, nil
	case "any", "unknown":
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	case "literal":
		if len(args) > 0 {
			if s, ok := ParseStringLiteral(args[0]); ok {
				return &shared.SchemaNode{Type: shared.TypeString, Enum: []any{s}}, nil
			}
			if b, ok := ParseBoolLiteral(args[0]); ok {
				return &shared.SchemaNode{Type: shared.TypeBoolean, Enum: []any{b}}, nil
			}
			if n, ok := ParseNumberLiteral(args[0]); ok {
				return &shared.SchemaNode{Type: shared.TypeNumber, Enum: []any{n}}, nil
			}
		}
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	case "enum":
		if len(args) > 0 {
			if vals, ok := ParseStringArray(args[0]); ok && len(vals) > 0 {
				enums := make([]any, len(vals))
				for i, v := range vals {
					enums[i] = v
				}
				return &shared.SchemaNode{Type: shared.TypeString, Enum: enums}, nil
			}
		}
		return &shared.SchemaNode{Type: shared.TypeString}, nil
	case "nativeEnum":
		if len(args) > 0 && isSimpleIdent(strings.TrimSpace(args[0])) {
			n, d := r.ResolveTSType(fromFile, strings.TrimSpace(args[0]), line)
			return n, d
		}
		return &shared.SchemaNode{Type: shared.TypeString}, nil
	case "array":
		if len(args) > 0 {
			item, _, d := r.resolveZod(fromFile, args[0], line, visited)
			if item == nil {
				item = &shared.SchemaNode{Type: shared.TypeAny}
			}
			return &shared.SchemaNode{Type: shared.TypeArray, Items: item}, d
		}
		return &shared.SchemaNode{Type: shared.TypeArray, Items: &shared.SchemaNode{Type: shared.TypeAny}}, nil
	case "record":
		return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: shared.Ptr(true)}, nil
	case "object":
		if len(args) > 0 {
			return r.parseZodObjectLiteral(fromFile, args[0], line, visited)
		}
		return &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}, nil
	case "union":
		if len(args) > 0 {
			s := strings.TrimSpace(args[0])
			if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
				parts := SplitTopLevel(s[1:len(s)-1], ',')
				var enumVals []any
				allStrLit := len(parts) > 0
				for _, p := range parts {
					n, _, _ := r.resolveZod(fromFile, p, line, visited)
					if n != nil && n.Type == shared.TypeString && len(n.Enum) == 1 {
						enumVals = append(enumVals, n.Enum[0])
					} else {
						allStrLit = false
					}
				}
				if allStrLit && len(enumVals) > 0 {
					return &shared.SchemaNode{Type: shared.TypeString, Enum: enumVals}, nil
				}
			}
		}
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	default:
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}
}

func (r *SchemaResolver) parseZodObjectLiteral(fromFile, rawObj string, line int, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	rawObj = strings.TrimSpace(rawObj)
	// Support referencing a variable holding the shape object
	if isSimpleIdent(rawObj) {
		if val, tf, ok := r.lookupConst(fromFile, rawObj, visited); ok {
			rawObj = val
			fromFile = tf
		}
	}
	fields := ParseObjectLiteral(rawObj)
	node := &shared.SchemaNode{
		Type:       shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{},
	}
	var diags shared.Diagnostics
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		child, isOpt, d := r.resolveZod(fromFile, fields[k], line, visited)
		diags = append(diags, d...)
		if child == nil {
			child = &shared.SchemaNode{Type: shared.TypeAny}
		}
		node.Properties[k] = child
		if !isOpt {
			node.Required = append(node.Required, k)
		}
	}
	return node, diags
}

// ParseJSONSchemaObject parses a JS/TS object literal representing a JSON
// Schema (commonly used in Fastify route `schema: { body, querystring, params, headers }`).
func (r *SchemaResolver) ParseJSONSchemaObject(fromFile, raw string) (*shared.SchemaNode, shared.Diagnostics) {
	node, diags := r.parseJSONSchema(fromFile, raw, map[string]bool{})
	if node == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}, diags
	}
	return SanitizeSchema(node), diags
}

func (r *SchemaResolver) parseJSONSchema(fromFile, raw string, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	raw = strings.TrimSpace(StripJSComments(raw))
	if k := strings.LastIndex(raw, " as const"); k > 0 {
		raw = strings.TrimSpace(raw[:k])
	}
	if isSimpleIdent(raw) && r != nil && fromFile != "" {
		if val, tf, ok := r.lookupConst(fromFile, raw, visited); ok {
			return r.parseJSONSchema(tf, val, visited)
		}
	}
	obj := ParseObjectLiteral(raw)
	if len(obj) == 0 {
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}
	var diags shared.Diagnostics
	node := &shared.SchemaNode{Type: shared.TypeAny}

	if tRaw, ok := obj["type"]; ok {
		if ts, ok := ParseStringLiteral(tRaw); ok {
			node.Type = mapJSONSchemaType(ts)
		} else if arr, ok := ParseStringArray(tRaw); ok {
			for _, item := range arr {
				if item == "null" {
					node.Nullable = true
				} else if node.Type == shared.TypeAny {
					node.Type = mapJSONSchemaType(item)
				}
			}
		}
	}
	if _, hasProps := obj["properties"]; hasProps && node.Type == shared.TypeAny {
		node.Type = shared.TypeObject
	}
	if _, hasItems := obj["items"]; hasItems && node.Type == shared.TypeAny {
		node.Type = shared.TypeArray
	}
	if dRaw, ok := obj["description"]; ok {
		if ds, ok := ParseStringLiteral(dRaw); ok {
			node.Description = ds
		}
	}
	if fRaw, ok := obj["format"]; ok {
		if fs, ok := ParseStringLiteral(fRaw); ok {
			node.Format = fs
		}
	}
	if nRaw, ok := obj["nullable"]; ok {
		if nb, ok := ParseBoolLiteral(nRaw); ok {
			node.Nullable = nb
		}
	}
	if mlRaw, ok := obj["minLength"]; ok {
		if v, ok := ParseNumberLiteral(mlRaw); ok {
			node.MinLength = shared.Ptr(int(math.Round(v)))
		}
	}
	if mlRaw, ok := obj["maxLength"]; ok {
		if v, ok := ParseNumberLiteral(mlRaw); ok {
			node.MaxLength = shared.Ptr(int(math.Round(v)))
		}
	}
	if minRaw, ok := obj["minimum"]; ok {
		if v, ok := ParseNumberLiteral(minRaw); ok {
			node.Minimum = shared.Ptr(v)
		}
	}
	if maxRaw, ok := obj["maximum"]; ok {
		if v, ok := ParseNumberLiteral(maxRaw); ok {
			node.Maximum = shared.Ptr(v)
		}
	}
	if defRaw, ok := obj["default"]; ok {
		if s, ok := ParseStringLiteral(defRaw); ok {
			node.Default = s
		} else if b, ok := ParseBoolLiteral(defRaw); ok {
			node.Default = b
		} else if n, ok := ParseNumberLiteral(defRaw); ok {
			node.Default = n
		}
	}
	if enumRaw, ok := obj["enum"]; ok {
		if arr, ok := ParseStringArray(enumRaw); ok && len(arr) > 0 {
			if node.Type == shared.TypeAny {
				node.Type = shared.TypeString
			}
			for _, v := range arr {
				node.Enum = append(node.Enum, v)
			}
		} else if len(enumRaw) >= 2 && enumRaw[0] == '[' && enumRaw[len(enumRaw)-1] == ']' {
			parts := SplitTopLevel(enumRaw[1:len(enumRaw)-1], ',')
			for _, p := range parts {
				if s, ok := ParseStringLiteral(p); ok {
					node.Enum = append(node.Enum, s)
				} else if n, ok := ParseNumberLiteral(p); ok {
					node.Enum = append(node.Enum, n)
				}
			}
		}
	}
	if apRaw, ok := obj["additionalProperties"]; ok {
		if b, ok := ParseBoolLiteral(apRaw); ok {
			node.AdditionalProperties = shared.Ptr(b)
		}
	}
	if itemsRaw, ok := obj["items"]; ok && node.Type == shared.TypeArray {
		item, d := r.parseJSONSchema(fromFile, itemsRaw, visited)
		diags = append(diags, d...)
		node.Items = item
	}
	if propsRaw, ok := obj["properties"]; ok {
		node.Type = shared.TypeObject
		node.Properties = map[string]*shared.SchemaNode{}
		propMap := ParseObjectLiteral(propsRaw)
		keys := make([]string, 0, len(propMap))
		for k := range propMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child, d := r.parseJSONSchema(fromFile, propMap[k], visited)
			diags = append(diags, d...)
			node.Properties[k] = child
		}
	}
	if reqRaw, ok := obj["required"]; ok {
		if reqs, ok := ParseStringArray(reqRaw); ok {
			node.Required = reqs
		}
	}
	return node, diags
}

func mapJSONSchemaType(t string) shared.SchemaType {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "string":
		return shared.TypeString
	case "integer":
		return shared.TypeInteger
	case "number":
		return shared.TypeNumber
	case "boolean":
		return shared.TypeBoolean
	case "array":
		return shared.TypeArray
	case "object":
		return shared.TypeObject
	default:
		return shared.TypeAny
	}
}

// ResolveTSType resolves a TypeScript type expression (primitives, arrays,
// inline object types, literal unions, Partial/Pick/Omit/Record, and local or
// imported interface/type/enum/class declarations) into a validated SchemaNode.
func (r *SchemaResolver) ResolveTSType(fromFile, typeExpr string, line int) (*shared.SchemaNode, shared.Diagnostics) {
	node, diags := r.resolveTS(fromFile, strings.TrimSpace(typeExpr), line, map[string]bool{})
	if node == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}, diags
	}
	return SanitizeSchema(node), diags
}

func (r *SchemaResolver) resolveTS(fromFile, expr string, line int, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	expr = strings.TrimSpace(StripJSComments(expr))
	if expr == "" {
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}
	for len(expr) >= 2 && expr[0] == '(' && expr[len(expr)-1] == ')' && matchesOuterParen(expr) {
		expr = strings.TrimSpace(expr[1 : len(expr)-1])
	}

	// Union types: `string | null`, `'a' | 'b' | 'c'`
	if parts := SplitTopLevel(expr, '|'); len(parts) > 1 {
		var nonNull []string
		nullable := false
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "null" || p == "undefined" {
				nullable = true
				continue
			}
			nonNull = append(nonNull, p)
		}
		if len(nonNull) == 1 {
			n, d := r.resolveTS(fromFile, nonNull[0], line, visited)
			if n != nil {
				n.Nullable = n.Nullable || nullable
			}
			return n, d
		}
		// Check string literal union
		var enumVals []any
		allStr := len(nonNull) > 0
		for _, p := range nonNull {
			if s, ok := ParseStringLiteral(p); ok {
				enumVals = append(enumVals, s)
			} else {
				allStr = false
				break
			}
		}
		if allStr {
			return &shared.SchemaNode{Type: shared.TypeString, Enum: enumVals, Nullable: nullable}, nil
		}
		return &shared.SchemaNode{Type: shared.TypeAny, Nullable: nullable}, nil
	}

	// Array suffix `T[]`
	if strings.HasSuffix(expr, "[]") {
		inner := strings.TrimSpace(strings.TrimSuffix(expr, "[]"))
		item, d := r.resolveTS(fromFile, inner, line, visited)
		return &shared.SchemaNode{Type: shared.TypeArray, Items: item}, d
	}

	// Generic types: Array<T>, ReadonlyArray<T>, Record<K,V>, Partial<T>, Pick<T,K>, Omit<T,K>, Promise<T>
	if lt := strings.IndexByte(expr, '<'); lt > 0 && strings.HasSuffix(expr, ">") {
		base := strings.TrimSpace(expr[:lt])
		inner := strings.TrimSpace(expr[lt+1 : len(expr)-1])
		args := SplitTopLevel(inner, ',')
		switch base {
		case "Array", "ReadonlyArray":
			if len(args) > 0 {
				item, d := r.resolveTS(fromFile, args[0], line, visited)
				return &shared.SchemaNode{Type: shared.TypeArray, Items: item}, d
			}
		case "Record":
			return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: shared.Ptr(true)}, nil
		case "Promise", "Readonly":
			if len(args) > 0 {
				return r.resolveTS(fromFile, args[0], line, visited)
			}
		case "Partial":
			if len(args) > 0 {
				n, d := r.resolveTS(fromFile, args[0], line, visited)
				if n != nil && n.Type == shared.TypeObject {
					n.Required = nil
				}
				return n, d
			}
		case "Pick", "Omit":
			if len(args) >= 2 {
				n, d := r.resolveTS(fromFile, args[0], line, visited)
				if n != nil && n.Type == shared.TypeObject {
					keySet := map[string]bool{}
					for _, k := range SplitTopLevel(args[1], '|') {
						if s, ok := ParseStringLiteral(k); ok {
							keySet[s] = true
						}
					}
					newProps := map[string]*shared.SchemaNode{}
					for k, v := range n.Properties {
						if (base == "Pick" && keySet[k]) || (base == "Omit" && !keySet[k]) {
							newProps[k] = v
						}
					}
					n.Properties = newProps
					var newReq []string
					for _, rk := range n.Required {
						if _, ok := newProps[rk]; ok {
							newReq = append(newReq, rk)
						}
					}
					n.Required = newReq
				}
				return n, d
			}
		}
	}

	// Inline object type `{ a: string; b?: number }`
	if strings.HasPrefix(expr, "{") && strings.HasSuffix(expr, "}") {
		return r.parseTSObjectBody(fromFile, expr, line, visited)
	}

	// Primitives
	switch expr {
	case "string":
		return &shared.SchemaNode{Type: shared.TypeString}, nil
	case "number":
		return &shared.SchemaNode{Type: shared.TypeNumber}, nil
	case "boolean":
		return &shared.SchemaNode{Type: shared.TypeBoolean}, nil
	case "Date":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}, nil
	case "any", "unknown", "object", "Record":
		if expr == "object" {
			return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: shared.Ptr(true)}, nil
		}
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}

	// Named interface/type/enum/class lookup
	if isSimpleIdent(expr) && r != nil && fromFile != "" {
		return r.lookupTSType(fromFile, expr, line, visited)
	}
	return &shared.SchemaNode{Type: shared.TypeAny}, nil
}

func (r *SchemaResolver) lookupTSType(fromFile, name string, line int, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	idx := r.loadFile(fromFile)
	if idx == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}
	key := idx.file + "#ts:" + name
	if visited[key] {
		return &shared.SchemaNode{Type: shared.TypeAny}, nil
	}
	visited[key] = true

	if body, ok := idx.ifaces[name]; ok {
		return r.parseTSObjectBody(idx.file, body, line, visited)
	}
	if rhs, ok := idx.aliases[name]; ok {
		return r.resolveTS(idx.file, rhs, line, visited)
	}
	if vals, ok := idx.enums[name]; ok && len(vals) > 0 {
		t := shared.TypeString
		if _, isNum := vals[0].(float64); isNum {
			t = shared.TypeNumber
		}
		return &shared.SchemaNode{Type: t, Enum: vals}, nil
	}
	for _, imp := range idx.imports {
		if imp.LocalName == name {
			target := r.modules.Resolve(idx.file, imp.Module)
			if target == "" {
				continue
			}
			lookupName := imp.ImportedName
			if lookupName == "default" {
				lookupName = name
			}
			return r.lookupTSType(target, lookupName, line, visited)
		}
	}
	return &shared.SchemaNode{Type: shared.TypeAny}, nil
}

func (r *SchemaResolver) parseTSObjectBody(fromFile, rawBody string, line int, visited map[string]bool) (*shared.SchemaNode, shared.Diagnostics) {
	rawBody = strings.TrimSpace(rawBody)
	if len(rawBody) < 2 || rawBody[0] != '{' || rawBody[len(rawBody)-1] != '}' {
		return &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}, nil
	}
	inner := rawBody[1 : len(rawBody)-1]
	tokens := Lex(fromFile, []byte(inner))

	node := &shared.SchemaNode{
		Type:       shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{},
	}
	var diags shared.Diagnostics
	reqSet := map[string]bool{}

	var pendingDoc string
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind == TokEOF {
			break
		}
		if tokens[i].Kind == TokJSDoc {
			pendingDoc = CleanJSDoc(tokens[i].Text)
			continue
		}
		if tokens[i].Kind == TokSemi || tokens[i].Kind == TokComma {
			continue
		}
		// Skip modifiers like `readonly`, `public`, `private`
		if tokens[i].Kind == TokIdent && (tokens[i].Text == "readonly" || tokens[i].Text == "public" || tokens[i].Text == "private" || tokens[i].Text == "protected") {
			continue
		}
		if tokens[i].Kind != TokIdent && tokens[i].Kind != TokString {
			continue
		}
		propName := tokens[i].Text
		if tokens[i].Kind == TokString {
			if s, ok := ParseStringLiteral(propName); ok {
				propName = s
			}
		}
		j := i + 1
		optional := false
		if j < len(tokens) && tokens[j].Kind == TokQuestion {
			optional = true
			j++
		}
		if j >= len(tokens) || tokens[j].Kind != TokColon {
			pendingDoc = ""
			continue
		}
		typeStart := j + 1
		// Scan until top-level `;`, `,`, or newline boundary
		par, brace, brk, angle := 0, 0, 0, 0
		k := typeStart
		for k < len(tokens) && tokens[k].Kind != TokEOF {
			tk := tokens[k]
			if par == 0 && brace == 0 && brk == 0 && angle == 0 {
				if tk.Kind == TokSemi || tk.Kind == TokComma {
					break
				}
				if k > typeStart && tk.Line > tokens[k-1].Line {
					if tk.Kind == TokJSDoc {
						break
					}
					// Next line looks like `propName?: ...` or `propName: ...`
					if (tk.Kind == TokIdent || tk.Kind == TokString) && k+1 < len(tokens) &&
						(tokens[k+1].Kind == TokColon || tokens[k+1].Kind == TokQuestion) {
						break
					}
				}
			}
			switch tk.Kind {
			case TokLParen:
				par++
			case TokRParen:
				if par > 0 {
					par--
				}
			case TokLBrace:
				brace++
			case TokRBrace:
				if brace > 0 {
					brace--
				}
			case TokLBracket:
				brk++
			case TokRBracket:
				if brk > 0 {
					brk--
				}
			case TokLAngle:
				angle++
			case TokRAngle:
				if angle > 0 {
					angle--
				}
			}
			k++
		}
		if k > typeStart {
			typeExpr := strings.TrimSpace(inner[tokens[typeStart].Start:tokens[k-1].End])
			propSchema, d := r.resolveTS(fromFile, typeExpr, line, visited)
			diags = append(diags, d...)
			if propSchema == nil {
				propSchema = &shared.SchemaNode{Type: shared.TypeAny}
			}
			if pendingDoc != "" && propSchema.Description == "" {
				propSchema.Description = pendingDoc
			}
			node.Properties[propName] = propSchema
			if !optional {
				reqSet[propName] = true
			}
		}
		pendingDoc = ""
		if k < len(tokens) && (tokens[k].Kind == TokSemi || tokens[k].Kind == TokComma) {
			i = k
		} else {
			i = k - 1
		}
	}
	node.Required = sortedKeys(reqSet)
	return node, diags
}

// SanitizeSchema enforces all IR v1.0 SchemaNode invariants so Validate() never fails.
func SanitizeSchema(s *shared.SchemaNode) *shared.SchemaNode {
	if s == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	return sanitizeDepth(s, 0)
}

func sanitizeDepth(s *shared.SchemaNode, depth int) *shared.SchemaNode {
	if s == nil || depth >= shared.MaxSchemaDepth-2 {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	cp := *s
	if !cp.Type.Valid() {
		cp.Type = shared.TypeAny
	}
	if cp.Type != shared.TypeString {
		cp.MinLength = nil
		cp.MaxLength = nil
	} else {
		if cp.MinLength != nil && *cp.MinLength < 0 {
			cp.MinLength = nil
		}
		if cp.MaxLength != nil && *cp.MaxLength < 0 {
			cp.MaxLength = nil
		}
		if cp.MinLength != nil && cp.MaxLength != nil && *cp.MinLength > *cp.MaxLength {
			cp.MinLength = nil
			cp.MaxLength = nil
		}
	}
	if cp.Type != shared.TypeNumber && cp.Type != shared.TypeInteger {
		cp.Minimum = nil
		cp.Maximum = nil
	} else if cp.Minimum != nil && cp.Maximum != nil && *cp.Minimum > *cp.Maximum {
		cp.Minimum = nil
		cp.Maximum = nil
	}

	if len(cp.Enum) > 0 {
		var validEnum []any
		for _, e := range cp.Enum {
			if enumCompatible(cp.Type, e) {
				validEnum = append(validEnum, e)
			}
		}
		cp.Enum = validEnum
	}

	if cp.Type == shared.TypeArray {
		if cp.Items == nil {
			cp.Items = &shared.SchemaNode{Type: shared.TypeAny}
		} else {
			cp.Items = sanitizeDepth(cp.Items, depth+1)
		}
	} else {
		cp.Items = nil
	}

	if cp.Type == shared.TypeObject {
		if len(cp.Properties) > 0 {
			cleanProps := make(map[string]*shared.SchemaNode, len(cp.Properties))
			for k, v := range cp.Properties {
				k = strings.TrimSpace(k)
				if k == "" {
					continue
				}
				cleanProps[k] = sanitizeDepth(v, depth+1)
			}
			cp.Properties = cleanProps
		}
		if len(cp.Required) > 0 {
			seen := map[string]bool{}
			var cleanReq []string
			for _, rk := range cp.Required {
				if _, ok := cp.Properties[rk]; ok && !seen[rk] {
					seen[rk] = true
					cleanReq = append(cleanReq, rk)
				}
			}
			sort.Strings(cleanReq)
			cp.Required = cleanReq
		}
	} else {
		cp.Properties = nil
		cp.Required = nil
		cp.AdditionalProperties = nil
	}
	return &cp
}

func enumCompatible(t shared.SchemaType, e any) bool {
	switch t {
	case shared.TypeString:
		_, ok := e.(string)
		return ok
	case shared.TypeBoolean:
		_, ok := e.(bool)
		return ok
	case shared.TypeInteger:
		switch v := e.(type) {
		case int, int32, int64:
			return true
		case float64:
			return v == float64(int64(v))
		default:
			return false
		}
	case shared.TypeNumber:
		switch e.(type) {
		case int, int32, int64, float32, float64:
			return true
		default:
			return false
		}
	case shared.TypeAny:
		return true
	default:
		return false
	}
}

func matchesOuterParen(s string) bool {
	depth := 0
	var quote byte
	escape := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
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
			continue
		}
		if c == '(' {
			depth++
		} else if c == ')' {
			depth--
			if depth == 0 && i < len(s)-1 {
				return false
			}
		}
	}
	return depth == 0
}

func splitDotChain(expr string) []string {
	var out []string
	start := 0
	par, brace, brk := 0, 0, 0
	var quote byte
	escape := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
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
			continue
		}
		switch c {
		case '(':
			par++
		case ')':
			par--
		case '{':
			brace++
		case '}':
			brace--
		case '[':
			brk++
		case ']':
			brk--
		case '.':
			if par == 0 && brace == 0 && brk == 0 {
				seg := strings.TrimSpace(expr[start:i])
				if seg != "" {
					out = append(out, seg)
				}
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(expr[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

func parseCallSegment(seg string) (string, []string) {
	seg = strings.TrimSpace(seg)
	lp := strings.IndexByte(seg, '(')
	if lp < 0 || !strings.HasSuffix(seg, ")") {
		return seg, nil
	}
	name := strings.TrimSpace(seg[:lp])
	body := strings.TrimSpace(seg[lp+1 : len(seg)-1])
	if body == "" {
		return name, nil
	}
	return name, SplitTopLevel(body, ',')
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ParseIntDefault parses an integer string with fallback.
func ParseIntDefault(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// FormatWarning builds a standard non-blocking Diagnostic warning.
func FormatWarning(code, relFile string, line int, format string, args ...any) shared.Diagnostic {
	return shared.Diagnostic{
		Severity: shared.SeverityWarning,
		Code:     code,
		Message:  fmt.Sprintf(format, args...),
		File:     relFile,
		Line:     line,
	}
}
