// Package jscommon provides reusable pure-Go TypeScript/JavaScript lexing,
// project inspection, schema resolution (Zod, JSON Schema, TypeScript types),
// route normalization, and canonical IR v1.0 construction shared by JS/TS
// framework analyzers (Express, Fastify, Hono, and NestJS helpers).
package jscommon

import (
	"strconv"
	"strings"
)

// TokenKind identifies a JavaScript/TypeScript lexical token.
type TokenKind int

const (
	TokEOF TokenKind = iota
	TokIdent
	TokString
	TokTemplate
	TokNumber
	TokJSDoc
	TokAt
	TokLParen
	TokRParen
	TokLBrace
	TokRBrace
	TokLBracket
	TokRBracket
	TokLAngle
	TokRAngle
	TokColon
	TokSemi
	TokComma
	TokDot
	TokQuestion
	TokEquals
	TokPipe
	TokAmp
	TokSpread
	TokArrow
	TokSymbol
)

// Token is a lexical JS/TS token with byte offsets into the original source.
type Token struct {
	Kind  TokenKind
	Text  string
	File  string
	Line  int
	Start int
	End   int
}

// CallArg represents a single argument inside a parenthesized call expression.
type CallArg struct {
	StartTok int
	EndTok   int // exclusive
	Raw      string
	Line     int
}

// Lex tokenizes JS/TS source code into Tokens. Regular comments are discarded
// while JSDoc comments (/** ... */) are preserved as TokJSDoc tokens.
func Lex(file string, src []byte) []Token {
	var out []Token
	line := 1
	for i := 0; i < len(src); {
		c := src[i]
		if isSpace(c) {
			if c == '\n' {
				line++
			}
			i++
			continue
		}
		start, tokLine := i, line
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			jsdoc := i+2 < len(src) && src[i+2] == '*' && !(i+3 < len(src) && src[i+3] == '/')
			i += 2
			for i < len(src) {
				if src[i] == '\n' {
					line++
				}
				if src[i] == '*' && i+1 < len(src) && src[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			if jsdoc {
				out = append(out, Token{Kind: TokJSDoc, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
			}
			continue
		}
		if c == '\'' || c == '"' {
			i = scanQuoted(src, i, c)
			for _, b := range src[start:i] {
				if b == '\n' {
					line++
				}
			}
			out = append(out, Token{Kind: TokString, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
			continue
		}
		if c == '`' {
			i = scanTemplate(src, i)
			for _, b := range src[start:i] {
				if b == '\n' {
					line++
				}
			}
			out = append(out, Token{Kind: TokTemplate, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
			continue
		}
		if isIdentStart(c) {
			i++
			for i < len(src) && isIdentContinue(src[i]) {
				i++
			}
			out = append(out, Token{Kind: TokIdent, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
			continue
		}
		if c >= '0' && c <= '9' {
			i++
			for i < len(src) && (isIdentContinue(src[i]) || (src[i] == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9')) {
				i++
			}
			out = append(out, Token{Kind: TokNumber, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
			continue
		}
		kind, width := punctuation(src, i)
		i += width
		out = append(out, Token{Kind: kind, Text: string(src[start:i]), File: file, Line: tokLine, Start: start, End: i})
	}
	out = append(out, Token{Kind: TokEOF, File: file, Line: line, Start: len(src), End: len(src)})
	return out
}

func punctuation(src []byte, i int) (TokenKind, int) {
	if i+2 < len(src) && string(src[i:i+3]) == "..." {
		return TokSpread, 3
	}
	if i+1 < len(src) && string(src[i:i+2]) == "=>" {
		return TokArrow, 2
	}
	switch src[i] {
	case '@':
		return TokAt, 1
	case '(':
		return TokLParen, 1
	case ')':
		return TokRParen, 1
	case '{':
		return TokLBrace, 1
	case '}':
		return TokRBrace, 1
	case '[':
		return TokLBracket, 1
	case ']':
		return TokRBracket, 1
	case '<':
		return TokLAngle, 1
	case '>':
		return TokRAngle, 1
	case ':':
		return TokColon, 1
	case ';':
		return TokSemi, 1
	case ',':
		return TokComma, 1
	case '.':
		return TokDot, 1
	case '?':
		return TokQuestion, 1
	case '=':
		return TokEquals, 1
	case '|':
		return TokPipe, 1
	case '&':
		return TokAmp, 1
	default:
		return TokSymbol, 1
	}
}

func scanQuoted(src []byte, i int, quote byte) int {
	i++
	for i < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == quote {
			return i + 1
		}
		i++
	}
	return len(src)
}

func scanTemplate(src []byte, i int) int {
	i++
	for i < len(src) {
		switch src[i] {
		case '\\':
			i += 2
		case '`':
			return i + 1
		case '$':
			if i+1 < len(src) && src[i+1] == '{' {
				i = scanTemplateExpression(src, i+2)
			} else {
				i++
			}
		default:
			i++
		}
	}
	return len(src)
}

func scanTemplateExpression(src []byte, i int) int {
	depth := 1
	for i < len(src) && depth > 0 {
		switch src[i] {
		case '\'', '"':
			i = scanQuoted(src, i, src[i])
		case '`':
			i = scanTemplate(src, i)
		case '/':
			if i+1 < len(src) && src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
			} else if i+1 < len(src) && src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < len(src) {
					i += 2
				}
			} else {
				i++
			}
		case '{':
			depth++
			i++
		case '}':
			depth--
			i++
		default:
			i++
		}
	}
	return i
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' }
func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}
func isIdentContinue(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// MatchClose finds the index of the matching closing token for tokens[openIdx].
// Returns -1 if unbalanced.
func MatchClose(tokens []Token, openIdx int, open, close TokenKind) int {
	if openIdx < 0 || openIdx >= len(tokens) || tokens[openIdx].Kind != open {
		return -1
	}
	depth := 0
	for i := openIdx; i < len(tokens); i++ {
		if tokens[i].Kind == open {
			depth++
		} else if tokens[i].Kind == close {
			depth--
			if depth == 0 {
				return i
			}
		} else if tokens[i].Kind == TokEOF {
			return -1
		}
	}
	return -1
}

// FindToken returns the first index in [start, end) with the given TokenKind, or -1.
func FindToken(tokens []Token, start, end int, kind TokenKind) int {
	if start < 0 {
		start = 0
	}
	if end < 0 || end > len(tokens) {
		end = len(tokens)
	}
	for i := start; i < end && tokens[i].Kind != TokEOF; i++ {
		if tokens[i].Kind == kind {
			return i
		}
	}
	return -1
}

// SplitCallArgs splits the top-level comma-separated arguments of a call whose
// opening '(' is at lparenIdx. It returns the arguments and the matching ')'
// index (or -1 if unbalanced).
func SplitCallArgs(src []byte, tokens []Token, lparenIdx int) ([]CallArg, int) {
	closeIdx := MatchClose(tokens, lparenIdx, TokLParen, TokRParen)
	if closeIdx < 0 {
		return nil, -1
	}
	var args []CallArg
	argStart := lparenIdx + 1
	par, brace, brk := 0, 0, 0

	emit := func(endTok int) {
		for argStart < endTok && tokens[argStart].Kind == TokJSDoc {
			argStart++
		}
		for endTok > argStart && tokens[endTok-1].Kind == TokJSDoc {
			endTok--
		}
		if argStart >= endTok {
			return
		}
		raw := strings.TrimSpace(string(src[tokens[argStart].Start:tokens[endTok-1].End]))
		if raw == "" {
			return
		}
		args = append(args, CallArg{
			StartTok: argStart,
			EndTok:   endTok,
			Raw:      raw,
			Line:     tokens[argStart].Line,
		})
	}

	for i := lparenIdx + 1; i < closeIdx; i++ {
		switch tokens[i].Kind {
		case TokLParen:
			par++
		case TokRParen:
			if par > 0 {
				par--
			}
		case TokLBrace:
			brace++
		case TokRBrace:
			if brace > 0 {
				brace--
			}
		case TokLBracket:
			brk++
		case TokRBracket:
			if brk > 0 {
				brk--
			}
		case TokComma:
			if par == 0 && brace == 0 && brk == 0 {
				emit(i)
				argStart = i + 1
			}
		}
	}
	emit(closeIdx)
	return args, closeIdx
}

// PrecedingJSDoc returns the raw JSDoc comment immediately preceding stmtStart
// on an adjacent line (skipping optional export/async/const modifiers), if any.
func PrecedingJSDoc(tokens []Token, stmtStart int) string {
	for i := stmtStart - 1; i >= 0; i-- {
		k := tokens[i].Kind
		if k == TokJSDoc {
			if tokens[stmtStart].Line-tokens[i].Line <= 20 {
				return tokens[i].Text
			}
			return ""
		}
		if k == TokSemi || k == TokRBrace || k == TokRParen {
			return ""
		}
		if tokens[stmtStart].Line-tokens[i].Line > 3 {
			return ""
		}
	}
	return ""
}

// ParseStringLiteral decodes a quoted JS/TS string literal (including
// interpolation-free template literals).
func ParseStringLiteral(expr string) (string, bool) {
	s := strings.TrimSpace(expr)
	if len(s) < 2 {
		return "", false
	}
	if s[0] == '`' && s[len(s)-1] == '`' {
		inner := s[1 : len(s)-1]
		if strings.Contains(inner, "${") {
			return "", false
		}
		return inner, true
	}
	if (s[0] != '\'' && s[0] != '"') || s[len(s)-1] != s[0] {
		return "", false
	}
	if v, err := strconv.Unquote(s); err == nil {
		return v, true
	}
	var b strings.Builder
	for i := 1; i < len(s)-1; i++ {
		if s[i] == '\\' && i+1 < len(s)-1 {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
		} else {
			b.WriteByte(s[i])
		}
	}
	return b.String(), true
}

// ParseStringArray parses an array literal containing only string literals,
// optionally followed by `as const`.
func ParseStringArray(expr string) ([]string, bool) {
	s := strings.TrimSpace(expr)
	if k := strings.Index(s, " as "); k >= 0 {
		s = strings.TrimSpace(s[:k])
	}
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, false
	}
	body := strings.TrimSpace(s[1 : len(s)-1])
	if body == "" {
		return []string{}, true
	}
	parts := SplitTopLevel(body, ',')
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		v, ok := ParseStringLiteral(trimmed)
		if !ok {
			return nil, false
		}
		out = append(out, v)
	}
	return out, true
}

// ParseObjectLiteral returns top-level key/value expressions from a JS object
// literal. Supports quoted keys, shorthand properties (`{ foo }` -> `"foo":"foo"`),
// and ignores JS comments inside the literal.
func ParseObjectLiteral(expr string) map[string]string {
	s := strings.TrimSpace(StripJSComments(expr))
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return nil
	}
	out := map[string]string{}
	for _, part := range SplitTopLevel(s[1:len(s)-1], ',') {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "...") {
			continue
		}
		pair := SplitTopLevel(part, ':')
		if len(pair) == 1 {
			// Shorthand property: `{ body }`
			key := strings.TrimSpace(pair[0])
			if isSimpleIdent(key) {
				out[key] = key
			}
			continue
		}
		key := strings.TrimSpace(pair[0])
		if v, ok := ParseStringLiteral(key); ok {
			key = v
		}
		out[key] = strings.TrimSpace(strings.Join(pair[1:], ":"))
	}
	return out
}

func isSimpleIdent(s string) bool {
	if s == "" || !isIdentStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isIdentContinue(s[i]) {
			return false
		}
	}
	return true
}

// ParseNumberLiteral parses a numeric literal (int or float, optionally negative).
func ParseNumberLiteral(expr string) (float64, bool) {
	s := strings.TrimSpace(strings.ReplaceAll(expr, "_", ""))
	if s == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// ParseBoolLiteral parses "true" or "false".
func ParseBoolLiteral(expr string) (bool, bool) {
	switch strings.TrimSpace(expr) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

// CleanJSDoc strips comment framing and @tag lines from a JSDoc block.
func CleanJSDoc(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "/**")
	s = strings.TrimSuffix(s, "*/")
	lines := strings.Split(s, "\n")
	var out []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		if line == "" || strings.HasPrefix(line, "@") {
			continue
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// JSDocInfo holds parsed summary, description, deprecated flag, and @param descriptions.
type JSDocInfo struct {
	Summary     string
	Description string
	Deprecated  bool
	Params      map[string]string
}

// ParseJSDoc extracts description, summary (first line), @deprecated, and @param docs.
func ParseJSDoc(raw string) JSDocInfo {
	info := JSDocInfo{Params: map[string]string{}}
	s := strings.TrimSpace(raw)
	if s == "" {
		return info
	}
	s = strings.TrimPrefix(s, "/**")
	s = strings.TrimSuffix(s, "*/")
	lines := strings.Split(s, "\n")
	var descLines []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "@deprecated") {
			info.Deprecated = true
			continue
		}
		if strings.HasPrefix(line, "@summary") {
			if rest := strings.TrimSpace(strings.TrimPrefix(line, "@summary")); rest != "" {
				info.Summary = rest
			}
			continue
		}
		if strings.HasPrefix(line, "@description") {
			if rest := strings.TrimSpace(strings.TrimPrefix(line, "@description")); rest != "" {
				descLines = append(descLines, rest)
			}
			continue
		}
		if strings.HasPrefix(line, "@param") {
			rest := strings.TrimSpace(strings.TrimPrefix(line, "@param"))
			// Optional {type}
			if strings.HasPrefix(rest, "{") {
				if idx := strings.IndexByte(rest, '}'); idx >= 0 {
					rest = strings.TrimSpace(rest[idx+1:])
				}
			}
			fields := strings.Fields(rest)
			if len(fields) >= 2 {
				name := strings.Trim(fields[0], "[]")
				desc := strings.TrimSpace(strings.TrimPrefix(strings.Join(fields[1:], " "), "-"))
				if name != "" && desc != "" {
					info.Params[name] = desc
				}
			}
			continue
		}
		if strings.HasPrefix(line, "@") {
			continue
		}
		descLines = append(descLines, line)
	}
	info.Description = strings.TrimSpace(strings.Join(descLines, " "))
	if info.Summary == "" && len(descLines) > 0 {
		info.Summary = descLines[0]
	}
	return info
}

// SplitTopLevel splits expr on sep while ignoring nested delimiters and string literals.
func SplitTopLevel(expr string, sep byte) []string {
	var out []string
	start := 0
	par, br, brace, angle := 0, 0, 0, 0
	var quote byte
	escape := false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		if quote != 0 {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
			continue
		}
		switch c {
		case '(':
			par++
		case ')':
			par--
		case '[':
			br++
		case ']':
			br--
		case '{':
			brace++
		case '}':
			brace--
		case '<':
			angle++
		case '>':
			if !(i > 0 && expr[i-1] == '=') && angle > 0 {
				angle--
			}
		}
		if c == sep && par == 0 && br == 0 && brace == 0 && angle == 0 {
			out = append(out, strings.TrimSpace(expr[start:i]))
			start = i + 1
		}
	}
	out = append(out, strings.TrimSpace(expr[start:]))
	return out
}

// StripJSComments removes // and /* */ comments while preserving string literals.
func StripJSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	var quote byte
	escape := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if quote != 0 {
			b.WriteByte(c)
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				b.WriteByte('\n')
			}
			continue
		}
		if c == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// StripJSONC strips // comments, /* */ comments, and trailing commas from JSONC (tsconfig.json).
func StripJSONC(raw []byte) []byte {
	noComments := StripJSComments(string(raw))
	var out []byte
	var quote byte
	escape := false
	for i := 0; i < len(noComments); i++ {
		c := noComments[i]
		if quote != 0 {
			out = append(out, c)
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' {
			quote = c
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(noComments) && isSpace(noComments[j]) {
				j++
			}
			if j < len(noComments) && (noComments[j] == '}' || noComments[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}
