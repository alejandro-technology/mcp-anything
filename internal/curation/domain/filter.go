package domain

import (
	"regexp"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// FilterOptions agrupa los filtros y overrides aplicables durante la curación.
type FilterOptions struct {
	ReadOnly        bool
	Include         []string
	Exclude         []string
	BaseURLOverride string
	NameOverride    string
	TitleOverride   string
}

// ParsePatternList divide cada valor por comas, recorta espacios y descarta
// entradas vacías, preservando el orden.
func ParsePatternList(values []string) []string {
	out := []string{}
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			p := strings.TrimSpace(part)
			if p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// MatchesPattern indica si el patrón glob coincide con el path HTTP, el grupo
// o el nombre de la tool. `*` no cruza `/`; `**` sí.
func MatchesPattern(pattern string, tool shared.ToolSpec) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return false
	}
	re, err := globRegexp(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(tool.HTTP.Path) || re.MatchString(tool.Group) || re.MatchString(tool.Name)
}

func globRegexp(pattern string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	runes := []rune(pattern)
	for i := 0; i < len(runes); {
		switch runes[i] {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				b.WriteString(".*")
				i += 2
			} else {
				b.WriteString("[^/]*")
				i++
			}
		case '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(regexp.QuoteMeta(string(runes[i])))
			i++
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// FilterTools aplica --read-only, --include y --exclude. Exclude tiene
// precedencia sobre include. Preserva el orden original; nunca devuelve nil.
func FilterTools(tools []shared.ToolSpec, opts FilterOptions) []shared.ToolSpec {
	include := nonEmptyPatterns(opts.Include)
	exclude := nonEmptyPatterns(opts.Exclude)

	out := make([]shared.ToolSpec, 0, len(tools))
	for _, t := range tools {
		if opts.ReadOnly && !t.HTTP.Method.IsSafe() {
			continue
		}
		if len(include) > 0 && !matchesAny(include, t) {
			continue
		}
		if len(exclude) > 0 && matchesAny(exclude, t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func nonEmptyPatterns(patterns []string) []string {
	out := make([]string, 0, len(patterns))
	for _, p := range patterns {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func matchesAny(patterns []string, tool shared.ToolSpec) bool {
	for _, p := range patterns {
		if MatchesPattern(p, tool) {
			return true
		}
	}
	return false
}
