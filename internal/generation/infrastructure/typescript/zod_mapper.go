package typescript

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// Mapeo SchemaNode (IR) -> expresión Zod v4 (zod "^4.6.7").
//
// Orden de modificadores de un nodo: base -> restricciones -> .nullable() -> .default(v)
// -> .optional() -> .describe(texto). El .optional() solo lo añade el objeto padre cuando
// la propiedad no figura en `required`.

const (
	zodIndentUnit = "  "
	// freeFormObject es la expresión para objetos sin propiedades declaradas (mapa libre).
	freeFormObject = "z.record(z.string(), z.unknown())"
)

// ZodExpression devuelve la expresión Zod de un nodo (en una sola línea salvo objetos con
// propiedades). optional=true añade .optional() antes de .describe().
func ZodExpression(s *shared.SchemaNode, optional bool) (string, error) {
	return zodExpr(s, optional, 0, "$")
}

// ZodInputSchema devuelve el inputSchema de una tool como `z.object({...})`.
// Siempre es z.object, incluso sin propiedades (`z.object({})`), porque el SDK MCP lo exige.
func ZodInputSchema(s *shared.SchemaNode) (string, error) {
	if s == nil {
		return "", schemaErr("$", "inputSchema nulo")
	}
	if s.Type != shared.TypeObject {
		return "", schemaErr("$", "inputSchema debe ser de tipo object (recibido %q)", s.Type)
	}
	return zodObject(s, 0, "$")
}

func zodExpr(s *shared.SchemaNode, optional bool, indent int, path string) (string, error) {
	if s == nil {
		return "", schemaErr(path, "schema nulo")
	}
	base, err := zodBase(s, indent, path)
	if err != nil {
		return "", err
	}
	if s.Nullable {
		base += ".nullable()"
	}
	if s.Default != nil {
		lit, err := JSLiteral(s.Default)
		if err != nil {
			return "", schemaErr(path, "default no representable: %v", err)
		}
		base += ".default(" + lit + ")"
	}
	if optional {
		base += ".optional()"
	}
	if s.Description != "" {
		base += ".describe(" + JSString(s.Description) + ")"
	}
	return base, nil
}

// zodBase compila el tipo y sus restricciones (sin nullable/default/optional/describe).
func zodBase(s *shared.SchemaNode, indent int, path string) (string, error) {
	if len(s.AnyOf) > 0 {
		if len(s.AnyOf) == 1 {
			return zodExpr(s.AnyOf[0], false, indent, path+".anyOf[0]")
		}
		exprs := make([]string, 0, len(s.AnyOf))
		for i, b := range s.AnyOf {
			expr, err := zodExpr(b, false, indent, fmt.Sprintf("%s.anyOf[%d]", path, i))
			if err != nil {
				return "", err
			}
			exprs = append(exprs, expr)
		}
		return "z.union([" + strings.Join(exprs, ", ") + "])", nil
	}

	if len(s.Enum) > 0 && s.Type != shared.TypeArray && s.Type != shared.TypeObject {
		return zodEnum(s, path)
	}

	switch s.Type {
	case shared.TypeString:
		return zodString(s), nil
	case shared.TypeInteger:
		return numberChain("z.number().int()", s, path)
	case shared.TypeNumber:
		return numberChain("z.number()", s, path)
	case shared.TypeBoolean:
		return "z.boolean()", nil
	case shared.TypeAny:
		return "z.unknown()", nil
	case shared.TypeArray:
		if s.Items == nil {
			return "", schemaErr(path, "type array sin items")
		}
		item, err := zodExpr(s.Items, false, indent, path+".items")
		if err != nil {
			return "", err
		}
		return "z.array(" + item + ")", nil
	case shared.TypeObject:
		if len(s.Properties) == 0 {
			return freeFormObject, nil
		}
		return zodObject(s, indent, path)
	}
	return "", schemaErr(path, "tipo %q no soportado", s.Type)
}

// zodObject emite z.object({...}) con claves ordenadas y una propiedad por línea.
func zodObject(s *shared.SchemaNode, indent int, path string) (string, error) {
	if len(s.Properties) == 0 {
		return "z.object({})", nil
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)

	inner := strings.Repeat(zodIndentUnit, indent+1)
	outer := strings.Repeat(zodIndentUnit, indent)

	var b strings.Builder
	b.WriteString("z.object({\n")
	for _, name := range names {
		prop := s.Properties[name]
		expr, err := zodExpr(prop, !s.IsRequired(name), indent+1, path+".properties."+name)
		if err != nil {
			return "", err
		}
		b.WriteString(inner)
		b.WriteString(PropKey(name))
		b.WriteString(": ")
		b.WriteString(expr)
		b.WriteString(",\n")
	}
	b.WriteString(outer)
	b.WriteString("})")
	return b.String(), nil
}

// zodEnum: string -> z.enum([...]); otros tipos -> z.literal / z.union de literales.
func zodEnum(s *shared.SchemaNode, path string) (string, error) {
	if s.Type == shared.TypeString {
		lits := make([]string, 0, len(s.Enum))
		for _, v := range s.Enum {
			str, ok := v.(string)
			if !ok {
				return "", schemaErr(path, "valor enum %v no es string", v)
			}
			lits = append(lits, JSString(str))
		}
		return "z.enum([" + strings.Join(lits, ", ") + "])", nil
	}

	lits := make([]string, 0, len(s.Enum))
	for _, v := range s.Enum {
		lit, err := literalOf(v)
		if err != nil {
			return "", schemaErr(path, "%v", err)
		}
		lits = append(lits, "z.literal("+lit+")")
	}
	if len(lits) == 1 {
		return lits[0], nil
	}
	return "z.union([" + strings.Join(lits, ", ") + "])", nil
}

// literalOf acepta únicamente primitivos (los únicos válidos en z.literal).
func literalOf(v any) (string, error) {
	switch v.(type) {
	case string, bool, float64, float32, int, int32, int64, nil:
		return JSLiteral(v)
	}
	if n, ok := v.(interface{ Float64() (float64, error) }); ok {
		if _, err := n.Float64(); err == nil {
			return JSLiteral(v)
		}
	}
	return "", fmt.Errorf("valor enum %v (%T) no es un literal primitivo", v, v)
}

func zodString(s *shared.SchemaNode) string {
	var base string
	switch s.Format {
	case "email":
		base = "z.email()"
	case "uuid":
		base = "z.uuid()"
	case "url", "uri":
		base = "z.url()"
	case "date-time":
		base = "z.iso.datetime()"
	case "date":
		base = "z.iso.date()"
	default:
		base = "z.string()"
	}
	return lengthChain(base, s)
}

func lengthChain(base string, s *shared.SchemaNode) string {
	if s.MinLength != nil {
		base += ".min(" + strconv.Itoa(*s.MinLength) + ")"
	}
	if s.MaxLength != nil {
		base += ".max(" + strconv.Itoa(*s.MaxLength) + ")"
	}
	return base
}

func numberChain(base string, s *shared.SchemaNode, path string) (string, error) {
	if s.Minimum != nil {
		lit, err := formatFloat(*s.Minimum, 64)
		if err != nil {
			return "", schemaErr(path, "minimum: %v", err)
		}
		base += ".min(" + lit + ")"
	}
	if s.Maximum != nil {
		lit, err := formatFloat(*s.Maximum, 64)
		if err != nil {
			return "", schemaErr(path, "maximum: %v", err)
		}
		base += ".max(" + lit + ")"
	}
	return base, nil
}
