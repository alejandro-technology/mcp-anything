package nestjs

import (
	"strconv"
	"strings"
	"unicode"
)

// TokenKind identifies a TypeScript lexical token.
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

// Token is a lexical TypeScript token. Start and End are byte offsets used by
// the structural parser; callers should rely on the public fields.
type Token struct {
	Kind  TokenKind
	Text  string
	File  string
	Line  int
	start int
	end   int
}

// Lex tokenizes the subset of TypeScript needed for static NestJS inspection.
// Comments are discarded except JSDoc comments, and template literals are
// consumed as a single token (including their balanced interpolation bodies).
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
				out = append(out, Token{Kind: TokJSDoc, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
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
			out = append(out, Token{Kind: TokString, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
			continue
		}
		if c == '`' {
			i = scanTemplate(src, i)
			for _, b := range src[start:i] {
				if b == '\n' {
					line++
				}
			}
			out = append(out, Token{Kind: TokTemplate, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
			continue
		}
		if isIdentStart(c) {
			i++
			for i < len(src) && isIdentContinue(src[i]) {
				i++
			}
			out = append(out, Token{Kind: TokIdent, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
			continue
		}
		if c >= '0' && c <= '9' {
			i++
			for i < len(src) && (isIdentContinue(src[i]) || src[i] == '.' && i+1 < len(src) && src[i+1] >= '0' && src[i+1] <= '9') {
				i++
			}
			out = append(out, Token{Kind: TokNumber, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
			continue
		}
		kind, width := punctuation(src, i)
		i += width
		out = append(out, Token{Kind: kind, Text: string(src[start:i]), File: file, Line: tokLine, start: start, end: i})
	}
	out = append(out, Token{Kind: TokEOF, File: file, Line: line, start: len(src), end: len(src)})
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
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}
func isIdentContinue(c byte) bool { return isIdentStart(c) || c >= '0' && c <= '9' }

// ImportSpecifier is a named import or re-export, preserving the local alias.
type ImportSpecifier struct{ Name, Alias string }
type ImportDecl struct {
	Specifiers                             []ImportSpecifier
	DefaultImport, NamespaceImport, Module string
	Line                                   int
}
type ReExportDecl struct {
	Module   string
	Names    []ImportSpecifier
	Wildcard bool
	Line     int
}
type Decorator struct {
	Name      string
	Args      []string
	RawArgs   string
	HasParens bool
	Line      int
}
type ClassDecl struct {
	Name               string
	Exported, Abstract bool
	TypeParams         []string
	Extends            string
	Implements         []string
	Decorators         []Decorator
	JSDoc              string
	Properties         []PropertyDecl
	Methods            []MethodDecl
	Line               int
}
type PropertyDecl struct {
	Name                   string
	Optional, Readonly     bool
	TypeExpr, DefaultValue string
	Decorators             []Decorator
	JSDoc                  string
	Line                   int
}
type MethodDecl struct {
	Name       string
	Async      bool
	Params     []ParamDecl
	ReturnType string
	Decorators []Decorator
	JSDoc      string
	Line       int
}
type ParamDecl struct {
	Name                   string
	Optional               bool
	TypeExpr, DefaultValue string
	Decorators             []Decorator
	Line                   int
}
type InterfaceDecl struct {
	Name                string
	Exported            bool
	TypeParams, Extends []string
	JSDoc               string
	Properties          []PropertyDecl
	Line                int
}
type EnumDecl struct {
	Name     string
	Exported bool
	JSDoc    string
	Members  []EnumMember
	Line     int
}
type EnumMember struct {
	Name  string
	Value any
	Line  int
}
type TypeAliasDecl struct {
	Name            string
	Exported        bool
	TypeParams      []string
	TypeExpr, JSDoc string
	Line            int
}
type ParsedFile struct {
	File        string
	Imports     []ImportDecl
	ReExports   []ReExportDecl
	Classes     []ClassDecl
	Interfaces  []InterfaceDecl
	Enums       []EnumDecl
	TypeAliases []TypeAliasDecl
}

type parser struct {
	file string
	src  []byte
	t    []Token
	i    int
}

// ParseFile parses imports and top-level TypeScript declarations relevant to NestJS.
func ParseFile(file string, src []byte) (*ParsedFile, error) {
	p := &parser{file: file, src: src, t: Lex(file, src)}
	out := &ParsedFile{File: file}
	for p.kind() != TokEOF {
		if p.text() == "import" {
			if d, ok := p.parseImport(); ok {
				out.Imports = append(out.Imports, d)
			}
			continue
		}
		if p.text() == "export" {
			if d, ok := p.parseExport(); ok {
				if d != nil {
					out.ReExports = append(out.ReExports, *d)
				}
				continue
			}
		}
		decorators, doc := p.takeLeading()
		exported, abstract := false, false
		for p.text() == "export" || p.text() == "declare" || p.text() == "default" || p.text() == "abstract" {
			if p.text() == "export" {
				exported = true
			}
			if p.text() == "abstract" {
				abstract = true
			}
			p.i++
		}
		switch p.text() {
		case "class":
			if c, ok := p.parseClass(exported, abstract, decorators, doc); ok {
				out.Classes = append(out.Classes, c)
			} else {
				p.i++
			}
		case "interface":
			if d, ok := p.parseInterface(exported, doc); ok {
				out.Interfaces = append(out.Interfaces, d)
			} else {
				p.i++
			}
		case "enum":
			if d, ok := p.parseEnum(exported, doc); ok {
				out.Enums = append(out.Enums, d)
			} else {
				p.i++
			}
		case "type":
			if d, ok := p.parseTypeAlias(exported, doc); ok {
				out.TypeAliases = append(out.TypeAliases, d)
			} else {
				p.i++
			}
		default:
			if p.i < len(p.t)-1 {
				p.i++
			}
		}
	}
	return out, nil
}

func (p *parser) kind() TokenKind {
	if p.i >= len(p.t) {
		return TokEOF
	}
	return p.t[p.i].Kind
}
func (p *parser) text() string {
	if p.i >= len(p.t) {
		return ""
	}
	return p.t[p.i].Text
}
func (p *parser) line() int {
	if p.i >= len(p.t) {
		return 1
	}
	return p.t[p.i].Line
}
func (p *parser) takeLeading() ([]Decorator, string) {
	var ds []Decorator
	doc := ""
	for p.kind() == TokJSDoc || p.kind() == TokAt {
		if p.kind() == TokJSDoc {
			doc = CleanJSDoc(p.text())
			p.i++
			continue
		}
		d, ok := p.parseDecorator()
		if !ok {
			break
		}
		ds = append(ds, d)
	}
	return ds, doc
}
func (p *parser) parseDecorator() (Decorator, bool) {
	if p.kind() != TokAt {
		return Decorator{}, false
	}
	line := p.line()
	p.i++
	name := p.text()
	if p.kind() != TokIdent {
		return Decorator{}, false
	}
	p.i++
	for p.kind() == TokDot && p.i+1 < len(p.t) && p.t[p.i+1].Kind == TokIdent {
		name += "." + p.t[p.i+1].Text
		p.i += 2
	}
	d := Decorator{Name: name, Line: line}
	if p.kind() == TokLParen {
		d.HasParens = true
		start := p.i + 1
		end := p.findClose(p.i, TokLParen, TokRParen)
		if end < 0 {
			end = len(p.t) - 1
		}
		d.RawArgs = p.raw(start, end)
		d.Args = SplitTopLevel(d.RawArgs, ',')
		if len(d.Args) == 1 && strings.TrimSpace(d.Args[0]) == "" {
			d.Args = nil
		}
		p.i = end + 1
	}
	return d, true
}
func (p *parser) parseImport() (ImportDecl, bool) {
	line := p.line()
	p.i++
	d := ImportDecl{Line: line}
	if p.text() == "type" {
		p.i++
	}
	if p.kind() == TokString {
		d.Module, _ = ParseStringLiteral(p.text())
		p.i++
		p.skipToLineEnd(line)
		return d, true
	}
	if p.kind() == TokIdent && p.text() != "from" {
		d.DefaultImport = p.text()
		p.i++
		if p.kind() == TokComma {
			p.i++
		}
	}
	if p.kind() == TokSymbol && p.text() == "*" {
		p.i++
		if p.text() == "as" {
			p.i++
			d.NamespaceImport = p.text()
			p.i++
		}
	}
	if p.kind() == TokLBrace {
		p.i++
		for p.kind() != TokRBrace && p.kind() != TokEOF {
			if p.kind() == TokComma {
				p.i++
				continue
			}
			if p.text() == "type" {
				p.i++
			}
			name := p.text()
			if p.kind() != TokIdent && p.kind() != TokString {
				p.i++
				continue
			}
			if p.kind() == TokString {
				name, _ = ParseStringLiteral(name)
			}
			p.i++
			alias := name
			if p.text() == "as" {
				p.i++
				alias = p.text()
				p.i++
			}
			d.Specifiers = append(d.Specifiers, ImportSpecifier{Name: name, Alias: alias})
		}
		if p.kind() == TokRBrace {
			p.i++
		}
	}
	if p.text() == "from" {
		p.i++
		if p.kind() == TokString {
			d.Module, _ = ParseStringLiteral(p.text())
			p.i++
		}
	}
	p.skipToLineEnd(line)
	return d, true
}
func (p *parser) parseExport() (*ReExportDecl, bool) {
	if p.i+1 >= len(p.t) {
		return nil, false
	}
	line := p.line()
	j := p.i + 1
	for j < len(p.t) && p.t[j].Kind == TokJSDoc {
		j++
	}
	if p.t[j].Kind == TokSymbol && p.t[j].Text == "*" {
		p.i = j + 1
		d := &ReExportDecl{Line: line, Wildcard: true}
		if p.text() == "from" {
			p.i++
			if p.kind() == TokString {
				d.Module, _ = ParseStringLiteral(p.text())
				p.i++
			}
		}
		p.skipToLineEnd(line)
		return d, true
	}
	if p.t[j].Kind == TokLBrace {
		p.i = j + 1
		d := &ReExportDecl{Line: line}
		for p.kind() != TokRBrace && p.kind() != TokEOF {
			if p.kind() == TokComma {
				p.i++
				continue
			}
			name := p.text()
			p.i++
			alias := name
			if p.text() == "as" {
				p.i++
				alias = p.text()
				p.i++
			}
			d.Names = append(d.Names, ImportSpecifier{Name: name, Alias: alias})
		}
		if p.kind() == TokRBrace {
			p.i++
		}
		if p.text() == "from" {
			p.i++
			if p.kind() == TokString {
				d.Module, _ = ParseStringLiteral(p.text())
				p.i++
			}
			p.skipToLineEnd(line)
			return d, true
		}
	}
	return nil, false
}

func (p *parser) parseClass(exported, abstract bool, decorators []Decorator, doc string) (ClassDecl, bool) {
	line := p.line()
	p.i++
	if p.kind() != TokIdent {
		return ClassDecl{}, false
	}
	c := ClassDecl{Name: p.text(), Exported: exported, Abstract: abstract, Decorators: decorators, JSDoc: doc, Line: line}
	p.i++
	c.TypeParams = p.parseTypeParams()
	for p.kind() != TokLBrace && p.kind() != TokEOF {
		if p.text() == "extends" {
			p.i++
			start := p.i
			p.consumeTypeUntil("implements", TokLBrace)
			c.Extends = p.raw(start, p.i)
			continue
		}
		if p.text() == "implements" {
			p.i++
			for p.kind() != TokLBrace && p.kind() != TokEOF {
				start := p.i
				p.consumeTypeUntilCommaOrBrace()
				c.Implements = append(c.Implements, p.raw(start, p.i))
				if p.kind() == TokComma {
					p.i++
				}
			}
			continue
		}
		p.i++
	}
	if p.kind() != TokLBrace {
		return c, true
	}
	end := p.findClose(p.i, TokLBrace, TokRBrace)
	if end < 0 {
		end = len(p.t) - 1
	}
	p.i++
	c.Properties, c.Methods = p.parseMembers(end)
	p.i = end + 1
	return c, true
}
func (p *parser) parseMembers(end int) ([]PropertyDecl, []MethodDecl) {
	var props []PropertyDecl
	var methods []MethodDecl
	for p.i < end {
		for p.i < end && (p.kind() == TokSemi || p.kind() == TokComma) {
			p.i++
		}
		if p.i >= end {
			break
		}
		decorators, doc := p.takeLeading()
		if p.i >= end {
			break
		}
		startLine := p.line()
		async, readonly := false, false
		for p.text() == "public" || p.text() == "private" || p.text() == "protected" || p.text() == "static" || p.text() == "override" || p.text() == "abstract" || p.text() == "declare" || p.text() == "readonly" || p.text() == "async" || p.text() == "accessor" {
			if p.text() == "async" {
				async = true
			}
			if p.text() == "readonly" {
				readonly = true
			}
			p.i++
		}
		if p.i >= end {
			break
		}
		if p.text() == "get" || p.text() == "set" {
			p.i++
		}
		name := p.text()
		if p.kind() == TokString {
			name, _ = ParseStringLiteral(name)
		} else if p.kind() == TokLBracket { // computed property name
			close := p.findClose(p.i, TokLBracket, TokRBracket)
			if close < 0 || close >= end {
				p.i++
				continue
			}
			name = p.raw(p.i+1, close)
			p.i = close + 1
		} else if p.kind() != TokIdent && p.kind() != TokNumber {
			p.i++
			continue
		} else {
			p.i++
		}
		optional := false
		if p.kind() == TokQuestion {
			optional = true
			p.i++
		}
		if p.kind() == TokSymbol && p.text() == "!" {
			p.i++
		}
		if p.kind() == TokLParen || p.kind() == TokLAngle {
			if p.kind() == TokLAngle {
				p.parseTypeParams()
			}
			params := []ParamDecl{}
			if p.kind() == TokLParen {
				params = p.parseParams()
			}
			m := MethodDecl{Name: name, Async: async, Params: params, Decorators: decorators, JSDoc: doc, Line: startLine}
			if p.kind() == TokColon {
				p.i++
				st := p.i
				p.consumeTypeUntilBodyOrSemi()
				m.ReturnType = p.raw(st, p.i)
			}
			if p.kind() == TokLBrace {
				close := p.findClose(p.i, TokLBrace, TokRBrace)
				if close < 0 {
					p.i = end
				} else {
					p.i = close + 1
				}
			} else {
				p.skipMemberTail(end)
			}
			methods = append(methods, m)
			continue
		}
		pr := PropertyDecl{Name: name, Optional: optional, Readonly: readonly, Decorators: decorators, JSDoc: doc, Line: startLine}
		if p.kind() == TokColon {
			p.i++
			st := p.i
			p.consumeTypeUntilInitOrSemi()
			pr.TypeExpr = p.raw(st, p.i)
		}
		if p.kind() == TokEquals {
			p.i++
			st := p.i
			p.consumeExpressionUntilSemi()
			pr.DefaultValue = p.raw(st, p.i)
		}
		props = append(props, pr)
		p.skipMemberTail(end)
	}
	return props, methods
}
func (p *parser) parseParams() []ParamDecl {
	if p.kind() != TokLParen {
		return nil
	}
	close := p.findClose(p.i, TokLParen, TokRParen)
	if close < 0 {
		return nil
	}
	chunks := p.ranges(p.i+1, close, TokComma)
	out := make([]ParamDecl, 0, len(chunks))
	for _, r := range chunks {
		a, b := r[0], r[1]
		if a >= b {
			continue
		}
		q := &parser{file: p.file, src: p.src, t: p.t, i: a}
		line := q.line()
		decs, _ := q.takeLeading()
		for q.text() == "public" || q.text() == "private" || q.text() == "protected" || q.text() == "readonly" || q.text() == "override" {
			q.i++
		}
		name := q.text()
		if q.kind() == TokSpread {
			q.i++
			name = q.text()
		}
		if q.kind() != TokIdent && q.kind() != TokString {
			continue
		}
		if q.kind() == TokString {
			name, _ = ParseStringLiteral(name)
		}
		q.i++
		param := ParamDecl{Name: name, Line: line, Decorators: decs}
		if q.kind() == TokQuestion {
			param.Optional = true
			q.i++
		}
		if q.kind() == TokSymbol && q.text() == "!" {
			q.i++
		}
		if q.kind() == TokColon {
			q.i++
			st := q.i
			q.consumeTypeUntilInitOrSemi()
			param.TypeExpr = q.raw(st, q.i)
		}
		if q.kind() == TokEquals {
			q.i++
			param.DefaultValue = q.raw(q.i, b)
		}
		out = append(out, param)
	}
	p.i = close + 1
	return out
}
func (p *parser) parseInterface(exported bool, doc string) (InterfaceDecl, bool) {
	line := p.line()
	p.i++
	if p.kind() != TokIdent {
		return InterfaceDecl{}, false
	}
	d := InterfaceDecl{Name: p.text(), Exported: exported, JSDoc: doc, Line: line}
	p.i++
	d.TypeParams = p.parseTypeParams()
	if p.text() == "extends" {
		p.i++
		for p.kind() != TokLBrace && p.kind() != TokEOF {
			st := p.i
			p.consumeTypeUntilCommaOrBrace()
			d.Extends = append(d.Extends, p.raw(st, p.i))
			if p.kind() == TokComma {
				p.i++
			}
		}
	}
	if p.kind() != TokLBrace {
		return d, true
	}
	close := p.findClose(p.i, TokLBrace, TokRBrace)
	if close < 0 {
		close = len(p.t) - 1
	}
	p.i++
	d.Properties, _ = p.parseMembers(close)
	p.i = close + 1
	return d, true
}
func (p *parser) parseEnum(exported bool, doc string) (EnumDecl, bool) {
	line := p.line()
	p.i++
	if p.kind() != TokIdent {
		return EnumDecl{}, false
	}
	d := EnumDecl{Name: p.text(), Exported: exported, JSDoc: doc, Line: line}
	p.i++
	for p.kind() != TokLBrace && p.kind() != TokEOF {
		p.i++
	}
	if p.kind() != TokLBrace {
		return d, true
	}
	close := p.findClose(p.i, TokLBrace, TokRBrace)
	if close < 0 {
		close = len(p.t) - 1
	}
	parts := p.ranges(p.i+1, close, TokComma)
	next := 0
	for _, r := range parts {
		if r[0] >= r[1] {
			continue
		}
		q := &parser{file: p.file, src: p.src, t: p.t, i: r[0]}
		name := q.text()
		if q.kind() == TokString {
			name, _ = ParseStringLiteral(name)
		}
		line := q.line()
		q.i++
		val := any(next)
		if q.kind() == TokEquals {
			q.i++
			raw := strings.TrimSpace(q.raw(q.i, r[1]))
			if s, ok := ParseStringLiteral(raw); ok {
				val = s
			} else if n, e := strconv.ParseInt(raw, 0, 64); e == nil {
				val = int(n)
			} else if f, e := strconv.ParseFloat(raw, 64); e == nil {
				val = f
			}
			if n, ok := val.(int); ok {
				next = n + 1
			}
		}
		d.Members = append(d.Members, EnumMember{Name: name, Value: val, Line: line})
		if n, ok := val.(int); ok {
			next = n + 1
		}
	}
	p.i = close + 1
	return d, true
}
func (p *parser) parseTypeAlias(exported bool, doc string) (TypeAliasDecl, bool) {
	line := p.line()
	p.i++
	if p.kind() != TokIdent {
		return TypeAliasDecl{}, false
	}
	d := TypeAliasDecl{Name: p.text(), Exported: exported, JSDoc: doc, Line: line}
	p.i++
	d.TypeParams = p.parseTypeParams()
	for p.kind() != TokEquals && p.kind() != TokEOF && p.kind() != TokSemi {
		p.i++
	}
	if p.kind() == TokEquals {
		p.i++
		st := p.i
		p.consumeTypeUntilSemi()
		d.TypeExpr = p.raw(st, p.i)
	}
	if p.kind() == TokSemi {
		p.i++
	}
	return d, true
}
func (p *parser) parseTypeParams() []string {
	if p.kind() != TokLAngle {
		return nil
	}
	close := p.matchAngle(p.i)
	if close < 0 {
		return nil
	}
	var out []string
	for _, r := range p.ranges(p.i+1, close, TokComma) {
		if r[0] >= r[1] {
			continue
		}
		s := p.t[r[0]].Text
		if s == "const" && r[0]+1 < r[1] {
			s = p.t[r[0]+1].Text
		}
		out = append(out, s)
	}
	p.i = close + 1
	return out
}

func (p *parser) raw(a, b int) string {
	if a >= b || a < 0 || b > len(p.t) {
		return ""
	}
	s, e := p.t[a].start, p.t[b-1].end
	if s < 0 || e > s+len(p.src) || e > len(p.src) {
		return ""
	}
	return strings.TrimSpace(string(p.src[s:e]))
}
func (p *parser) findClose(start int, open, close TokenKind) int {
	depth := 0
	for i := start; i < len(p.t); i++ {
		switch p.t[i].Kind {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
func (p *parser) matchAngle(start int) int {
	depth := 0
	for i := start; i < len(p.t); i++ {
		if p.t[i].Kind == TokLAngle {
			depth++
		}
		if p.t[i].Kind == TokRAngle {
			depth--
			if depth == 0 {
				return i
			}
		}
		if p.t[i].Kind == TokEOF {
			return -1
		}
	}
	return -1
}
func (p *parser) ranges(a, b int, sep TokenKind) [][2]int {
	var out [][2]int
	start := a
	par, br, brace, angle := 0, 0, 0, 0
	for i := a; i < b; i++ {
		switch p.t[i].Kind {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			angle--
		}
		if p.t[i].Kind == sep && par == 0 && br == 0 && brace == 0 && angle == 0 {
			out = append(out, [2]int{start, i})
			start = i + 1
		}
	}
	out = append(out, [2]int{start, b})
	return out
}
func (p *parser) consumeTypeUntil(stop string, close TokenKind) {
	par, br, brace, angle := 0, 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && angle == 0 && (p.kind() == close || p.text() == stop) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			if angle > 0 {
				angle--
			}
		}
		p.i++
	}
}
func (p *parser) consumeTypeUntilCommaOrBrace() {
	par, br, brace, angle := 0, 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && angle == 0 && (p.kind() == TokComma || p.kind() == TokLBrace) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			if angle > 0 {
				angle--
			}
		}
		p.i++
	}
}
func (p *parser) consumeTypeUntilBodyOrSemi() {
	par, br, brace, angle := 0, 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && angle == 0 && p.lineBreakBoundary() {
			return
		}
		if par == 0 && br == 0 && brace == 0 && angle == 0 && (p.kind() == TokLBrace || p.kind() == TokRBrace || p.kind() == TokSemi) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			if angle > 0 {
				angle--
			}
		}
		p.i++
	}
}
func (p *parser) consumeTypeUntilInitOrSemi() {
	par, br, brace, angle := 0, 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && angle == 0 && p.lineBreakBoundary() {
			return
		}
		if par == 0 && br == 0 && brace == 0 && angle == 0 && (p.kind() == TokEquals || p.kind() == TokComma || p.kind() == TokSemi || p.kind() == TokRParen || p.kind() == TokRBrace) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			if par == 0 {
				return
			}
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			if angle > 0 {
				angle--
			}
		}
		p.i++
	}
}
func (p *parser) consumeExpressionUntilSemi() {
	par, br, brace := 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && p.lineBreakBoundary() {
			return
		}
		if par == 0 && br == 0 && brace == 0 && (p.kind() == TokSemi || p.kind() == TokComma || p.kind() == TokRBrace) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			if brace == 0 {
				return
			}
			brace--
		}
		p.i++
	}
}
func (p *parser) consumeTypeUntilSemi() {
	par, br, brace, angle := 0, 0, 0, 0
	for p.kind() != TokEOF {
		if par == 0 && br == 0 && brace == 0 && angle == 0 && p.lineBreakBoundary() {
			return
		}
		if par == 0 && br == 0 && brace == 0 && angle == 0 && (p.kind() == TokSemi || p.kind() == TokRBrace) {
			return
		}
		switch p.kind() {
		case TokLParen:
			par++
		case TokRParen:
			par--
		case TokLBracket:
			br++
		case TokRBracket:
			br--
		case TokLBrace:
			brace++
		case TokRBrace:
			if brace == 0 {
				return
			}
			brace--
		case TokLAngle:
			angle++
		case TokRAngle:
			if angle > 0 {
				angle--
			}
		}
		p.i++
	}
}
func (p *parser) consumeTypeUntilCommaOrBody() { p.consumeTypeUntilCommaOrBrace() }
func (p *parser) skipMemberTail(end int) {
	for p.i < end && p.kind() != TokSemi && p.kind() != TokComma {
		if p.lineBreakBoundary() {
			return
		}
		if p.kind() == TokLBrace {
			c := p.findClose(p.i, TokLBrace, TokRBrace)
			if c < 0 {
				p.i = end
			} else {
				p.i = c + 1
			}
			return
		}
		if p.kind() == TokRBrace {
			return
		}
		p.i++
	}
	if p.kind() == TokSemi || p.kind() == TokComma {
		p.i++
	}
}

func (p *parser) lineBreakBoundary() bool {
	if p.i == 0 || p.i >= len(p.t) || p.t[p.i].Line <= p.t[p.i-1].Line {
		return false
	}
	prev := p.t[p.i-1]
	switch prev.Kind {
	case TokIdent, TokString, TokTemplate, TokNumber, TokRAngle, TokRBracket, TokRBrace, TokQuestion:
	case TokSymbol:
		if prev.Text != "!" {
			return false
		}
	default:
		return false
	}
	cur := p.t[p.i]
	if cur.Kind != TokIdent && cur.Kind != TokAt && cur.Kind != TokString && cur.Kind != TokLBracket {
		return false
	}
	switch cur.Text {
	case "extends", "keyof", "typeof", "infer", "is", "as", "satisfies", "in", "of", "|", "&":
		return false
	}
	return true
}
func (p *parser) skipStatement() {
	for p.kind() != TokEOF && p.kind() != TokSemi {
		p.i++
	}
	if p.kind() == TokSemi {
		p.i++
	}
}
func (p *parser) skipToLineEnd(line int) {
	for p.kind() != TokEOF && p.line() == line && p.kind() != TokSemi {
		p.i++
	}
	if p.kind() == TokSemi {
		p.i++
	}
}

// ParseStringLiteral decodes a quoted JavaScript string literal (including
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
	v, e := strconv.Unquote(s)
	if e == nil {
		return v, true
	} // JavaScript accepts escapes Go's quoted-string parser does not.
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

// ParseStringArray parses an array literal containing only strings, optionally followed by `as const`.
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

// ParseObjectLiteral returns top-level key/value expressions from an object literal.
func ParseObjectLiteral(expr string) map[string]string {
	s := strings.TrimSpace(expr)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return nil
	}
	out := map[string]string{}
	for _, part := range SplitTopLevel(s[1:len(s)-1], ',') {
		pair := SplitTopLevel(part, ':')
		if len(pair) < 2 {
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

// CleanJSDoc strips comment framing and tag-only lines.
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

// SplitTopLevel splits on sep while ignoring nested delimiters and string literals.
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

// IsIdentifierRune is intentionally unexported but keeps Unicode identifier
// handling explicit for future extensions to the byte-oriented lexer.
func isUnicodeIdentifierStart(r rune) bool { return r == '_' || r == '$' || unicode.IsLetter(r) }
