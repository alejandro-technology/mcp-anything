package spring

import (
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TypeDef holds a parsed Java class, record, or enum definition.
type TypeDef struct {
	Name       string
	Kind       string // "class" | "record" | "enum"
	BaseType   string
	Fields     []FieldDef
	EnumValues []string
}

// FieldDef represents a Java POJO field or record component.
type FieldDef struct {
	Name        string
	JSONName    string
	TypeExpr    string
	Nullable    bool
	Required    bool
	Ignore      bool
	Description string
	Format      string
	MinLength   *int
	MaxLength   *int
	Minimum     *float64
	Maximum     *float64
}

// Annotation represents a parsed Java annotation like @RequestMapping("/products") or @Size(min = 2, max = 50).
type Annotation struct {
	Name     string
	PosArgs  []string
	ArrayArg []string
	NamedArg map[string]string
	Line     int
}

// TypeResolver indexes Java DTOs, records, and enums and resolves them to SchemaNode trees.
type TypeResolver struct {
	types map[string]*TypeDef
}

// NewTypeResolver scans all JavaFiles and indexes every class, record, and enum.
func NewTypeResolver(files []JavaFile) *TypeResolver {
	r := &TypeResolver{
		types: map[string]*TypeDef{},
	}
	for _, f := range files {
		if f.Lexed == nil {
			continue
		}
		r.indexFile(f.Lexed)
	}
	return r
}

func (r *TypeResolver) indexFile(lf *LexedFile) {
	toks := lf.Tokens
	n := len(toks)
	for i := 0; i < n; i++ {
		if toks[i].Kind != TokIdent {
			continue
		}
		kind := toks[i].Val
		if kind != "class" && kind != "record" && kind != "enum" {
			continue
		}
		if i+1 >= n || toks[i+1].Kind != TokIdent {
			continue
		}
		// Skip `.class` literal
		if i > 0 && toks[i-1].Kind == TokPunct && toks[i-1].Val == "." {
			continue
		}

		typeName := toks[i+1].Val
		j := i + 2

		// Skip generic type parameters `<T>`
		if j < n && toks[j].Kind == TokPunct && toks[j].Val == "<" {
			if closeGen := matchBalanced(toks, j, "<", ">"); closeGen > 0 {
				j = closeGen + 1
			}
		}

		td := &TypeDef{Name: typeName, Kind: kind}

		// Java record components `(...)`
		if kind == "record" && j < n && toks[j].Kind == TokPunct && toks[j].Val == "(" {
			closeParen := matchBalanced(toks, j, "(", ")")
			if closeParen > j {
				td.Fields = append(td.Fields, parseRecordComponents(lf, toks[j+1:closeParen])...)
				j = closeParen + 1
			}
		}

		// `extends BaseClass`
		for j < n && !(toks[j].Kind == TokPunct && (toks[j].Val == "{" || toks[j].Val == ";")) {
			if toks[j].Kind == TokIdent && toks[j].Val == "extends" && j+1 < n && toks[j+1].Kind == TokIdent {
				td.BaseType = toks[j+1].Val
			}
			j++
		}

		if j < n && toks[j].Kind == TokPunct && toks[j].Val == "{" {
			closeBrace := matchBalanced(toks, j, "{", "}")
			if closeBrace > j {
				if kind == "enum" {
					td.EnumValues = parseEnumConstants(toks[j+1 : closeBrace])
				} else {
					td.Fields = append(td.Fields, parseClassFields(lf, toks[j+1:closeBrace])...)
				}
				i = closeBrace
			}
		} else {
			i = j
		}

		if _, exists := r.types[typeName]; !exists {
			r.types[typeName] = td
		}
	}
}

func parseEnumConstants(toks []Token) []string {
	var out []string
	expectName := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == TokPunct {
			if t.Val == ";" {
				break
			}
			if t.Val == "(" {
				if end := matchBalanced(toks, i, "(", ")"); end > 0 {
					i = end
				}
				continue
			}
			if t.Val == "{" {
				if end := matchBalanced(toks, i, "{", "}"); end > 0 {
					i = end
				}
				continue
			}
			if t.Val == "," {
				expectName = true
			}
			continue
		}
		if expectName && t.Kind == TokIdent {
			out = append(out, t.Val)
			expectName = false
		}
	}
	return out
}

func parseRecordComponents(lf *LexedFile, toks []Token) []FieldDef {
	var fields []FieldDef
	parts := splitTopLevelComma(toks)
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		annos, rest := consumeLeadingAnnotations(part)
		if len(rest) < 2 {
			continue
		}
		nameTok := rest[len(rest)-1]
		if nameTok.Kind != TokIdent {
			continue
		}
		typeExpr := joinTokensCompact(rest[:len(rest)-1])
		if typeExpr == "" {
			continue
		}
		fd := FieldDef{
			Name:        nameTok.Val,
			JSONName:    nameTok.Val,
			TypeExpr:    typeExpr,
			Description: lf.SummaryBefore(nameTok.Line),
		}
		applyFieldAnnotations(&fd, annos)
		if !fd.Ignore {
			fields = append(fields, fd)
		}
	}
	return fields
}

func parseClassFields(lf *LexedFile, toks []Token) []FieldDef {
	var fields []FieldDef
	n := len(toks)
	i := 0
	for i < n {
		if toks[i].Kind == TokPunct && toks[i].Val == "{" {
			if end := matchBalanced(toks, i, "{", "}"); end > 0 {
				i = end + 1
				continue
			}
		}

		var annos []Annotation
		for i < n && toks[i].Kind == TokPunct && toks[i].Val == "@" {
			a, next := parseAnnotation(toks, i)
			if a.Name != "" {
				annos = append(annos, a)
			}
			i = next
		}

		stmtStart := i
		hasParen := false
		isStatic := false
		isNestedType := false
		fieldLine := 0
		if i < n {
			fieldLine = toks[i].Line
		}

		for i < n {
			t := toks[i]
			if t.Kind == TokIdent {
				switch t.Val {
				case "static":
					isStatic = true
				case "class", "record", "enum", "interface":
					isNestedType = true
				}
			}
			if t.Kind == TokPunct {
				if t.Val == "(" {
					hasParen = true
					if end := matchBalanced(toks, i, "(", ")"); end > 0 {
						i = end + 1
						continue
					}
				}
				if t.Val == "{" {
					if end := matchBalanced(toks, i, "{", "}"); end > 0 {
						i = end + 1
					} else {
						i++
					}
					break
				}
				if t.Val == ";" {
					if !hasParen && !isStatic && !isNestedType {
						if fd, ok := buildClassField(lf, toks[stmtStart:i], annos, fieldLine); ok {
							fields = append(fields, fd)
						}
					}
					i++
					break
				}
			}
			i++
		}
		if i == stmtStart {
			i++
		}
	}
	return fields
}

func buildClassField(lf *LexedFile, decl []Token, annos []Annotation, line int) (FieldDef, bool) {
	// Strip optional `= initializer`
	for idx, t := range decl {
		if t.Kind == TokPunct && t.Val == "=" {
			decl = decl[:idx]
			break
		}
	}
	var filtered []Token
	for _, t := range decl {
		if t.Kind == TokIdent {
			switch t.Val {
			case "public", "private", "protected", "final", "transient", "volatile":
				continue
			}
		}
		filtered = append(filtered, t)
	}
	if len(filtered) < 2 {
		return FieldDef{}, false
	}
	nameTok := filtered[len(filtered)-1]
	if nameTok.Kind != TokIdent {
		return FieldDef{}, false
	}
	typeExpr := joinTokensCompact(filtered[:len(filtered)-1])
	if typeExpr == "" {
		return FieldDef{}, false
	}
	fd := FieldDef{
		Name:        nameTok.Val,
		JSONName:    nameTok.Val,
		TypeExpr:    typeExpr,
		Description: lf.SummaryBefore(line),
	}
	applyFieldAnnotations(&fd, annos)
	if fd.Ignore {
		return FieldDef{}, false
	}
	return fd, true
}

func applyFieldAnnotations(fd *FieldDef, annos []Annotation) {
	for _, a := range annos {
		switch a.Name {
		case "NotNull", "NotBlank", "NotEmpty":
			fd.Required = true
		case "JsonIgnore":
			fd.Ignore = true
		case "JsonProperty":
			if v := firstNonEmpty(a.NamedArg["value"], firstPosArg(a)); v != "" {
				fd.JSONName = v
			}
		case "Email":
			fd.Format = "email"
		case "Size":
			if minS, ok := a.NamedArg["min"]; ok {
				if v, err := strconv.Atoi(minS); err == nil {
					fd.MinLength = &v
				}
			}
			if maxS, ok := a.NamedArg["max"]; ok {
				if v, err := strconv.Atoi(maxS); err == nil {
					fd.MaxLength = &v
				}
			}
		case "Min", "DecimalMin":
			if raw := firstNonEmpty(a.NamedArg["value"], firstPosArg(a)); raw != "" {
				if v, err := strconv.ParseFloat(raw, 64); err == nil {
					fd.Minimum = &v
				}
			}
		case "Max", "DecimalMax":
			if raw := firstNonEmpty(a.NamedArg["value"], firstPosArg(a)); raw != "" {
				if v, err := strconv.ParseFloat(raw, 64); err == nil {
					fd.Maximum = &v
				}
			}
		case "Positive":
			v := 1.0
			fd.Minimum = &v
		case "PositiveOrZero":
			v := 0.0
			fd.Minimum = &v
		case "Schema":
			if d, ok := a.NamedArg["description"]; ok && d != "" {
				fd.Description = d
			}
			if req, ok := a.NamedArg["required"]; ok && req == "true" {
				fd.Required = true
			}
		}
	}
}

// ResolveType converts a Java type expression into a shared.SchemaNode.
func (r *TypeResolver) ResolveType(typeExpr string) *shared.SchemaNode {
	return r.resolveDepth(typeExpr, map[string]bool{}, 0)
}

func (r *TypeResolver) resolveDepth(typeExpr string, visited map[string]bool, depth int) *shared.SchemaNode {
	if depth >= shared.MaxSchemaDepth-4 {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	raw := strings.TrimSpace(typeExpr)

	// Arrays: T[]
	if strings.HasSuffix(raw, "[]") {
		elem := strings.TrimSuffix(raw, "[]")
		return &shared.SchemaNode{
			Type:  shared.TypeArray,
			Items: r.resolveDepth(elem, visited, depth+1),
		}
	}

	// Generics
	if base, args, ok := splitGeneric(raw); ok {
		shortBase := stripPkg(base)
		switch shortBase {
		case "Optional":
			if len(args) >= 1 {
				node := r.resolveDepth(args[0], visited, depth+1)
				node.Nullable = true
				return node
			}
		case "List", "ArrayList", "LinkedList", "Set", "HashSet", "Collection", "Iterable":
			var items *shared.SchemaNode
			if len(args) >= 1 {
				items = r.resolveDepth(args[0], visited, depth+1)
			} else {
				items = &shared.SchemaNode{Type: shared.TypeAny}
			}
			return &shared.SchemaNode{Type: shared.TypeArray, Items: items}
		case "Map", "HashMap", "LinkedHashMap", "ConcurrentHashMap":
			t := true
			return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: &t}
		case "ResponseEntity", "Mono", "CompletableFuture":
			if len(args) >= 1 {
				return r.resolveDepth(args[0], visited, depth+1)
			}
		case "Flux":
			if len(args) >= 1 {
				return &shared.SchemaNode{Type: shared.TypeArray, Items: r.resolveDepth(args[0], visited, depth+1)}
			}
		}
	}

	short := stripPkg(raw)
	switch short {
	case "String", "CharSequence", "char", "Character":
		return &shared.SchemaNode{Type: shared.TypeString}
	case "UUID":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "uuid"}
	case "Instant", "OffsetDateTime", "ZonedDateTime", "LocalDateTime", "Date":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}
	case "LocalDate":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date"}
	case "URI", "URL":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "uri"}
	case "int", "Integer", "long", "Long", "short", "Short", "byte", "Byte", "BigInteger":
		return &shared.SchemaNode{Type: shared.TypeInteger}
	case "float", "Float", "double", "Double", "BigDecimal":
		return &shared.SchemaNode{Type: shared.TypeNumber}
	case "boolean", "Boolean":
		return &shared.SchemaNode{Type: shared.TypeBoolean}
	case "Object", "JsonNode", "ObjectNode":
		return &shared.SchemaNode{Type: shared.TypeObject}
	case "MultipartFile":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "binary", Description: "File upload"}
	}

	if td, ok := r.types[short]; ok {
		if td.Kind == "enum" {
			enumVals := make([]any, 0, len(td.EnumValues))
			for _, v := range td.EnumValues {
				enumVals = append(enumVals, v)
			}
			return &shared.SchemaNode{Type: shared.TypeString, Enum: enumVals}
		}
		if visited[short] {
			return &shared.SchemaNode{Type: shared.TypeObject}
		}
		visited[short] = true
		defer delete(visited, short)

		props := map[string]*shared.SchemaNode{}
		var req []string
		r.collectProperties(td, visited, depth, props, &req)
		return &shared.SchemaNode{
			Type:       shared.TypeObject,
			Properties: props,
			Required:   req,
		}
	}

	return &shared.SchemaNode{Type: shared.TypeAny}
}

func (r *TypeResolver) collectProperties(td *TypeDef, visited map[string]bool, depth int, props map[string]*shared.SchemaNode, req *[]string) {
	if td.BaseType != "" && !visited[td.BaseType] {
		if base, ok := r.types[td.BaseType]; ok {
			visited[td.BaseType] = true
			r.collectProperties(base, visited, depth, props, req)
			delete(visited, td.BaseType)
		}
	}
	for _, f := range td.Fields {
		propSchema := r.resolveDepth(f.TypeExpr, visited, depth+1)
		if f.Nullable {
			propSchema.Nullable = true
		}
		if f.Description != "" && propSchema.Description == "" {
			propSchema.Description = f.Description
		}
		if f.Format != "" && propSchema.Format == "" {
			propSchema.Format = f.Format
		}
		if f.MinLength != nil {
			propSchema.MinLength = f.MinLength
		}
		if f.MaxLength != nil {
			propSchema.MaxLength = f.MaxLength
		}
		if f.Minimum != nil {
			propSchema.Minimum = f.Minimum
		}
		if f.Maximum != nil {
			propSchema.Maximum = f.Maximum
		}
		props[f.JSONName] = propSchema
		if f.Required {
			*req = append(*req, f.JSONName)
		}
	}
}

// IsFrameworkInjectedType reports whether a Java parameter type is injected by Spring MVC / Security.
func IsFrameworkInjectedType(typeExpr string) bool {
	short := stripPkg(typeExpr)
	if base, _, ok := splitGeneric(short); ok {
		short = stripPkg(base)
	}
	switch short {
	case "HttpServletRequest", "HttpServletResponse", "HttpSession",
		"Principal", "Authentication", "UserDetails", "Model", "ModelMap",
		"RedirectAttributes", "BindingResult", "Errors", "UriComponentsBuilder",
		"ServerWebExchange", "WebRequest", "NativeWebRequest", "Locale", "HttpEntity":
		return true
	}
	return false
}

// IsOptionalType reports whether typeExpr is `Optional<...>`.
func IsOptionalType(typeExpr string) bool {
	base, _, ok := splitGeneric(strings.TrimSpace(typeExpr))
	return ok && stripPkg(base) == "Optional"
}

// --- annotation & token helpers ---

func parseAnnotation(toks []Token, atIdx int) (Annotation, int) {
	if atIdx+1 >= len(toks) || toks[atIdx+1].Kind != TokIdent {
		return Annotation{}, atIdx + 1
	}
	ann := Annotation{
		Name:     toks[atIdx+1].Val,
		NamedArg: map[string]string{},
		Line:     toks[atIdx].Line,
	}
	i := atIdx + 2
	// Handle qualified `@org.springframework.web.bind.annotation.GetMapping`
	for i+1 < len(toks) && toks[i].Kind == TokPunct && toks[i].Val == "." && toks[i+1].Kind == TokIdent {
		ann.Name = toks[i+1].Val
		i += 2
	}
	if i < len(toks) && toks[i].Kind == TokPunct && toks[i].Val == "(" {
		closeIdx := matchBalanced(toks, i, "(", ")")
		if closeIdx > i {
			inner := toks[i+1 : closeIdx]
			argParts := splitTopLevelComma(inner)
			for _, ap := range argParts {
				if eqIdx := findAssignIdx(ap); eqIdx > 0 && eqIdx+1 < len(ap) {
					k := ap[eqIdx-1].Val
					rhs := ap[eqIdx+1:]
					if vals := extractStringArray(rhs); len(vals) > 0 {
						ann.NamedArg[k] = vals[0]
						if k == "value" || k == "path" || k == "method" {
							ann.ArrayArg = append(ann.ArrayArg, vals...)
						}
					} else {
						ann.NamedArg[k] = extractLiteral(rhs)
					}
				} else if len(ap) > 0 {
					if vals := extractStringArray(ap); len(vals) > 0 {
						ann.PosArgs = append(ann.PosArgs, vals[0])
						ann.ArrayArg = append(ann.ArrayArg, vals...)
					} else {
						ann.PosArgs = append(ann.PosArgs, extractLiteral(ap))
					}
				}
			}
			i = closeIdx + 1
		}
	}
	return ann, i
}

func consumeLeadingAnnotations(toks []Token) ([]Annotation, []Token) {
	var annos []Annotation
	i := 0
	for i < len(toks) && toks[i].Kind == TokPunct && toks[i].Val == "@" {
		a, next := parseAnnotation(toks, i)
		if a.Name != "" {
			annos = append(annos, a)
		}
		i = next
	}
	return annos, toks[i:]
}

func splitTopLevelComma(toks []Token) [][]Token {
	var parts [][]Token
	depthParen, depthBrace, depthAngle := 0, 0, 0
	start := 0
	for i, t := range toks {
		if t.Kind == TokPunct {
			switch t.Val {
			case "(":
				depthParen++
			case ")":
				if depthParen > 0 {
					depthParen--
				}
			case "{":
				depthBrace++
			case "}":
				if depthBrace > 0 {
					depthBrace--
				}
			case "<":
				depthAngle++
			case ">":
				if depthAngle > 0 {
					depthAngle--
				}
			case ",":
				if depthParen == 0 && depthBrace == 0 && depthAngle == 0 {
					parts = append(parts, toks[start:i])
					start = i + 1
				}
			}
		}
	}
	if start < len(toks) {
		parts = append(parts, toks[start:])
	}
	return parts
}

func findAssignIdx(toks []Token) int {
	for i, t := range toks {
		if t.Kind == TokPunct && t.Val == "=" {
			return i
		}
	}
	return -1
}

func extractStringArray(toks []Token) []string {
	if len(toks) >= 2 && toks[0].Kind == TokPunct && toks[0].Val == "{" {
		var vals []string
		for _, t := range toks {
			if t.Kind == TokString || t.Kind == TokIdent {
				if t.Val == "RequestMethod" {
					continue
				}
				vals = append(vals, t.Val)
			}
		}
		return vals
	}
	return nil
}

func extractLiteral(toks []Token) string {
	if len(toks) == 0 {
		return ""
	}
	if len(toks) == 1 {
		return toks[0].Val
	}
	if toks[0].Kind == TokPunct && toks[0].Val == "-" && len(toks) >= 2 && toks[1].Kind == TokNumber {
		return "-" + toks[1].Val
	}
	// Handle `RequestMethod.POST`
	if len(toks) >= 3 && toks[len(toks)-2].Kind == TokPunct && toks[len(toks)-2].Val == "." {
		return toks[len(toks)-1].Val
	}
	var sb strings.Builder
	for _, t := range toks {
		if t.Kind == TokString || t.Kind == TokNumber || t.Kind == TokIdent {
			sb.WriteString(t.Val)
		}
	}
	return sb.String()
}

func joinTokensCompact(toks []Token) string {
	var sb strings.Builder
	for _, t := range toks {
		sb.WriteString(t.Val)
	}
	return sb.String()
}

func stripPkg(typeExpr string) string {
	if idx := strings.IndexByte(typeExpr, '<'); idx >= 0 {
		prefix := typeExpr[:idx]
		if dot := strings.LastIndexByte(prefix, '.'); dot >= 0 {
			prefix = prefix[dot+1:]
		}
		return prefix + typeExpr[idx:]
	}
	if dot := strings.LastIndexByte(typeExpr, '.'); dot >= 0 {
		return typeExpr[dot+1:]
	}
	return typeExpr
}

func splitGeneric(raw string) (string, []string, bool) {
	lt := strings.IndexByte(raw, '<')
	if lt <= 0 || !strings.HasSuffix(raw, ">") {
		return "", nil, false
	}
	base := raw[:lt]
	inner := raw[lt+1 : len(raw)-1]
	var args []string
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(inner[start:i]))
				start = i + 1
			}
		}
	}
	if start < len(inner) {
		args = append(args, strings.TrimSpace(inner[start:]))
	}
	return base, args, true
}

func firstPosArg(a Annotation) string {
	if len(a.PosArgs) > 0 {
		return a.PosArgs[0]
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
