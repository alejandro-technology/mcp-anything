// Package spring implements a pure-Go static analyzer for Java / Spring Boot
// and Spring Web MVC projects.
package spring

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TokKind identifies a Java lexical token kind.
type TokKind int

const (
	TokEOF TokKind = iota
	TokIdent
	TokString
	TokNumber
	TokPunct
)

// Token represents a Java lexical token.
type Token struct {
	Kind TokKind
	Val  string
	Line int
}

// LexedFile holds the token stream and Javadoc summaries indexed by end line.
type LexedFile struct {
	Tokens   []Token
	Javadocs map[int]string
}

var javadocTagRe = regexp.MustCompile(`(?m)^\s*\*\s?`)
var javadocParamRe = regexp.MustCompile(`@[a-zA-Z]+.*`)
var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// Tokenize lexes Java source code into tokens and Javadoc summaries.
func Tokenize(src string) *LexedFile {
	var tokens []Token
	javadocs := map[int]string{}

	n := len(src)
	i := 0
	line := 1

	for i < n {
		b := src[i]

		if b == '\n' {
			line++
			i++
			continue
		}
		if b == ' ' || b == '\t' || b == '\r' {
			i++
			continue
		}

		// Comments
		if b == '/' && i+1 < n {
			if src[i+1] == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			if src[i+1] == '*' {
				isJavadoc := i+2 < n && src[i+2] == '*' && (i+3 >= n || src[i+3] != '/')
				i += 2
				if isJavadoc {
					i++
				}
				start := i
				for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
					if src[i] == '\n' {
						line++
					}
					i++
				}
				if isJavadoc {
					raw := src[start:i]
					if cleaned := cleanJavadoc(raw); cleaned != "" {
						javadocs[line] = cleaned
					}
				}
				if i+1 < n {
					i += 2
				} else {
					i = n
				}
				continue
			}
		}

		// Java 15+ text block """..."""
		if b == '"' && i+2 < n && src[i+1] == '"' && src[i+2] == '"' {
			tokLine := line
			i += 3
			start := i
			for i < n {
				if src[i] == '\n' {
					line++
				}
				if src[i] == '"' && i+2 < n && src[i+1] == '"' && src[i+2] == '"' {
					val := src[start:i]
					i += 3
					tokens = append(tokens, Token{Kind: TokString, Val: strings.TrimSpace(val), Line: tokLine})
					break
				}
				i++
			}
			continue
		}

		// Regular string literal "..."
		if b == '"' {
			tokLine := line
			i++
			var sb strings.Builder
			for i < n {
				ch := src[i]
				if ch == '\n' {
					line++
				}
				if ch == '\\' && i+1 < n {
					sb.WriteByte(unescapeChar(src[i+1]))
					i += 2
					continue
				}
				if ch == '"' {
					i++
					break
				}
				sb.WriteByte(ch)
				i++
			}
			tokens = append(tokens, Token{Kind: TokString, Val: sb.String(), Line: tokLine})
			continue
		}

		// Char literal '...'
		if b == '\'' {
			tokLine := line
			i++
			var sb strings.Builder
			for i < n {
				ch := src[i]
				if ch == '\n' {
					line++
				}
				if ch == '\\' && i+1 < n {
					sb.WriteByte(src[i+1])
					i += 2
					continue
				}
				if ch == '\'' {
					i++
					break
				}
				sb.WriteByte(ch)
				i++
			}
			tokens = append(tokens, Token{Kind: TokString, Val: sb.String(), Line: tokLine})
			continue
		}

		// Numbers
		if b >= '0' && b <= '9' {
			tokLine := line
			start := i
			for i < n {
				ch := src[i]
				if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '.' {
					if ch == '.' && i+1 < n && (src[i+1] < '0' || src[i+1] > '9') {
						break
					}
					i++
					continue
				}
				break
			}
			tokens = append(tokens, Token{Kind: TokNumber, Val: src[start:i], Line: tokLine})
			continue
		}

		// Identifiers
		r, sz := utf8.DecodeRuneInString(src[i:])
		if isIdentStart(r) {
			tokLine := line
			start := i
			i += sz
			for i < n {
				r2, sz2 := utf8.DecodeRuneInString(src[i:])
				if !isIdentPart(r2) {
					break
				}
				i += sz2
			}
			tokens = append(tokens, Token{Kind: TokIdent, Val: src[start:i], Line: tokLine})
			continue
		}

		// Multi-char punctuation
		if i+1 < n {
			two := src[i : i+2]
			switch two {
			case "->", "::", "==", "!=", "<=", ">=", "&&", "||":
				tokens = append(tokens, Token{Kind: TokPunct, Val: two, Line: line})
				i += 2
				continue
			}
		}

		tokens = append(tokens, Token{Kind: TokPunct, Val: string(b), Line: line})
		i++
	}

	tokens = append(tokens, Token{Kind: TokEOF, Line: line})
	return &LexedFile{Tokens: tokens, Javadocs: javadocs}
}

// SummaryBefore returns the Javadoc summary immediately preceding declLine (allowing annotations between).
func (lf *LexedFile) SummaryBefore(declLine int) string {
	if lf == nil || len(lf.Javadocs) == 0 {
		return ""
	}
	for delta := 1; delta <= 8; delta++ {
		if s, ok := lf.Javadocs[declLine-delta]; ok {
			return s
		}
	}
	return ""
}

func cleanJavadoc(raw string) string {
	s := javadocTagRe.ReplaceAllString(raw, "")
	if idx := strings.Index(s, "@"); idx >= 0 {
		// Keep text before @param/@return tags if any
		before := strings.TrimSpace(s[:idx])
		if before != "" {
			s = before
		} else {
			s = javadocParamRe.ReplaceAllString(s, "")
		}
	}
	s = htmlTagRe.ReplaceAllString(s, " ")
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func unescapeChar(b byte) byte {
	switch b {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	default:
		return b
	}
}

func isIdentStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func matchBalanced(tokens []Token, openIdx int, open, close string) int {
	depth := 0
	for i := openIdx; i < len(tokens); i++ {
		if tokens[i].Kind == TokPunct {
			if tokens[i].Val == open {
				depth++
			} else if tokens[i].Val == close {
				depth--
				if depth == 0 {
					return i
				}
			}
		}
	}
	return -1
}
