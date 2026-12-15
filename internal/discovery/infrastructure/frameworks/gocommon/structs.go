package gocommon

import (
	"go/ast"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// ResolveStructJSONSchema converts a Go struct into a JSON body SchemaNode
// using `json`, `binding`, and `validate` tags plus field doc comments.
func (p *ParsedProject) ResolveStructJSONSchema(name, currentPkg string) (*shared.SchemaNode, shared.Diagnostics) {
	visited := map[string]bool{}
	var diags shared.Diagnostics
	node := p.resolveStruct(name, currentPkg, visited, &diags)
	return SanitizeSchema(node), diags
}

// ResolveTypeExpr converts an arbitrary Go AST type expression into a SchemaNode.
func (p *ParsedProject) ResolveTypeExpr(expr ast.Expr, currentPkg string) (*shared.SchemaNode, shared.Diagnostics) {
	visited := map[string]bool{}
	var diags shared.Diagnostics
	node := p.resolveType(expr, currentPkg, visited, &diags)
	return SanitizeSchema(node), diags
}

// StructBindingMode specifies which struct tags to inspect when extracting parameters.
type StructBindingMode int

const (
	// BindJSON extracts only JSON body schema (`json` tag or exported field name).
	BindJSON StructBindingMode = iota
	// BindQuery extracts query parameters (`form`, `query`, or fallback to lowercase field name).
	BindQuery
	// BindPath extracts path parameters (`uri`, `param`, `params`, `path`).
	BindPath
	// BindHeader extracts header parameters (`header`).
	BindHeader
	// BindMixed inspects all location tags (`uri`/`param`/`params`/`path`, `query`/`form`,
	// `header`, and `json`) — useful for Echo's `c.Bind(&req)` which binds all at once.
	BindMixed
)

// ExtractStructBinding extracts non-body ParamSpecs and/or a JSON body SchemaNode
// from a named Go struct according to mode.
func (p *ParsedProject) ExtractStructBinding(name, currentPkg string, mode StructBindingMode) ([]ParamSpec, *shared.SchemaNode, shared.Diagnostics) {
	st := p.FindStruct(name, currentPkg)
	if st == nil {
		if mode == BindJSON {
			return nil, &shared.SchemaNode{Type: shared.TypeAny}, nil
		}
		return nil, nil, nil
	}
	if mode == BindJSON {
		body, diags := p.ResolveStructJSONSchema(name, currentPkg)
		return nil, body, diags
	}

	var (
		params   []ParamSpec
		diags    shared.Diagnostics
		bodyNode = &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}
		bodyReq  = map[string]bool{}
		hasBody  bool
	)

	visited := map[string]bool{st.Package + "." + st.Name: true}
	for _, field := range st.Type.Fields.List {
		if len(field.Names) == 0 {
			continue
		}
		tag := parseStructTag(field.Tag)
		isPtr := false
		if _, ok := field.Type.(*ast.StarExpr); ok {
			isPtr = true
		}
		for _, ident := range field.Names {
			if !isExported(ident.Name) {
				continue
			}
			fieldSchema := p.resolveType(field.Type, st.Package, visited, &diags)
			if isPtr {
				fieldSchema.Nullable = true
			}
			if doc := fieldDoc(field); doc != "" && fieldSchema.Description == "" {
				fieldSchema.Description = doc
			}
			reqFromTag := applyValidationTags(fieldSchema, tag)

			switch mode {
			case BindPath:
				if wire, ok := firstTagName(tag, "uri", "param", "params", "path"); ok {
					params = append(params, ParamSpec{
						WireName:    wire,
						In:          shared.ParamInPath,
						Required:    true,
						Schema:      SanitizeSchema(fieldSchema),
						Description: fieldSchema.Description,
						Line:        p.LineOf(ident.Pos()),
					})
				}
			case BindQuery:
				wire, omit, ok := parseTagValue(tag, "query")
				if !ok {
					wire, omit, ok = parseTagValue(tag, "form")
				}
				if !ok {
					wire = ToSnake(ident.Name)
				}
				if wire == "-" || wire == "" {
					continue
				}
				required := reqFromTag && !omit && !isPtr
				params = append(params, ParamSpec{
					WireName:    wire,
					In:          shared.ParamInQuery,
					Required:    required,
					Schema:      SanitizeSchema(fieldSchema),
					Description: fieldSchema.Description,
					Line:        p.LineOf(ident.Pos()),
				})
			case BindHeader:
				wire, omit, ok := parseTagValue(tag, "header")
				if !ok || wire == "-" || wire == "" {
					continue
				}
				params = append(params, ParamSpec{
					WireName:    wire,
					In:          shared.ParamInHeader,
					Required:    reqFromTag && !omit && !isPtr,
					Schema:      SanitizeSchema(fieldSchema),
					Description: fieldSchema.Description,
					Line:        p.LineOf(ident.Pos()),
				})
			case BindMixed:
				if wire, ok := firstTagName(tag, "uri", "param", "params", "path"); ok {
					params = append(params, ParamSpec{
						WireName:    wire,
						In:          shared.ParamInPath,
						Required:    true,
						Schema:      SanitizeSchema(fieldSchema),
						Description: fieldSchema.Description,
						Line:        p.LineOf(ident.Pos()),
					})
				}
				if wire, omit, ok := parseTagValue(tag, "query"); ok && wire != "-" && wire != "" {
					params = append(params, ParamSpec{
						WireName:    wire,
						In:          shared.ParamInQuery,
						Required:    reqFromTag && !omit && !isPtr,
						Schema:      SanitizeSchema(fieldSchema),
						Description: fieldSchema.Description,
						Line:        p.LineOf(ident.Pos()),
					})
				} else if wire, omit, ok := parseTagValue(tag, "form"); ok && wire != "-" && wire != "" {
					params = append(params, ParamSpec{
						WireName:    wire,
						In:          shared.ParamInQuery,
						Required:    reqFromTag && !omit && !isPtr,
						Schema:      SanitizeSchema(fieldSchema),
						Description: fieldSchema.Description,
						Line:        p.LineOf(ident.Pos()),
					})
				}
				if wire, omit, ok := parseTagValue(tag, "header"); ok && wire != "-" && wire != "" {
					params = append(params, ParamSpec{
						WireName:    wire,
						In:          shared.ParamInHeader,
						Required:    reqFromTag && !omit && !isPtr,
						Schema:      SanitizeSchema(fieldSchema),
						Description: fieldSchema.Description,
						Line:        p.LineOf(ident.Pos()),
					})
				}
				if wire, omit, ok := parseTagValue(tag, "json"); ok && wire != "-" {
					if wire == "" {
						wire = ident.Name
					}
					hasBody = true
					bodyNode.Properties[wire] = SanitizeSchema(fieldSchema)
					if reqFromTag || (!omit && !isPtr) {
						bodyReq[wire] = true
					}
				}
			}
		}
	}

	if mode == BindMixed && hasBody {
		bodyNode.Required = sortedBoolKeys(bodyReq)
		return params, SanitizeSchema(bodyNode), diags
	}
	return params, nil, diags
}

func (p *ParsedProject) resolveStruct(name, currentPkg string, visited map[string]bool, diags *shared.Diagnostics) *shared.SchemaNode {
	st := p.FindStruct(name, currentPkg)
	if st == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	key := st.Package + "." + st.Name
	if visited[key] {
		*diags = append(*diags, shared.Diagnostic{
			Severity: shared.SeverityWarning,
			Code:     shared.CodeRefCycle,
			Message:  "cyclic Go struct reference detected: " + key,
			File:     st.RelFile,
			Line:     st.Line,
		})
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	visited[key] = true
	defer delete(visited, key)

	node := &shared.SchemaNode{
		Type:        shared.TypeObject,
		Description: st.Doc,
		Properties:  map[string]*shared.SchemaNode{},
	}
	reqSet := map[string]bool{}
	p.collectStructFields(st, visited, diags, node.Properties, reqSet)
	node.Required = sortedBoolKeys(reqSet)
	return node
}

func (p *ParsedProject) collectStructFields(
	st *StructInfo,
	visited map[string]bool,
	diags *shared.Diagnostics,
	props map[string]*shared.SchemaNode,
	reqSet map[string]bool,
) {
	if st == nil || st.Type == nil || st.Type.Fields == nil {
		return
	}
	for _, field := range st.Type.Fields.List {
		tag := parseStructTag(field.Tag)
		// Embedded struct
		if len(field.Names) == 0 {
			if jName, _, ok := parseTagValue(tag, "json"); ok && jName == "-" {
				continue
			}
			embName := TypeExprName(field.Type)
			if emb := p.FindStruct(embName, st.Package); emb != nil {
				embKey := emb.Package + "." + emb.Name
				if !visited[embKey] {
					visited[embKey] = true
					p.collectStructFields(emb, visited, diags, props, reqSet)
					delete(visited, embKey)
				}
			}
			continue
		}

		isPtr := false
		if _, ok := field.Type.(*ast.StarExpr); ok {
			isPtr = true
		}

		for _, ident := range field.Names {
			if !isExported(ident.Name) {
				continue
			}
			wire, omit, hasJSON := parseTagValue(tag, "json")
			if hasJSON && wire == "-" {
				continue
			}
			// If field is exclusively tagged for uri/param/query/header without json tag, skip from JSON body
			if !hasJSON && hasAnyTag(tag, "uri", "param", "params", "path", "query", "header") {
				continue
			}
			if wire == "" {
				wire = ident.Name
			}
			fieldSchema := p.resolveType(field.Type, st.Package, visited, diags)
			if isPtr {
				fieldSchema.Nullable = true
			}
			if doc := fieldDoc(field); doc != "" && fieldSchema.Description == "" {
				fieldSchema.Description = doc
			}
			reqTag := applyValidationTags(fieldSchema, tag)
			props[wire] = fieldSchema
			if reqTag || (!omit && !isPtr) {
				reqSet[wire] = true
			}
		}
	}
}

func (p *ParsedProject) resolveType(expr ast.Expr, currentPkg string, visited map[string]bool, diags *shared.Diagnostics) *shared.SchemaNode {
	if expr == nil {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	switch t := expr.(type) {
	case *ast.StarExpr:
		n := p.resolveType(t.X, currentPkg, visited, diags)
		n.Nullable = true
		return n
	case *ast.Ident:
		switch t.Name {
		case "string":
			return &shared.SchemaNode{Type: shared.TypeString}
		case "bool":
			return &shared.SchemaNode{Type: shared.TypeBoolean}
		case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "byte", "rune":
			return &shared.SchemaNode{Type: shared.TypeInteger}
		case "float32", "float64":
			return &shared.SchemaNode{Type: shared.TypeNumber}
		case "any":
			return &shared.SchemaNode{Type: shared.TypeAny}
		}
		if st := p.FindStruct(t.Name, currentPkg); st != nil {
			return p.resolveStruct(t.Name, currentPkg, visited, diags)
		}
		if under, ok := p.NamedTypes[currentPkg+"."+t.Name]; ok {
			return p.resolveType(under, currentPkg, visited, diags)
		}
		if under, ok := p.NamedTypes[t.Name]; ok {
			return p.resolveType(under, currentPkg, visited, diags)
		}
		return &shared.SchemaNode{Type: shared.TypeAny}

	case *ast.SelectorExpr:
		pkgName := ""
		if id, ok := t.X.(*ast.Ident); ok {
			pkgName = id.Name
		}
		full := pkgName + "." + t.Sel.Name
		switch full {
		case "time.Time":
			return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}
		case "uuid.UUID":
			return &shared.SchemaNode{Type: shared.TypeString, Format: "uuid"}
		case "json.RawMessage":
			return &shared.SchemaNode{Type: shared.TypeAny}
		case "decimal.Decimal":
			return &shared.SchemaNode{Type: shared.TypeNumber}
		}
		if st := p.FindStruct(full, pkgName); st != nil {
			return p.resolveStruct(full, pkgName, visited, diags)
		}
		return &shared.SchemaNode{Type: shared.TypeAny}

	case *ast.ArrayType:
		// []byte -> string
		if id, ok := t.Elt.(*ast.Ident); ok && id.Name == "byte" {
			return &shared.SchemaNode{Type: shared.TypeString}
		}
		item := p.resolveType(t.Elt, currentPkg, visited, diags)
		return &shared.SchemaNode{Type: shared.TypeArray, Items: item}

	case *ast.MapType:
		return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: shared.Ptr(true)}

	case *ast.StructType:
		tmp := &StructInfo{Package: currentPkg, Type: t}
		node := &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}
		reqSet := map[string]bool{}
		p.collectStructFields(tmp, visited, diags, node.Properties, reqSet)
		node.Required = sortedBoolKeys(reqSet)
		return node

	case *ast.InterfaceType:
		return &shared.SchemaNode{Type: shared.TypeAny}

	default:
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
}

func parseStructTag(lit *ast.BasicLit) reflect.StructTag {
	if lit == nil {
		return ""
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return reflect.StructTag(s)
}

func parseTagValue(tag reflect.StructTag, key string) (name string, omitempty bool, present bool) {
	val, ok := tag.Lookup(key)
	if !ok {
		return "", false, false
	}
	parts := strings.Split(val, ",")
	name = strings.TrimSpace(parts[0])
	for _, opt := range parts[1:] {
		if strings.TrimSpace(opt) == "omitempty" {
			omitempty = true
		}
	}
	return name, omitempty, true
}

func firstTagName(tag reflect.StructTag, keys ...string) (string, bool) {
	for _, k := range keys {
		if name, _, ok := parseTagValue(tag, k); ok && name != "" && name != "-" {
			return name, true
		}
	}
	return "", false
}

func hasAnyTag(tag reflect.StructTag, keys ...string) bool {
	for _, k := range keys {
		if _, ok := tag.Lookup(k); ok {
			return true
		}
	}
	return false
}

// applyValidationTags parses Gin `binding:"..."` and go-playground `validate:"..."` tags.
// Returns true if the tag explicitly marks the field `required`.
func applyValidationTags(s *shared.SchemaNode, tag reflect.StructTag) bool {
	var rawParts []string
	if v := strings.TrimSpace(tag.Get("binding")); v != "" {
		rawParts = append(rawParts, strings.Split(v, ",")...)
	}
	if v := strings.TrimSpace(tag.Get("validate")); v != "" {
		rawParts = append(rawParts, strings.Split(v, ",")...)
	}
	required := false
	for _, part := range rawParts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "required" {
			required = true
			continue
		}
		if part == "email" && s.Type == shared.TypeString {
			s.Format = "email"
			continue
		}
		if (part == "uuid" || part == "uuid4" || part == "uuid3" || part == "uuid5") && s.Type == shared.TypeString {
			s.Format = "uuid"
			continue
		}
		if (part == "url" || part == "uri" || part == "http_url") && s.Type == shared.TypeString {
			s.Format = "uri"
			continue
		}
		if eq := strings.IndexByte(part, '='); eq > 0 {
			k := strings.TrimSpace(part[:eq])
			v := strings.TrimSpace(part[eq+1:])
			switch k {
			case "min", "gte":
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					if s.Type == shared.TypeString {
						iv := int(math.Round(f))
						if iv >= 0 {
							s.MinLength = shared.Ptr(iv)
						}
					} else if s.Type == shared.TypeNumber || s.Type == shared.TypeInteger {
						s.Minimum = shared.Ptr(f)
					}
				}
			case "max", "lte":
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					if s.Type == shared.TypeString {
						iv := int(math.Round(f))
						if iv >= 0 {
							s.MaxLength = shared.Ptr(iv)
						}
					} else if s.Type == shared.TypeNumber || s.Type == shared.TypeInteger {
						s.Maximum = shared.Ptr(f)
					}
				}
			case "oneof":
				items := strings.Fields(v)
				if len(items) > 0 {
					var enumVals []any
					for _, item := range items {
						switch s.Type {
						case shared.TypeString:
							enumVals = append(enumVals, item)
						case shared.TypeInteger:
							if iv, err := strconv.Atoi(item); err == nil {
								enumVals = append(enumVals, iv)
							}
						case shared.TypeNumber:
							if fv, err := strconv.ParseFloat(item, 64); err == nil {
								enumVals = append(enumVals, fv)
							}
						}
					}
					if len(enumVals) > 0 {
						s.Enum = enumVals
					}
				}
			}
		}
	}
	return required
}

func fieldDoc(f *ast.Field) string {
	if f.Doc != nil {
		if d := CleanGoDoc(f.Doc); d != "" {
			return d
		}
	}
	if f.Comment != nil {
		return CleanGoDoc(f.Comment)
	}
	return ""
}

func isExported(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		return unicode.IsUpper(r)
	}
	return false
}

// SanitizeSchema enforces IR v1.0 SchemaNode invariants so Validate() always passes.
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

func sortedBoolKeys(m map[string]bool) []string {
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
