// Package aspnet implements a pure-Go static analyzer for C# / ASP.NET Core
// projects (Controllers and Minimal APIs).
package aspnet

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TokKind identifies a C# lexical token kind.
type TokKind int

const (
	TokEOF TokKind = iota
	TokIdent
	TokString
	TokNumber
	TokPunct
)

// Token represents a C# lexical token.
type Token struct {
	Kind TokKind
	Val  string
	Line int
}

// LexedFile holds the token stream and extracted XML doc summaries by line.
type LexedFile struct {
	Tokens       []Token
	XMLSummaries map[int]string // endLine of /// block -> cleaned summary text
}

var xmlTagRe = regexp.MustCompile(`<[^>]+>`)

// Tokenize lexes C# source code into tokens and XML doc summaries.
func Tokenize(src string) *LexedFile {
	var tokens []Token
	xmlDocs := map[int]string{}
	var docLines []string
	docEndLine := 0

	flushDoc := func() {
		if len(docLines) > 0 {
			if summary := extractXMLSummary(strings.Join(docLines, "\n")); summary != "" {
				xmlDocs[docEndLine] = summary
			}
			docLines = nil
		}
	}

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

		// Preprocessor directives (#if, #region, etc.)
		if b == '#' {
			flushDoc()
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// Comments
		if b == '/' && i+1 < n {
			if src[i+1] == '/' {
				isXMLDoc := i+2 < n && src[i+2] == '/' && (i+3 >= n || src[i+3] != '/')
				i += 2
				if isXMLDoc {
					i++
				}
				start := i
				for i < n && src[i] != '\n' {
					i++
				}
				if isXMLDoc {
					docLines = append(docLines, strings.TrimSpace(src[start:i]))
					docEndLine = line
				} else {
					flushDoc()
				}
				continue
			}
			if src[i+1] == '*' {
				flushDoc()
				i += 2
				for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
					if src[i] == '\n' {
						line++
					}
					i++
				}
				if i+1 < n {
					i += 2
				} else {
					i = n
				}
				continue
			}
		}

		flushDoc()

		// Raw string literal: """...""" or $"""..."""
		if (b == '"' && i+2 < n && src[i+1] == '"' && src[i+2] == '"') ||
			((b == '$' || b == '@') && i+3 < n && src[i+1] == '"' && src[i+2] == '"' && src[i+3] == '"') {
			tokLine := line
			if b != '"' {
				i++
			}
			quotes := 0
			for i < n && src[i] == '"' {
				quotes++
				i++
			}
			start := i
			for i < n {
				if src[i] == '\n' {
					line++
				}
				if src[i] == '"' {
					q := 0
					for i+q < n && src[i+q] == '"' {
						q++
					}
					if q >= quotes {
						val := src[start:i]
						i += q
						tokens = append(tokens, Token{Kind: TokString, Val: strings.TrimSpace(val), Line: tokLine})
						break
					}
					i += q
					continue
				}
				i++
			}
			continue
		}

		// Verbatim / interpolated strings: @"...", $"...", $@"...", @$"..."
		if (b == '@' || b == '$') && i+1 < n {
			isVerbatim := b == '@'
			j := i + 1
			if (b == '$' && src[j] == '@') || (b == '@' && src[j] == '$') {
				isVerbatim = true
				j++
			}
			if j < n && src[j] == '"' {
				tokLine := line
				i = j + 1
				var sb strings.Builder
				for i < n {
					ch := src[i]
					if ch == '\n' {
						line++
					}
					if isVerbatim {
						if ch == '"' {
							if i+1 < n && src[i+1] == '"' {
								sb.WriteByte('"')
								i += 2
								continue
							}
							i++
							break
						}
						sb.WriteByte(ch)
						i++
					} else {
						if ch == '\\' && i+1 < n {
							sb.WriteByte(src[i+1])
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
				}
				tokens = append(tokens, Token{Kind: TokString, Val: sb.String(), Line: tokLine})
				continue
			}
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

		// Verbatim identifier @class, @event, etc.
		if b == '@' && i+1 < n {
			r, _ := utf8.DecodeRuneInString(src[i+1:])
			if isIdentStart(r) {
				tokLine := line
				i++
				start := i
				for i < n {
					r2, sz := utf8.DecodeRuneInString(src[i:])
					if !isIdentPart(r2) {
						break
					}
					i += sz
				}
				tokens = append(tokens, Token{Kind: TokIdent, Val: src[start:i], Line: tokLine})
				continue
			}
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
			case "=>", "==", "!=", "<=", ">=", "??", "?.", "::", "&&", "||":
				tokens = append(tokens, Token{Kind: TokPunct, Val: two, Line: line})
				i += 2
				continue
			}
		}

		tokens = append(tokens, Token{Kind: TokPunct, Val: string(b), Line: line})
		i++
	}

	flushDoc()
	tokens = append(tokens, Token{Kind: TokEOF, Line: line})
	return &LexedFile{Tokens: tokens, XMLSummaries: xmlDocs}
}

// SummaryBefore returns the XML doc summary immediately preceding declLine (within 5 lines for attributes).
func (lf *LexedFile) SummaryBefore(declLine int) string {
	if lf == nil || len(lf.XMLSummaries) == 0 {
		return ""
	}
	for delta := 1; delta <= 6; delta++ {
		if s, ok := lf.XMLSummaries[declLine-delta]; ok {
			return s
		}
	}
	return ""
}

func extractXMLSummary(raw string) string {
	lower := strings.ToLower(raw)
	start := strings.Index(lower, "<summary>")
	end := strings.Index(lower, "</summary>")
	var content string
	if start >= 0 && end > start {
		content = raw[start+len("<summary>") : end]
	} else {
		content = raw
	}
	content = xmlTagRe.ReplaceAllString(content, " ")
	fields := strings.Fields(content)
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
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// matchBalanced finds the index of the matching closing bracket (`)`, `}`, `]`, `>`)
// starting from openIdx. Returns -1 if unbalanced.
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
