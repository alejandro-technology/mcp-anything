package aspnet

import (
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TypeDef holds a parsed C# class, record, struct, or enum definition.
type TypeDef struct {
	Name       string
	Kind       string // "class" | "record" | "struct" | "enum"
	BaseType   string
	Fields     []FieldDef
	EnumValues []string
}

// FieldDef represents a property or positional record parameter.
type FieldDef struct {
	Name        string
	JSONName    string
	TypeExpr    string
	Nullable    bool
	HasDefault  bool
	Required    bool
	Ignore      bool
	Description string
	Format      string
	MinLength   *int
	MaxLength   *int
	Minimum     *float64
	Maximum     *float64
}

// Attribute represents a parsed C# attribute like [Route("api/[controller]")] or [StringLength(100, MinimumLength = 3)].
type Attribute struct {
	Name     string            // normalized without "Attribute" suffix
	PosArgs  []string          // positional string/raw args
	NamedArg map[string]string // named args like Name -> "X-Tenant-Id"
	RawArgs  string
	Line     int
}

// TypeResolver indexes C# DTOs/records/enums and resolves them to SchemaNode trees.
type TypeResolver struct {
	types map[string]*TypeDef
}

// NewTypeResolver scans all CSFiles and indexes every class, record, struct, and enum.
func NewTypeResolver(files []CSFile) *TypeResolver {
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
		kind := ""
		switch toks[i].Val {
		case "enum":
			kind = "enum"
		case "class", "struct":
			kind = toks[i].Val
		case "record":
			kind = "record"
			if i+1 < n && toks[i+1].Kind == TokIdent && (toks[i+1].Val == "class" || toks[i+1].Val == "struct") {
				i++
			}
		default:
			continue
		}

		// Ensure it's a declaration: next token is identifier (type name)
		if i+1 >= n || toks[i+1].Kind != TokIdent {
			continue
		}
		// Skip generic constraint `where T : class` or `where T : struct`
		if i > 0 && toks[i-1].Kind == TokPunct && toks[i-1].Val == ":" {
			continue
		}

		nameIdx := i + 1
		typeName := toks[nameIdx].Val
		j := nameIdx + 1

		// Skip generic type params `<T>`
		if j < n && toks[j].Kind == TokPunct && toks[j].Val == "<" {
			if closeGen := matchBalanced(toks, j, "<", ">"); closeGen > 0 {
				j = closeGen + 1
			}
		}

		td := &TypeDef{Name: typeName, Kind: kind}

		// Optional positional record parameters `(...)`
		if kind == "record" && j < n && toks[j].Kind == TokPunct && toks[j].Val == "(" {
			closeParen := matchBalanced(toks, j, "(", ")")
			if closeParen > j {
				td.Fields = append(td.Fields, parseRecordParams(lf, toks[j+1:closeParen])...)
				j = closeParen + 1
			}
		}

		// Optional base type `: BaseClass, IInterface`
		if j < n && toks[j].Kind == TokPunct && toks[j].Val == ":" {
			j++
			for j < n && !(toks[j].Kind == TokPunct && (toks[j].Val == "{" || toks[j].Val == ";")) {
				if td.BaseType == "" && toks[j].Kind == TokIdent && !strings.HasPrefix(toks[j].Val, "I") {
					td.BaseType = toks[j].Val
				}
				// Handle base generic or simple name: if `BaseDto` starts with `I` followed by lowercase, it's a class not interface
				if td.BaseType == "" && toks[j].Kind == TokIdent && len(toks[j].Val) > 1 && toks[j].Val[0] == 'I' && toks[j].Val[1] >= 'a' && toks[j].Val[1] <= 'z' {
					td.BaseType = toks[j].Val
				}
				j++
			}
		}

		// Optional body `{ ... }`
		if j < n && toks[j].Kind == TokPunct && toks[j].Val == "{" {
			closeBrace := matchBalanced(toks, j, "{", "}")
			if closeBrace > j {
				if kind == "enum" {
					td.EnumValues = parseEnumMembers(toks[j+1 : closeBrace])
				} else {
					td.Fields = append(td.Fields, parseClassMembers(lf, toks[j+1:closeBrace])...)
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

func parseEnumMembers(toks []Token) []string {
	var out []string
	expectName := true
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == TokPunct {
			if t.Val == "[" {
				if end := matchBalanced(toks, i, "[", "]"); end > 0 {
					i = end
				}
				continue
			}
			if t.Val == "," {
				expectName = true
			} else if t.Val == "=" {
				expectName = false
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

func parseRecordParams(lf *LexedFile, toks []Token) []FieldDef {
	var fields []FieldDef
	parts := splitTopLevelComma(toks)
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		attrs, rest := consumeLeadingAttributes(part)
		if len(rest) < 2 {
			continue
		}
		// Optional `= default`
		hasDefault := false
		typeAndName := rest
		for idx, t := range rest {
			if t.Kind == TokPunct && t.Val == "=" {
				hasDefault = true
				typeAndName = rest[:idx]
				break
			}
		}
		if len(typeAndName) < 2 {
			continue
		}
		nameTok := typeAndName[len(typeAndName)-1]
		if nameTok.Kind != TokIdent {
			continue
		}
		typeExpr, nullable := joinTypeExpr(typeAndName[:len(typeAndName)-1])
		if typeExpr == "" {
			continue
		}
		fd := FieldDef{
			Name:        nameTok.Val,
			JSONName:    toCamelCase(nameTok.Val),
			TypeExpr:    typeExpr,
			Nullable:    nullable,
			HasDefault:  hasDefault,
			Required:    !nullable && !hasDefault,
			Description: lf.SummaryBefore(nameTok.Line),
		}
		applyFieldAttributes(&fd, attrs)
		if !fd.Ignore {
			fields = append(fields, fd)
		}
	}
	return fields
}

func parseClassMembers(lf *LexedFile, toks []Token) []FieldDef {
	var fields []FieldDef
	n := len(toks)
	i := 0
	for i < n {
		// Skip nested braces (methods, constructors, nested types)
		if toks[i].Kind == TokPunct && toks[i].Val == "{" {
			if end := matchBalanced(toks, i, "{", "}"); end > 0 {
				i = end + 1
				continue
			}
		}
		// Collect attributes before a member
		var attrs []Attribute
		for i < n && toks[i].Kind == TokPunct && toks[i].Val == "[" {
			if end := matchBalanced(toks, i, "[", "]"); end > 0 {
				attrs = append(attrs, parseAttributeGroup(toks[i+1:end], toks[i].Line)...)
				i = end + 1
			} else {
				break
			}
		}

		// Scan statement until `{`, `;`, or `=>` at depth 0
		stmtStart := i
		hasMethodParen := false
		hasGetterSetter := false
		hasRequiredMod := false
		isNestedType := false
		propLine := 0
		if i < n {
			propLine = toks[i].Line
		}

		for i < n {
			t := toks[i]
			if t.Kind == TokIdent && (t.Val == "class" || t.Val == "record" || t.Val == "struct" || t.Val == "enum" || t.Val == "interface") {
				isNestedType = true
			}
			if t.Kind == TokIdent && t.Val == "required" {
				hasRequiredMod = true
			}
			if t.Kind == TokPunct {
				if t.Val == "(" {
					hasMethodParen = true
					if end := matchBalanced(toks, i, "(", ")"); end > 0 {
						i = end + 1
						continue
					}
				}
				if t.Val == "{" {
					end := matchBalanced(toks, i, "{", "}")
					if end > i {
						// Check if `{ get; set; }` or `{ get; init; }`
						for k := i + 1; k < end; k++ {
							if toks[k].Kind == TokIdent && (toks[k].Val == "get" || toks[k].Val == "set" || toks[k].Val == "init") {
								hasGetterSetter = true
								break
							}
						}
						if hasGetterSetter && !hasMethodParen && !isNestedType {
							if fd, ok := buildPropertyField(lf, toks[stmtStart:i], attrs, hasRequiredMod, propLine); ok {
								fields = append(fields, fd)
							}
						}
						i = end + 1
						// Skip optional `= default;` after `{ get; set; }`
						if hasGetterSetter && i < n && toks[i].Kind == TokPunct && toks[i].Val == "=" {
							for i < n && !(toks[i].Kind == TokPunct && toks[i].Val == ";") {
								i++
							}
							if i < n {
								i++
							}
						}
						break
					}
				}
				if t.Val == ";" {
					i++
					break
				}
				if t.Val == "=>" {
					for i < n && !(toks[i].Kind == TokPunct && toks[i].Val == ";") {
						i++
					}
					if i < n {
						i++
					}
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

func buildPropertyField(lf *LexedFile, header []Token, attrs []Attribute, hasRequiredMod bool, line int) (FieldDef, bool) {
	// Filter out visibility/modifier keywords
	var filtered []Token
	for _, t := range header {
		if t.Kind == TokIdent {
			switch t.Val {
			case "public", "private", "protected", "internal", "static", "readonly", "virtual", "override", "abstract", "sealed", "new", "required", "volatile":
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
	typeExpr, nullable := joinTypeExpr(filtered[:len(filtered)-1])
	if typeExpr == "" {
		return FieldDef{}, false
	}
	fd := FieldDef{
		Name:        nameTok.Val,
		JSONName:    toCamelCase(nameTok.Val),
		TypeExpr:    typeExpr,
		Nullable:    nullable,
		Required:    hasRequiredMod,
		Description: lf.SummaryBefore(line),
	}
	applyFieldAttributes(&fd, attrs)
	if fd.Ignore {
		return FieldDef{}, false
	}
	return fd, true
}

func applyFieldAttributes(fd *FieldDef, attrs []Attribute) {
	for _, a := range attrs {
		switch strings.ToLower(a.Name) {
		case "required":
			fd.Required = true
		case "jsonignore":
			fd.Ignore = true
		case "jsonpropertyname":
			if len(a.PosArgs) > 0 && a.PosArgs[0] != "" {
				fd.JSONName = a.PosArgs[0]
			} else if v, ok := a.NamedArg["Name"]; ok && v != "" {
				fd.JSONName = v
			}
		case "emailaddress":
			fd.Format = "email"
		case "url":
			fd.Format = "uri"
		case "minlength":
			if len(a.PosArgs) > 0 {
				if v, err := strconv.Atoi(a.PosArgs[0]); err == nil {
					fd.MinLength = &v
				}
			}
		case "maxlength", "stringlength":
			if len(a.PosArgs) > 0 {
				if v, err := strconv.Atoi(a.PosArgs[0]); err == nil {
					fd.MaxLength = &v
				}
			}
			if ml, ok := a.NamedArg["MinimumLength"]; ok {
				if v, err := strconv.Atoi(ml); err == nil {
					fd.MinLength = &v
				}
			}
		case "range":
			if len(a.PosArgs) >= 2 {
				if minV, err := strconv.ParseFloat(a.PosArgs[0], 64); err == nil {
					fd.Minimum = &minV
				}
				if maxV, err := strconv.ParseFloat(a.PosArgs[1], 64); err == nil {
					fd.Maximum = &maxV
				}
			}
		}
	}
}

// ResolveType converts a C# type expression into a shared.SchemaNode.
func (r *TypeResolver) ResolveType(typeExpr string) *shared.SchemaNode {
	return r.resolveDepth(typeExpr, map[string]bool{}, 0)
}

// IsKnownType reports whether typeExpr refers to a local class/record/struct/enum.
func (r *TypeResolver) IsKnownType(typeExpr string) bool {
	base := stripNullableAndNS(typeExpr)
	_, ok := r.types[base]
	return ok
}

func (r *TypeResolver) resolveDepth(typeExpr string, visited map[string]bool, depth int) *shared.SchemaNode {
	if depth >= shared.MaxSchemaDepth-4 {
		return &shared.SchemaNode{Type: shared.TypeAny}
	}
	raw := strings.TrimSpace(typeExpr)
	nullable := false
	if strings.HasSuffix(raw, "?") {
		nullable = true
		raw = strings.TrimSuffix(raw, "?")
	}
	if strings.HasPrefix(raw, "Nullable<") && strings.HasSuffix(raw, ">") {
		nullable = true
		raw = strings.TrimSuffix(strings.TrimPrefix(raw, "Nullable<"), ">")
	}
	raw = strings.TrimSpace(raw)

	// Arrays: T[]
	if strings.HasSuffix(raw, "[]") {
		elem := strings.TrimSuffix(raw, "[]")
		node := &shared.SchemaNode{
			Type:     shared.TypeArray,
			Items:    r.resolveDepth(elem, visited, depth+1),
			Nullable: nullable,
		}
		return node
	}

	// Generic collections / dictionaries
	if base, args, ok := splitGeneric(raw); ok {
		shortBase := stripNS(base)
		switch shortBase {
		case "List", "IList", "IEnumerable", "IReadOnlyList", "IReadOnlyCollection", "ICollection", "HashSet", "ISet", "Collection":
			var items *shared.SchemaNode
			if len(args) >= 1 {
				items = r.resolveDepth(args[0], visited, depth+1)
			} else {
				items = &shared.SchemaNode{Type: shared.TypeAny}
			}
			return &shared.SchemaNode{Type: shared.TypeArray, Items: items, Nullable: nullable}
		case "Dictionary", "IDictionary", "IReadOnlyDictionary", "ConcurrentDictionary":
			t := true
			return &shared.SchemaNode{Type: shared.TypeObject, AdditionalProperties: &t, Nullable: nullable}
		case "Task", "ValueTask", "ActionResult":
			if len(args) >= 1 {
				return r.resolveDepth(args[0], visited, depth+1)
			}
		}
	}

	short := stripNS(raw)
	switch strings.ToLower(short) {
	case "string", "char":
		return &shared.SchemaNode{Type: shared.TypeString, Nullable: nullable}
	case "guid":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "uuid", Nullable: nullable}
	case "datetime", "datetimeoffset":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date-time", Nullable: nullable}
	case "dateonly":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "date", Nullable: nullable}
	case "uri":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "uri", Nullable: nullable}
	case "int", "int32", "long", "int64", "short", "int16", "byte", "sbyte", "uint", "uint32", "ulong", "uint64", "ushort":
		return &shared.SchemaNode{Type: shared.TypeInteger, Nullable: nullable}
	case "float", "single", "double", "decimal":
		return &shared.SchemaNode{Type: shared.TypeNumber, Nullable: nullable}
	case "bool", "boolean":
		return &shared.SchemaNode{Type: shared.TypeBoolean, Nullable: nullable}
	case "object", "dynamic", "jsonelement", "jsonnode", "jsonobject":
		return &shared.SchemaNode{Type: shared.TypeObject, Nullable: nullable}
	case "iformfile":
		return &shared.SchemaNode{Type: shared.TypeString, Format: "binary", Description: "File upload", Nullable: nullable}
	}

	if td, ok := r.types[short]; ok {
		if td.Kind == "enum" {
			enumVals := make([]any, 0, len(td.EnumValues))
			for _, v := range td.EnumValues {
				enumVals = append(enumVals, v)
			}
			return &shared.SchemaNode{Type: shared.TypeString, Enum: enumVals, Nullable: nullable}
		}
		if visited[short] {
			return &shared.SchemaNode{Type: shared.TypeObject, Nullable: nullable}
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
			Nullable:   nullable,
		}
	}

	return &shared.SchemaNode{Type: shared.TypeAny, Nullable: nullable}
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

// IsFrameworkInjectedType reports whether a C# parameter type is injected by ASP.NET Core DI/runtime.
func IsFrameworkInjectedType(typeExpr string) bool {
	short := stripNullableAndNS(typeExpr)
	if base, _, ok := splitGeneric(short); ok {
		short = stripNS(base)
	}
	switch short {
	case "CancellationToken", "HttpContext", "HttpRequest", "HttpResponse",
		"ClaimsPrincipal", "IServiceProvider", "ILogger", "IWebHostEnvironment",
		"IHostEnvironment", "IConfiguration", "IMediator", "ISender", "IPublisher",
		"IOptions", "IOptionsSnapshot", "IOptionsMonitor", "LinkGenerator":
		return true
	}
	if strings.HasPrefix(short, "I") && len(short) > 2 && short[1] >= 'A' && short[1] <= 'Z' {
		switch short {
		case "IFormFile", "IEnumerable", "IList", "ICollection", "IReadOnlyList",
			"IReadOnlyCollection", "IDictionary", "IReadOnlyDictionary", "ISet":
			return false
		}
		if strings.HasSuffix(short, "Service") || strings.HasSuffix(short, "Repository") ||
			strings.HasSuffix(short, "Handler") || strings.HasSuffix(short, "Client") ||
			strings.HasSuffix(short, "Factory") || strings.HasSuffix(short, "Provider") {
			return true
		}
	}
	return false
}

// IsPrimitiveType reports whether typeExpr is a C# primitive/scalar type.
func IsPrimitiveType(typeExpr string) bool {
	short := strings.ToLower(stripNullableAndNS(typeExpr))
	switch short {
	case "string", "char", "guid", "datetime", "datetimeoffset", "dateonly", "uri",
		"int", "int32", "long", "int64", "short", "int16", "byte", "sbyte",
		"uint", "uint32", "ulong", "uint64", "ushort", "float", "single",
		"double", "decimal", "bool", "boolean":
		return true
	}
	return false
}

// --- shared token parsing helpers for attributes and types ---

func parseAttributeGroup(toks []Token, line int) []Attribute {
	// Multiple attributes can be comma-separated inside `[Attr1, Attr2("x")]`
	// Also strip optional target specifier `[property: JsonPropertyName("x")]`.
	if len(toks) >= 2 && toks[0].Kind == TokIdent && toks[1].Kind == TokPunct && toks[1].Val == ":" {
		toks = toks[2:]
	}
	var attrs []Attribute
	parts := splitTopLevelComma(toks)
	for _, part := range parts {
		if len(part) == 0 || part[0].Kind != TokIdent {
			continue
		}
		name := strings.TrimSuffix(part[0].Val, "Attribute")
		attr := Attribute{
			Name:     name,
			NamedArg: map[string]string{},
			Line:     line,
		}
		if len(part) > 2 && part[1].Kind == TokPunct && part[1].Val == "(" {
			if closeIdx := matchBalanced(part, 1, "(", ")"); closeIdx > 1 {
				inner := part[2:closeIdx]
				attr.RawArgs = joinTokensRaw(inner)
				argParts := splitTopLevelComma(inner)
				for _, ap := range argParts {
					if eqIdx := findAssignIdx(ap); eqIdx > 0 && eqIdx+1 < len(ap) {
						k := ap[eqIdx-1].Val
						v := extractTokenLiteral(ap[eqIdx+1:])
						attr.NamedArg[k] = v
					} else if len(ap) > 0 {
						attr.PosArgs = append(attr.PosArgs, extractTokenLiteral(ap))
					}
				}
			}
		}
		attrs = append(attrs, attr)
	}
	return attrs
}

func consumeLeadingAttributes(toks []Token) ([]Attribute, []Token) {
	var attrs []Attribute
	i := 0
	for i < len(toks) && toks[i].Kind == TokPunct && toks[i].Val == "[" {
		end := matchBalanced(toks, i, "[", "]")
		if end < 0 {
			break
		}
		attrs = append(attrs, parseAttributeGroup(toks[i+1:end], toks[i].Line)...)
		i = end + 1
	}
	return attrs, toks[i:]
}

func splitTopLevelComma(toks []Token) [][]Token {
	var parts [][]Token
	depthParen, depthBracket, depthAngle := 0, 0, 0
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
			case "[":
				depthBracket++
			case "]":
				if depthBracket > 0 {
					depthBracket--
				}
			case "<":
				depthAngle++
			case ">":
				if depthAngle > 0 {
					depthAngle--
				}
			case ",":
				if depthParen == 0 && depthBracket == 0 && depthAngle == 0 {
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

func extractTokenLiteral(toks []Token) string {
	if len(toks) == 0 {
		return ""
	}
	if len(toks) == 1 {
		return toks[0].Val
	}
	// Handle negative numbers like `-10`
	if toks[0].Kind == TokPunct && toks[0].Val == "-" && len(toks) >= 2 && toks[1].Kind == TokNumber {
		return "-" + toks[1].Val
	}
	// Handle `nameof(Foo)` or `typeof(Foo)`
	if toks[0].Kind == TokIdent && (toks[0].Val == "nameof" || toks[0].Val == "typeof") && len(toks) >= 4 && toks[1].Val == "(" {
		return toks[2].Val
	}
	var sb strings.Builder
	for _, t := range toks {
		if t.Kind == TokString || t.Kind == TokNumber || t.Kind == TokIdent {
			sb.WriteString(t.Val)
		}
	}
	return sb.String()
}

func joinTokensRaw(toks []Token) string {
	var parts []string
	for _, t := range toks {
		parts = append(parts, t.Val)
	}
	return strings.Join(parts, " ")
}

func joinTypeExpr(toks []Token) (string, bool) {
	if len(toks) == 0 {
		return "", false
	}
	var sb strings.Builder
	for _, t := range toks {
		sb.WriteString(t.Val)
	}
	s := sb.String()
	nullable := strings.HasSuffix(s, "?") || (strings.HasPrefix(s, "Nullable<") && strings.HasSuffix(s, ">"))
	return s, nullable
}

func stripNullableAndNS(typeExpr string) string {
	s := strings.TrimSpace(typeExpr)
	s = strings.TrimSuffix(s, "?")
	if strings.HasPrefix(s, "Nullable<") && strings.HasSuffix(s, ">") {
		s = strings.TrimSuffix(strings.TrimPrefix(s, "Nullable<"), ">")
	}
	return stripNS(s)
}

func stripNS(typeExpr string) string {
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

func toCamelCase(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	if r[0] >= 'A' && r[0] <= 'Z' {
		r[0] = r[0] - 'A' + 'a'
	}
	return string(r)
}
