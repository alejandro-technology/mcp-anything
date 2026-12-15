// Package openapi implementa el puerto domain.SpecParser: traduce documentos
// OpenAPI 3.0/3.1 y Swagger 2.0 (JSON o YAML) al IR canónico de mcp-anything.
//
// Es determinista y offline: no usa red ni LLM. Cualquier IR producido supera
// shared.IR.Validate() sin errores.
package openapi

import (
	"encoding/json"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	"gopkg.in/yaml.v3"
)

// Decode normaliza un documento JSON o YAML a map[string]any.
//
// JSON se intenta primero (mayor fidelidad numérica y de claves duplicadas);
// si falla, se intenta YAML, que es superconjunto sintáctico de JSON.
// Un documento que no es un mapeo de nivel superior produce KindSpecInvalid.
func Decode(data []byte) (map[string]any, error) {
	const op = "openapi.decode"

	trimmed := strings.TrimSpace(stripBOM(string(data)))
	if trimmed == "" {
		return nil, shared.NewErr(shared.KindSpecInvalid, op, "documento vacío")
	}

	var doc map[string]any
	if err := json.Unmarshal([]byte(trimmed), &doc); err == nil {
		return doc, nil
	}
	if err := yaml.Unmarshal([]byte(trimmed), &doc); err == nil {
		return doc, nil
	}
	// Distinguir "no es un objeto" de "está mal formado" mejora el hint del error.
	var anything any
	if err := yaml.Unmarshal([]byte(trimmed), &anything); err != nil {
		return nil, shared.WrapErr(shared.KindSpecInvalid, op, err, "documento JSON/YAML mal formado")
	}
	return nil, shared.NewErr(shared.KindSpecInvalid, op,
		"el documento raíz debe ser un objeto OpenAPI/Swagger, obtenido %s", kindOfValue(anything))
}

func stripBOM(s string) string { return strings.TrimPrefix(s, "\ufeff") }

func kindOfValue(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case map[string]any:
		return "objeto"
	case []any:
		return "arreglo"
	case string:
		return "cadena"
	case bool:
		return "booleano"
	default:
		return "escalar"
	}
}

// ---------------------------------------------------------------------------
// Lectura tolerante de valores (JSON y YAML no coinciden en tipos numéricos)
// ---------------------------------------------------------------------------

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asSlice(v any) ([]any, bool) {
	s, ok := v.([]any)
	return s, ok
}

func mapAt(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, ok := asMap(m[key])
	if !ok {
		return nil
	}
	return v
}

func sliceAt(m map[string]any, key string) []any {
	if m == nil {
		return nil
	}
	v, ok := asSlice(m[key])
	if !ok {
		return nil
	}
	return v
}

// stringAt lee un valor escalar como texto, tolerando números YAML (p. ej.
// `swagger: 2.0` o `version: 1.0`).
func stringAt(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return scalarString(m[key])
}

func scalarString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return formatNumber(t)
	case float32:
		return formatNumber(float64(t))
	case int:
		return strconv.FormatInt(int64(t), 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

// formatNumber imprime un escalar numérico sin relleno: normalizeVersion se
// encarga de completar "2" -> "2.0" cuando hace falta.
func formatNumber(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func stringSliceAt(m map[string]any, key string) []string {
	raw := sliceAt(m, key)
	if raw == nil {
		if single := stringAt(m, key); single != "" {
			return []string{single}
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if s := scalarString(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func boolAt(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func intAt(m map[string]any, key string) (int, bool) {
	if m == nil {
		return 0, false
	}
	return toInt(m[key])
}

func floatAt(m map[string]any, key string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	return toFloat(m[key])
}

func toInt(v any) (int, bool) {
	f, ok := toFloat(v)
	if !ok {
		return 0, false
	}
	if f != float64(int64(f)) {
		return 0, false
	}
	return int(f), true
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case int:
		return float64(t), true
	case int32:
		return float64(t), true
	case int64:
		return float64(t), true
	case float32:
		return float64(t), true
	case float64:
		return t, true
	case json.Number:
		f, err := t.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}
