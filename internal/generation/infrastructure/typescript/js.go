package typescript

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// identPattern es el subconjunto ASCII de identificadores JS que no requieren escapado.
var identPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// reservedWords son palabras reservadas de JavaScript/TypeScript (modo estricto de módulos ES)
// que no pueden usarse como identificadores de enlace (variables, parámetros, clases...).
var reservedWords = map[string]bool{
	"await": true, "break": true, "case": true, "catch": true, "class": true, "const": true,
	"continue": true, "debugger": true, "default": true, "delete": true, "do": true, "else": true,
	"enum": true, "export": true, "extends": true, "false": true, "finally": true, "for": true,
	"function": true, "if": true, "import": true, "in": true, "instanceof": true, "new": true,
	"null": true, "return": true, "super": true, "switch": true, "this": true, "throw": true,
	"true": true, "try": true, "typeof": true, "var": true, "void": true, "while": true, "with": true,
	"yield": true, "let": true, "static": true, "implements": true, "interface": true, "package": true,
	"private": true, "protected": true, "public": true, "arguments": true, "eval": true,
}

// JSString devuelve un literal de cadena JS entre comillas simples, escapando todo lo necesario
// (barras, comillas, saltos de línea, separadores Unicode de línea y caracteres de control).
func JSString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\u2028':
			b.WriteString(`\u2028`)
		case '\u2029':
			b.WriteString(`\u2029`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// TemplateLiteralText escapa texto literal para incluirlo dentro de una plantilla `...` de JS.
func TemplateLiteralText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "`", "\\`", "${", `\${`)
	return r.Replace(s)
}

// IsIdentifier indica si s puede usarse tal cual como identificador o clave de objeto literal.
func IsIdentifier(s string) bool { return identPattern.MatchString(s) }

// IsReservedWord indica si s es una palabra reservada JS/TS.
func IsReservedWord(s string) bool { return reservedWords[s] }

// PropKey devuelve la clave de un objeto literal: identificador desnudo si es válido, o string entre comillas.
func PropKey(name string) string {
	if IsIdentifier(name) {
		return name
	}
	return JSString(name)
}

// MemberAccess devuelve `base.name` si name es identificador, o `base['name']` en otro caso.
func MemberAccess(base, name string) string {
	if IsIdentifier(name) {
		return base + "." + name
	}
	return base + "[" + JSString(name) + "]"
}

// SafeIdentifier devuelve un identificador seguro para variables, clases y tipos generados:
// añade "_" si el nombre es una palabra reservada.
func SafeIdentifier(name string) string {
	if IsReservedWord(name) || !IsIdentifier(name) {
		return name + "_"
	}
	return name
}

// JSLiteral serializa un valor JSON-compatible (defaults, valores enum) como literal JS.
// Acepta nil, bool, string, json.Number, números Go, []any, []string y map[string]any.
// Las claves de objeto se emiten ordenadas para mantener el determinismo.
func JSLiteral(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "null", nil
	case bool:
		if x {
			return "true", nil
		}
		return "false", nil
	case string:
		return JSString(x), nil
	case json.Number:
		if _, err := x.Float64(); err != nil {
			return "", fmt.Errorf("número JSON inválido %q: %w", x.String(), err)
		}
		return x.String(), nil
	case float64:
		return formatFloat(x, 64)
	case float32:
		return formatFloat(float64(x), 32)
	case int:
		return strconv.FormatInt(int64(x), 10), nil
	case int32:
		return strconv.FormatInt(int64(x), 10), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case []string:
		items := make([]any, len(x))
		for i, s := range x {
			items[i] = s
		}
		return JSLiteral(items)
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			lit, err := JSLiteral(item)
			if err != nil {
				return "", err
			}
			parts[i] = lit
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			lit, err := JSLiteral(x[k])
			if err != nil {
				return "", err
			}
			parts[i] = JSString(k) + ": " + lit
		}
		if len(parts) == 0 {
			return "{}", nil
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	}
	return "", fmt.Errorf("valor %T no representable como literal JS", v)
}

func formatFloat(f float64, bits int) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("número no finito %v no representable en JS", f)
	}
	return strconv.FormatFloat(f, 'f', -1, bits), nil
}

// PascalCase convierte un slug de grupo (kebab o snake) en PascalCase: "user-profile" -> "UserProfile".
func PascalCase(slug string) string {
	var b strings.Builder
	for _, part := range splitSlug(slug) {
		b.WriteString(strings.ToUpper(part[:1]))
		b.WriteString(part[1:])
	}
	return b.String()
}

// CamelCase convierte un nombre de tool snake_case en camelCase: "find_pets_by_status" -> "findPetsByStatus".
func CamelCase(snake string) string {
	parts := splitSlug(snake)
	var b strings.Builder
	for i, part := range parts {
		if i == 0 {
			b.WriteString(part)
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]))
		b.WriteString(part[1:])
	}
	return b.String()
}

func splitSlug(s string) []string {
	raw := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' })
	out := raw[:0]
	for _, p := range raw {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// methodName devuelve el nombre del método del caso de uso / repositorio / tool MCP.
// Las palabras reservadas son válidas como nombres de método y de propiedad en JS/TS
// (p. ej. `this.repository.delete(input)`), así que no se renombran.
func methodName(toolName string) string {
	return CamelCase(toolName)
}

// schemaErr construye un error de generación con la ruta del schema afectado.
func schemaErr(path, format string, args ...any) error {
	return shared.NewErr(shared.KindGeneration, "generation.zod", "%s: %s", path, fmt.Sprintf(format, args...))
}
