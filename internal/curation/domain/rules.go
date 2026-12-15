package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// MaxToolNameLength es la longitud máxima permitida para el nombre de una tool.
const MaxToolNameLength = 64

// NormalizeAPIName convierte raw en un slug kebab-case válido para api.name.
// Si no queda nada utilizable devuelve "api-mcp".
func NormalizeAPIName(raw string) string {
	if s := normalizeKebab(raw); shared.APINamePattern.MatchString(s) {
		return s
	}
	return "api-mcp"
}

// NormalizeGroup convierte raw en un grupo kebab-case válido. Si raw no es
// válido, usa el primer segmento de path que no sea un parámetro; si tampoco
// existe, devuelve "default".
func NormalizeGroup(raw string, path string) string {
	if !strings.ContainsAny(raw, "{}") {
		if s := normalizeKebab(raw); shared.GroupPattern.MatchString(s) {
			return s
		}
	}
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.ContainsAny(seg, "{}") {
			continue
		}
		if s := normalizeKebab(seg); shared.GroupPattern.MatchString(s) {
			return s
		}
	}
	return "default"
}

// NormalizeToolName convierte raw (o, si está vacío, method + path) en un
// nombre snake_case válido para ToolSpec.name. Los nombres que empiezan por
// dígito reciben el prefijo "op_". Si supera 64 caracteres se trunca a un
// prefijo de 55 + "_" + 8 hex deterministas de SHA-256, marcando truncated.
func NormalizeToolName(raw string, method shared.HTTPMethod, path string) (name string, truncated bool) {
	name = toSnake(raw)
	if name == "" {
		name = snakeFromPath(method, path)
	}
	if name == "" {
		name = "op"
	}
	if name[0] >= '0' && name[0] <= '9' {
		name = "op_" + name
	}
	if !shared.ToolNamePattern.MatchString(name) {
		name = sanitizeToolName(name)
		if name == "" {
			name = "op"
		}
		if name[0] >= '0' && name[0] <= '9' {
			name = "op_" + name
		}
	}
	if len(name) > MaxToolNameLength {
		name = truncateToolName(name)
		truncated = true
	}
	return name, truncated
}

// DisambiguateName devuelve un nombre libre a partir de baseName. Si no hay
// colisión, registra baseName en used y devuelve (baseName, false). Si la hay,
// prueba primero con el prefijo del grupo y después sufijos _2, _3, ...,
// respetando siempre el límite de 64 caracteres. Registra el nombre final en
// used y marca collided=true.
func DisambiguateName(baseName, group string, used map[string]bool) (finalName string, collided bool) {
	if used == nil {
		used = map[string]bool{}
	}
	baseName = fitName(baseName, 0)
	if !used[baseName] {
		used[baseName] = true
		return baseName, false
	}

	collided = true
	if prefix := toSnake(group); prefix != "" {
		candidate := fitName(prefix+"_"+baseName, 0)
		if !used[candidate] {
			used[candidate] = true
			return candidate, true
		}
	}
	for n := 2; ; n++ {
		candidate := fitName(baseName, n)
		if !used[candidate] {
			used[candidate] = true
			return candidate, true
		}
	}
}

// InferAnnotations deriva los hints MCP a partir del método HTTP.
func InferAnnotations(method shared.HTTPMethod) shared.ToolAnnotations {
	switch method {
	case shared.MethodGet, shared.MethodHead, shared.MethodOptions:
		return shared.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: false,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	case shared.MethodPost:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  false,
			OpenWorldHint:   true,
		}
	case shared.MethodPut:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	case shared.MethodPatch:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: false,
			IdempotentHint:  false,
			OpenWorldHint:   true,
		}
	case shared.MethodDelete:
		return shared.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: true,
			IdempotentHint:  true,
			OpenWorldHint:   true,
		}
	default:
		return shared.ToolAnnotations{OpenWorldHint: true}
	}
}

// EnsureDescription conserva la descripción existente (incluida la curada) y,
// si está vacía, sintetiza "METHOD /path — Executes <name>" con origen
// DescriptionSynthesized.
func EnsureDescription(t *shared.ToolSpec) {
	if t == nil {
		return
	}
	if strings.TrimSpace(t.Description) != "" {
		return
	}
	t.Description = fmt.Sprintf("%s %s — Executes %s", t.HTTP.Method, t.HTTP.Path, t.Name)
	t.DescriptionSource = shared.DescriptionSynthesized
}

// SynthesizeInstructions genera instrucciones deterministas y concisas para el
// servidor MCP a partir del IR ya curado.
func SynthesizeInstructions(ir *shared.IR) string {
	if ir == nil {
		return ""
	}
	var lines []string

	title := strings.TrimSpace(ir.API.Title)
	if title == "" {
		title = strings.TrimSpace(ir.API.Name)
	}
	header := fmt.Sprintf("El servidor MCP %q expone %d tools", title, len(ir.Tools))
	groups := ir.Groups()
	if len(groups) > 0 {
		parts := make([]string, 0, len(groups))
		for _, g := range groups {
			var names []string
			for _, t := range ir.ToolsByGroup(g) {
				names = append(names, t.Name)
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", g, strings.Join(names, ", ")))
		}
		header += fmt.Sprintf(" agrupadas en %d módulos: %s", len(groups), strings.Join(parts, "; "))
	}
	header += "."
	if desc := strings.TrimSpace(ir.API.Description); desc != "" {
		header += " " + desc
	}
	lines = append(lines, header)

	lines = append(lines, "Descubre primero las tools disponibles y prefiere operaciones de solo lectura (readOnlyHint: true) para obtener IDs y datos reales antes de invocar operaciones de escritura.")

	var envs []string
	seenEnv := map[string]bool{}
	for _, a := range ir.Auth {
		v := strings.TrimSpace(a.EnvVar)
		if v != "" && !seenEnv[v] {
			seenEnv[v] = true
			envs = append(envs, v)
		}
	}
	if len(envs) > 0 {
		lines = append(lines, fmt.Sprintf("Variables de entorno requeridas: %s.", strings.Join(envs, ", ")))
	}

	var destructive []string
	for _, t := range ir.Tools {
		if t.Annotations.DestructiveHint {
			destructive = append(destructive, t.Name)
		}
	}
	if len(destructive) > 0 {
		lines = append(lines, fmt.Sprintf("Pide confirmación al usuario antes de ejecutar tools destructivas (%s) — destructiveHint: true.", strings.Join(destructive, ", ")))
	}

	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func normalizeKebab(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func toSnake(raw string) string {
	runes := []rune(strings.TrimSpace(raw))
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r >= 'A' && r <= 'Z':
			if i > 0 {
				prev := runes[i-1]
				var next rune
				if i+1 < len(runes) {
					next = runes[i+1]
				}
				prevLowerOrDigit := (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9')
				acronymBoundary := prev >= 'A' && prev <= 'Z' && next >= 'a' && next <= 'z'
				if prevLowerOrDigit || acronymBoundary {
					b.WriteByte('_')
				}
			}
			b.WriteRune(r + ('a' - 'A'))
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return collapseUnderscores(b.String())
}

func collapseUnderscores(s string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range s {
		if r == '_' {
			if b.Len() == 0 || prevUnderscore {
				continue
			}
			prevUnderscore = true
			b.WriteRune(r)
			continue
		}
		prevUnderscore = false
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), "_")
}

func snakeFromPath(method shared.HTTPMethod, path string) string {
	var parts []string
	if m := toSnake(string(method)); m != "" {
		parts = append(parts, m)
	}
	for _, seg := range strings.Split(path, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") && len(seg) > 2 {
			inner := toSnake(seg[1 : len(seg)-1])
			if inner != "" {
				parts = append(parts, "by", inner)
			}
			continue
		}
		if s := toSnake(seg); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "_")
}

func sanitizeToolName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := collapseUnderscores(b.String())
	// Debe empezar por letra o por dígito (que luego se prefija con op_).
	for s != "" && s[0] == '_' {
		s = s[1:]
	}
	return s
}

func truncateToolName(name string) string {
	sum := sha256.Sum256([]byte(name))
	suffix := hex.EncodeToString(sum[:])[:8]
	prefixLen := MaxToolNameLength - len(suffix) - 1
	return name[:prefixLen] + "_" + suffix
}

// fitName devuelve base (si suffixN == 0) o base_N ajustado a 64 caracteres.
func fitName(base string, suffixN int) string {
	name := base
	if suffixN > 0 {
		name = base + "_" + strconv.Itoa(suffixN)
	}
	if len(name) > MaxToolNameLength {
		name = truncateToolName(name)
	}
	return name
}
