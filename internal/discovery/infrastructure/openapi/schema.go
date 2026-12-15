package openapi

import (
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func itoa(i int) string { return strconv.Itoa(i) }

// maxSchemaDepth acota la recursión de conversión por debajo de shared.MaxSchemaDepth,
// de modo que el IR generado siempre supere Validate().
const maxSchemaDepth = 32

// specCtx es el estado compartido de una pasada de Parse: documento, formato,
// resolvedor de $ref y acumulador de diagnósticos no bloqueantes.
type specCtx struct {
	doc             map[string]any
	format          shared.SpecFormat
	resolver        *refResolver
	warnings        shared.Diagnostics
	baseURLOverride string
}

func (c *specCtx) warn(code, path, format string, args ...any) {
	c.warnings = append(c.warnings, shared.NewWarning(code, path, format, args...))
}

func anyNode() shared.SchemaNode { return shared.SchemaNode{Type: shared.TypeAny} }

// schema convierte un subschema OpenAPI/Swagger a SchemaNode.
//
// Soporta `$ref` local, allOf, oneOf/anyOf (incluido el patrón nullable),
// `type: ["x","null"]` de OpenAPI 3.1 y las restricciones de longitud y rango. Todo nodo
// devuelto satisface las reglas de shared/domain/validate.go.
func (c *specCtx) schema(raw any, depth int, where string) shared.SchemaNode {
	if raw == nil {
		return anyNode()
	}
	if depth > maxSchemaDepth {
		c.warn(shared.CodeUnsupportedType, where, "subschema anidado más allá de %d niveles: degradado a any", maxSchemaDepth)
		return anyNode()
	}

	node, ok := asMap(raw)
	if !ok {
		// JSON Schema booleano (OpenAPI 3.1): true acepta todo, false nada.
		if b, isBool := raw.(bool); isBool && b {
			return anyNode()
		}
		c.warn(shared.CodeUnsupportedType, where, "subschema no objeto (%s): degradado a any", kindOfValue(raw))
		return anyNode()
	}

	if ref := stringAt(node, "$ref"); ref != "" {
		return c.refSchema(ref, node, depth, where)
	}
	if allOf := sliceAt(node, "allOf"); len(allOf) > 0 {
		acc := shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}}
		for i, member := range allOf {
			mergeSchema(&acc, c.schema(member, depth+1, where+"/allOf/"+itoa(i)))
		}
		mergeSchema(&acc, c.own(node, depth+1, where))
		normalizeSchema(&acc)
		return acc
	}
	if anyOf := sliceAt(node, "anyOf"); len(anyOf) > 0 {
		return c.variantSchema(node, anyOf, depth, where, "anyOf")
	}
	if one := sliceAt(node, "oneOf"); len(one) > 0 {
		return c.variantSchema(node, one, depth, where, "oneOf")
	}
	return c.own(node, depth, where)
}

// refSchema resuelve un $ref local, corta ciclos y permite las claves hermanas
// que OpenAPI 3.1 sí respeta (description, nullable).
func (c *specCtx) refSchema(ref string, node map[string]any, depth int, where string) shared.SchemaNode {
	if !isLocalRef(ref) {
		c.warn(shared.CodeUnresolvedRef, where, "$ref externo %q no resuelto (solo se soportan punteros locales): degradado a any", ref)
		return anyNode()
	}
	if !c.resolver.push(ref) {
		c.warn(shared.CodeRefCycle, where, "$ref %q en ciclo (%s): degradado a any", ref, c.resolver.path())
		return anyNode()
	}
	target, found := c.resolver.lookup(ref)
	if !found {
		c.resolver.pop(ref)
		c.warn(shared.CodeUnresolvedRef, where, "$ref %q no existe en el documento: degradado a any", ref)
		return anyNode()
	}
	out := c.schema(target, depth+1, where)
	c.resolver.pop(ref)

	if d := strings.TrimSpace(stringAt(node, "description")); d != "" {
		out.Description = d
	}
	if boolAt(node, "nullable") {
		out.Nullable = true
	}
	return out
}

// variantSchema colapsa oneOf/anyOf. Un solo miembro no-null se usa como tipo
// (patrón nullable); varias alternativas se degradan a any.
func (c *specCtx) variantSchema(node map[string]any, members []any, depth int, where, keyword string) shared.SchemaNode {
	var (
		nonNull  []shared.SchemaNode
		nullable bool
	)
	for i, member := range members {
		converted := c.schema(member, depth+1, where+"/"+keyword+"/"+itoa(i))
		if isNullOnly(member) {
			nullable = true
			continue
		}
		nonNull = append(nonNull, converted)
	}

	own := c.own(node, depth+1, where)
	if len(nonNull) == 1 {
		out := nonNull[0]
		out.Nullable = out.Nullable || nullable
		mergeSchema(&out, own)
		normalizeSchema(&out)
		return out
	}
	if len(nonNull) == 0 {
		return own
	}
	c.warn(shared.CodeUnsupportedType, where,
		"%s con %d alternativas no reducibles: degradado a any (el MCP aceptará cualquier forma)", keyword, len(nonNull))
	out := anyNode()
	out.Nullable = nullable
	mergeSchema(&out, own)
	normalizeSchema(&out)
	return out
}

func isNullOnly(raw any) bool {
	m, ok := asMap(raw)
	if !ok {
		return false
	}
	types := typeList(m)
	if boolAt(m, "nullable") && len(types) == 0 {
		return true
	}
	return len(types) == 1 && types[0] == "null"
}

// own aplica el nodo sin combinadores: tipo, propiedades, items y restricciones.
func (c *specCtx) own(node map[string]any, depth int, where string) shared.SchemaNode {
	out := shared.SchemaNode{Type: shared.TypeAny}

	types := typeList(node)
	nullable := boolAt(node, "nullable")
	switch len(types) {
	case 0:
		// sin type: se infiere de la estructura
	case 1:
		if types[0] == "null" {
			nullable = true
			types = nil
		}
	default:
		kept := make([]string, 0, len(types))
		for _, t := range types {
			if t == "null" {
				nullable = true
				continue
			}
			kept = append(kept, t)
		}
		if len(kept) > 1 {
			c.warn(shared.CodeUnsupportedType, where+"/type",
				"type %v con varios tipos no soportado: degradado a any", types)
			kept = nil
		}
		types = kept
	}

	_, hasProps := asMap(node["properties"])
	_, hasRequired := node["required"]
	_, hasItems := node["items"]
	_, hasAddProps := node["additionalProperties"]

	declared := ""
	if len(types) == 1 {
		declared = types[0]
	}

	switch declared {
	case "":
		switch {
		case hasProps || hasRequired:
			out.Type = shared.TypeObject
		case hasItems:
			out.Type = shared.TypeArray
		case hasAddProps:
			out.Type = shared.TypeObject
		default:
			out.Type = c.inferFromEnumOrAny(node, where)
		}
	case "string", "number", "integer", "boolean":
		out.Type = shared.SchemaType(declared)
	case "object":
		out.Type = shared.TypeObject
	case "array":
		out.Type = shared.TypeArray
	default:
		c.warn(shared.CodeUnsupportedType, where+"/type", "tipo %q desconocido: degradado a any", declared)
		out.Type = c.inferFromEnumOrAny(node, where)
	}

	out.Description = strings.TrimSpace(stringAt(node, "description"))
	out.Nullable = nullable

	if out.Type == shared.TypeString || out.Type == shared.TypeNumber || out.Type == shared.TypeInteger {
		if f := stringAt(node, "format"); f != "" {
			out.Format = f
		}
	}
	if out.Type == shared.TypeArray {
		if items, ok := node["items"]; ok {
			converted := c.schema(items, depth+1, where+"/items")
			out.Items = &converted
		} else {
			free := anyNode()
			out.Items = &free
		}
	}
	if out.Type == shared.TypeObject {
		c.objectKeys(node, depth, where, &out)
	}

	out.Enum = c.enumValues(node, out.Type, where)
	out.Default = c.defaultValue(node, out.Type, out.Enum, where)
	c.numericBounds(node, &out, where)
	c.stringLengths(node, &out, where)
	normalizeSchema(&out)
	return out
}

func (c *specCtx) inferFromEnumOrAny(node map[string]any, where string) shared.SchemaType {
	if list := sliceAt(node, "enum"); len(list) > 0 {
		if t, ok := homogeneousType(list); ok {
			return t
		}
		c.warn(shared.CodeUnsupportedType, where+"/enum", "enum con valores heterogéneos: degradado a any")
	}
	return shared.TypeAny
}

// objectKeys rellena properties/required/additionalProperties.
func (c *specCtx) objectKeys(node map[string]any, depth int, where string, out *shared.SchemaNode) {
	if props, ok := asMap(node["properties"]); ok {
		converted := make(map[string]*shared.SchemaNode, len(props))
		for name, raw := range props {
			key := strings.TrimSpace(name)
			if key == "" {
				c.warn(shared.CodeInvalidSchema, where+"/properties", "propiedad con nombre vacío: descartada")
				continue
			}
			child := c.schema(raw, depth+1, where+"/properties/"+key)
			converted[key] = &child
		}
		out.Properties = converted
	}
	if req := stringSliceAt(node, "required"); len(req) > 0 && out.Properties != nil {
		seen := map[string]bool{}
		for _, name := range req {
			key := strings.TrimSpace(name)
			if _, ok := out.Properties[key]; !ok || seen[key] {
				continue
			}
			seen[key] = true
			out.Required = append(out.Required, key)
		}
	}
	switch ap := node["additionalProperties"].(type) {
	case bool:
		out.AdditionalProperties = &ap
	case map[string]any:
		yes := true
		out.AdditionalProperties = &yes
	}
}

// enumValues filtra los valores incompatibles con el tipo final (regla de Validate()).
func (c *specCtx) enumValues(node map[string]any, t shared.SchemaType, where string) []any {
	raw := sliceAt(node, "enum")
	if len(raw) == 0 {
		return nil
	}
	if t == shared.TypeAny || t == shared.TypeObject || t == shared.TypeArray {
		c.warn(shared.CodeUnsupportedType, where+"/enum", "enum sobre type %q ignorado", t)
		return nil
	}
	var (
		kept    []any
		dropped int
	)
	for _, v := range raw {
		if enumMatches(t, v) {
			kept = append(kept, normalizeEnumValue(t, v))
			continue
		}
		dropped++
	}
	if dropped > 0 {
		c.warn(shared.CodeUnsupportedType, where+"/enum",
			"%d valor(es) de enum incompatibles con type %q: descartados", dropped, t)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func (c *specCtx) defaultValue(node map[string]any, t shared.SchemaType, enum []any, where string) any {
	v, ok := node["default"]
	if !ok || v == nil {
		return nil
	}
	if len(enum) > 0 {
		for _, e := range enum {
			if equalScalar(e, v) {
				return v
			}
		}
		c.warn(shared.CodeInvalidValue, where+"/default", "default %v no pertenece al enum: descartado", v)
		return nil
	}
	if t == shared.TypeAny {
		return v
	}
	if enumMatches(t, v) {
		return normalizeEnumValue(t, v)
	}
	c.warn(shared.CodeInvalidValue, where+"/default", "default %v incompatible con type %q: descartado", v, t)
	return nil
}

// numericBounds normaliza minimum/maximum y los formatos exclusive de 3.0 y 3.1.
func (c *specCtx) numericBounds(node map[string]any, out *shared.SchemaNode, where string) {
	if out.Type != shared.TypeNumber && out.Type != shared.TypeInteger {
		return
	}
	isInt := out.Type == shared.TypeInteger

	min, hasMin := floatAt(node, "minimum")
	max, hasMax := floatAt(node, "maximum")

	if exMin, ok := node["exclusiveMinimum"]; ok {
		if b, isBool := exMin.(bool); isBool && b && hasMin {
			if isInt {
				min++
			} else {
				c.warn(shared.CodeUnsupportedType, where+"/exclusiveMinimum",
					"exclusiveMinimum no representable en type number: se aplica como inclusive")
			}
		} else if f, isNum := toFloat(exMin); isNum {
			if hasMin {
				min = max2(min, f)
			} else {
				min = f
			}
			if isInt {
				min++
			} else {
				c.warn(shared.CodeUnsupportedType, where+"/exclusiveMinimum",
					"exclusiveMinimum %v aplicado como minimum inclusivo", f)
			}
			hasMin = true
		}
	}
	if exMax, ok := node["exclusiveMaximum"]; ok {
		if b, isBool := exMax.(bool); isBool && b && hasMax {
			if isInt {
				max--
			} else {
				c.warn(shared.CodeUnsupportedType, where+"/exclusiveMaximum",
					"exclusiveMaximum no representable en type number: se aplica como inclusive")
			}
		} else if f, isNum := toFloat(exMax); isNum {
			if hasMax {
				max = min2(max, f)
			} else {
				max = f
			}
			if isInt {
				max--
			} else {
				c.warn(shared.CodeUnsupportedType, where+"/exclusiveMaximum",
					"exclusiveMaximum %v aplicado como maximum inclusivo", f)
			}
			hasMax = true
		}
	}

	if hasMin {
		if isInt {
			min = float64(int64(min))
		}
		out.Minimum = ptr(min)
	}
	if hasMax {
		if isInt {
			max = float64(int64(max))
		}
		out.Maximum = ptr(max)
	}
	if out.Minimum != nil && out.Maximum != nil && *out.Minimum > *out.Maximum {
		c.warn(shared.CodeInvalidValue, where, "minimum %v > maximum %v en la spec: se descarta maximum", *out.Minimum, *out.Maximum)
		out.Maximum = nil
	}
}

func (c *specCtx) stringLengths(node map[string]any, out *shared.SchemaNode, where string) {
	if out.Type != shared.TypeString {
		return
	}
	if n, ok := intAt(node, "minLength"); ok {
		if n < 0 {
			n = 0
		}
		out.MinLength = ptr(n)
	}
	if n, ok := intAt(node, "maxLength"); ok {
		if n < 0 {
			n = 0
		}
		out.MaxLength = ptr(n)
	}
	if out.MinLength != nil && out.MaxLength != nil && *out.MinLength > *out.MaxLength {
		c.warn(shared.CodeInvalidValue, where, "minLength %d > maxLength %d en la spec: se descarta maxLength", *out.MinLength, *out.MaxLength)
		out.MaxLength = nil
	}
}

// normalizeSchema borra campos que Validate() rechazaría para el tipo final.
func normalizeSchema(s *shared.SchemaNode) {
	switch s.Type {
	case shared.TypeObject:
		if len(s.Properties) == 0 {
			s.Properties = nil
		}
	case shared.TypeArray:
		if s.Items == nil {
			free := anyNode()
			s.Items = &free
		}
		s.Properties = nil
		s.Required = nil
		s.AdditionalProperties = nil
	default:
		s.Items = nil
		s.Properties = nil
		s.Required = nil
		s.AdditionalProperties = nil
		if s.Type != shared.TypeString {
			s.MinLength, s.MaxLength = nil, nil
		}
		if s.Type != shared.TypeNumber && s.Type != shared.TypeInteger {
			s.Minimum, s.Maximum = nil, nil
			if s.Type != shared.TypeAny {
				s.Format = ""
			}
		}
		if s.Type == shared.TypeBoolean {
			s.Format = ""
		}
	}
}

// mergeSchema incorpora src sobre dst (src gana en escalares; propiedades y
// required se unen).
func mergeSchema(dst *shared.SchemaNode, src shared.SchemaNode) {
	if src.Type != shared.TypeAny || dst.Type == shared.TypeAny {
		if src.Type != "" {
			dst.Type = src.Type
		}
	}
	if src.Description != "" {
		dst.Description = src.Description
	}
	if src.Format != "" {
		dst.Format = src.Format
	}
	if src.Nullable {
		dst.Nullable = true
	}
	if len(src.Enum) > 0 {
		dst.Enum = src.Enum
	}
	if src.Default != nil {
		dst.Default = src.Default
	}
	if src.Items != nil {
		dst.Items = src.Items
	}
	if src.MinLength != nil {
		dst.MinLength = src.MinLength
	}
	if src.MaxLength != nil {
		dst.MaxLength = src.MaxLength
	}
	if src.Minimum != nil {
		dst.Minimum = src.Minimum
	}
	if src.Maximum != nil {
		dst.Maximum = src.Maximum
	}
	if src.AdditionalProperties != nil {
		dst.AdditionalProperties = src.AdditionalProperties
	}
	if len(src.Properties) > 0 {
		if dst.Properties == nil || dst.Type == shared.TypeObject {
			merged := make(map[string]*shared.SchemaNode, len(dst.Properties)+len(src.Properties))
			for k, v := range dst.Properties {
				merged[k] = v
			}
			for k, v := range src.Properties {
				merged[k] = v
			}
			dst.Properties = merged
		}
	}
	if len(src.Required) > 0 {
		seen := map[string]bool{}
		for _, r := range dst.Required {
			seen[r] = true
		}
		for _, r := range src.Required {
			if !seen[r] {
				seen[r] = true
				dst.Required = append(dst.Required, r)
			}
		}
	}
}

// typeList lee `type` como lista, tolerando el array de OpenAPI 3.1.
func typeList(node map[string]any) []string {
	raw, ok := node["type"]
	if !ok {
		return nil
	}
	if list, isList := asSlice(raw); isList {
		out := make([]string, 0, len(list))
		for _, v := range list {
			if t := scalarString(v); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	if t := scalarString(raw); t != "" {
		return []string{t}
	}
	return nil
}

func homogeneousType(values []any) (shared.SchemaType, bool) {
	var got shared.SchemaType
	for _, v := range values {
		var t shared.SchemaType
		switch v.(type) {
		case string:
			t = shared.TypeString
		case bool:
			t = shared.TypeBoolean
		default:
			f, ok := toFloat(v)
			if !ok {
				return "", false
			}
			t = shared.TypeNumber
			if f == float64(int64(f)) {
				t = shared.TypeInteger
			}
		}
		if got == "" {
			got = t
			continue
		}
		if got != t {
			if got == shared.TypeInteger && t == shared.TypeNumber {
				got = shared.TypeNumber
				continue
			}
			if got == shared.TypeNumber && t == shared.TypeInteger {
				continue
			}
			return "", false
		}
	}
	return got, got != ""
}

// enumMatches replica la regla de compatibilidad de shared/domain/validate.go.
func enumMatches(t shared.SchemaType, v any) bool {
	switch t {
	case shared.TypeString:
		_, ok := v.(string)
		return ok
	case shared.TypeBoolean:
		_, ok := v.(bool)
		return ok
	case shared.TypeInteger, shared.TypeNumber, shared.TypeAny:
		f, ok := toFloat(v)
		if !ok {
			return false
		}
		return t != shared.TypeInteger || f == float64(int64(f))
	default:
		return false
	}
}

func normalizeEnumValue(t shared.SchemaType, v any) any {
	if t == shared.TypeInteger {
		if f, ok := toFloat(v); ok {
			return int(f)
		}
	}
	return v
}

func equalScalar(a, b any) bool {
	if sa, ok := a.(string); ok {
		sb, ok2 := b.(string)
		return ok2 && sa == sb
	}
	if ba, ok := a.(bool); ok {
		bb, ok2 := b.(bool)
		return ok2 && ba == bb
	}
	fa, oka := toFloat(a)
	fb, okb := toFloat(b)
	return oka && okb && fa == fb
}

func ptr[T any](v T) *T { return &v }

func max2(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func min2(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
