package openapi

import (
	"strings"
	"unicode"
)

// splitWords separa un identificador en palabras minúsculas: acepta camelCase,
// PascalCase, kebab-case, snake_case, rutas y espacios.
func splitWords(s string) []string {
	rs := []rune(strings.TrimSpace(s))
	var (
		out []string
		cur []rune
	)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}

	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r):
			prevLowerOrDigit := i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsDigit(rs[i-1]))
			startOfAcronym := i+1 < len(rs) && unicode.IsLower(rs[i+1])
			if prevLowerOrDigit || (startOfAcronym && i > 0) {
				flush()
			}
			cur = append(cur, unicode.ToLower(r))
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

func snakeCase(s string) string { return strings.Join(splitWords(s), "_") }

func kebabCase(s string) string { return strings.Join(splitWords(s), "-") }

// screamingSnake normaliza un nombre a SCREAMING_SNAKE_CASE.
func screamingSnake(s string) string { return strings.ToUpper(snakeCase(s)) }

// ensureLeadingLetter añade un prefijo si el identificador arranca en dígito.
func ensureLeadingLetter(s, prefix string) string {
	if s == "" {
		return prefix
	}
	if r := rune(s[0]); unicode.IsDigit(r) {
		return prefix + "_" + s
	}
	return s
}

// truncate recorta a max caracteres sin dejar separadores colgando.
func truncate(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := s[:max]
	if idx := strings.LastIndexAny(cut, "_-/ "); idx > max/2 {
		cut = cut[:idx]
	}
	return strings.TrimRight(cut, "_-/ .,")
}

// oneLine colapsa saltos de línea y espacios de una descripción de spec.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// firstSentence condensa un texto de spec en una frase de como mucho max runes,
// priorizando la primera línea y terminada siempre en punto.
func firstSentence(s string, max int) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	text := s
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		if head := strings.TrimSpace(text[:i]); head != "" {
			text = head
		}
	}
	text = oneLine(text)
	if i := strings.Index(text, ". "); i >= 0 {
		text = text[:i+1]
	}
	if runes := []rune(text); max > 0 && len(runes) > max {
		text = strings.TrimRight(string(runes[:max]), " ,.;:-") + "…"
	}
	if !strings.HasSuffix(text, ".") && !strings.HasSuffix(text, "…") {
		text += "."
	}
	return text
}

// safeID normaliza un id de esquema de auth: sin espacios y no vacío.
func safeID(s, fallback string) string {
	id := strings.NewReplacer(" ", "-", "\t", "-", "\n", "-").Replace(strings.TrimSpace(s))
	if id == "" {
		return fallback
	}
	return id
}
