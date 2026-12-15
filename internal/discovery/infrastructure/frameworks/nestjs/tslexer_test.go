package nestjs

import (
	"reflect"
	"testing"
)

func TestLexCommentsStringsTemplatesAndLines(t *testing.T) {
	src := []byte("// ignored\n/** docs\n * text\n * @tag nope\n */\nconst a = 'x\\'y'; /* hidden */ const b = `fake @Controller() ${`nested ${ {x: '}'}.x }`}`; /**/ let c=2")
	tokens := Lex("sample.ts", src)
	var got []string
	for _, tok := range tokens {
		if tok.File != "sample.ts" || tok.Line < 1 {
			t.Fatalf("bad location: %#v", tok)
		}
		if tok.Kind == TokJSDoc || tok.Kind == TokString || tok.Kind == TokTemplate {
			got = append(got, tok.Text)
		}
	}
	want := []string{"/** docs\n * text\n * @tag nope\n */", "'x\\'y'", "`fake @Controller() ${`nested ${ {x: '}'}.x }`}`"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("special tokens = %#v, want %#v", got, want)
	}
	for _, tok := range tokens {
		if tok.Text == "@Controller" {
			t.Fatal("template contents leaked into token stream")
		}
	}
	if tokens[len(tokens)-1].Kind != TokEOF || tokens[len(tokens)-1].Line != 6 {
		t.Fatalf("EOF location = %#v", tokens[len(tokens)-1])
	}
}

func TestLexPunctuationAndTokenLines(t *testing.T) {
	tokens := Lex("x.ts", []byte("@A({x: [1, 2]}) => ...\nfoo"))
	want := []TokenKind{TokAt, TokIdent, TokLParen, TokLBrace, TokIdent, TokColon, TokLBracket, TokNumber, TokComma, TokNumber, TokRBracket, TokRBrace, TokRParen, TokArrow, TokSpread, TokIdent, TokEOF}
	if len(tokens) != len(want) {
		t.Fatalf("got %d tokens, want %d: %#v", len(tokens), len(want), tokens)
	}
	for i, kind := range want {
		if tokens[i].Kind != kind {
			t.Errorf("token %d kind=%v want %v", i, tokens[i].Kind, kind)
		}
	}
	if tokens[len(tokens)-2].Line != 2 {
		t.Fatalf("foo line = %d, want 2", tokens[len(tokens)-2].Line)
	}
}

func TestLexCountsEscapedStringNewline(t *testing.T) {
	tokens := Lex("continued.ts", []byte("'first\\\nsecond' value"))
	if len(tokens) != 3 || tokens[1].Text != "value" || tokens[1].Line != 2 {
		t.Fatalf("tokens after escaped newline: %#v", tokens)
	}
}

func TestParseFileDeclarationsAndNestedTypes(t *testing.T) {
	src := []byte(`import Default, { User as Person, type Result } from './user';
import * as fs from 'node:fs';
export * from './other';
export { Person as PublicPerson } from './user';
/** controller docs
 * @since 1
 */
@Controller('users')
@UseGuards(AuthGuard)
export abstract class UsersController<T extends User> extends PartialType(CreateUserDto) implements Runnable, Serializable {
  /** id documentation */
  @ApiProperty()
  readonly id?: Array<Promise<T>> = [];
  @Get(':id')
  async find(@Param('id') id: string, opts: { page: number; tags: string[] }): Promise<{data: T}> { return {}; }
  constructor(@Inject('x') private service: Service<T>) {}
}
export interface Shape<T> extends Base<T> { value?: T; }
export enum Status { Ready = 1, Waiting, Label = 'label', Ratio = 1.5 }
export type Result<T> = Promise<T | null>;
`)
	parsed, err := ParseFile("users.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Imports) != 2 || parsed.Imports[0].DefaultImport != "Default" || parsed.Imports[0].Specifiers[0] != (ImportSpecifier{Name: "User", Alias: "Person"}) || parsed.Imports[1].NamespaceImport != "fs" {
		t.Fatalf("imports: %#v", parsed.Imports)
	}
	if len(parsed.ReExports) != 2 || !parsed.ReExports[0].Wildcard || parsed.ReExports[1].Names[0].Alias != "PublicPerson" {
		t.Fatalf("reexports: %#v", parsed.ReExports)
	}
	if len(parsed.Classes) != 1 {
		t.Fatalf("classes: %#v", parsed.Classes)
	}
	c := parsed.Classes[0]
	if c.Name != "UsersController" || !c.Exported || !c.Abstract || c.Extends != "PartialType(CreateUserDto)" || len(c.Implements) != 2 || len(c.Decorators) != 2 || c.JSDoc != "controller docs" {
		t.Fatalf("class: %#v", c)
	}
	if len(c.Properties) != 1 || c.Properties[0].Name != "id" || !c.Properties[0].Optional || !c.Properties[0].Readonly || c.Properties[0].TypeExpr != "Array<Promise<T>>" || c.Properties[0].DefaultValue != "[]" {
		t.Fatalf("properties: %#v", c.Properties)
	}
	if len(c.Methods) != 2 {
		t.Fatalf("methods: %#v", c.Methods)
	}
	m := c.Methods[0]
	if !m.Async || m.Name != "find" || len(m.Params) != 2 || m.Params[1].TypeExpr != "{ page: number; tags: string[] }" || m.ReturnType != "Promise<{data: T}>" || len(m.Params[0].Decorators) != 1 {
		t.Fatalf("method: %#v", m)
	}
	if len(parsed.Interfaces) != 1 || parsed.Interfaces[0].Extends[0] != "Base<T>" || len(parsed.Interfaces[0].Properties) != 1 {
		t.Fatalf("interfaces: %#v", parsed.Interfaces)
	}
	if len(parsed.Enums) != 1 || parsed.Enums[0].Members[0].Value != 1 || parsed.Enums[0].Members[1].Value != 2 || parsed.Enums[0].Members[2].Value != "label" || parsed.Enums[0].Members[3].Value != 1.5 {
		t.Fatalf("enums: %#v", parsed.Enums)
	}
	if len(parsed.TypeAliases) != 1 || parsed.TypeAliases[0].TypeExpr != "Promise<T | null>" {
		t.Fatalf("aliases: %#v", parsed.TypeAliases)
	}
}

func TestHelpers(t *testing.T) {
	if got, ok := ParseStringLiteral(`'a\\nb'`); !ok || got != "a\\nb" {
		t.Fatalf("ParseStringLiteral = %q, %v", got, ok)
	}
	if got, ok := ParseStringArray(`['a', "b"] as const`); !ok || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("ParseStringArray = %#v, %v", got, ok)
	}
	if got := ParseObjectLiteral(`{ type: 'URI', nested: {x: 1}, list: [1, 2] }`); got["nested"] != "{x: 1}" || got["list"] != "[1, 2]" {
		t.Fatalf("ParseObjectLiteral = %#v", got)
	}
	if got := CleanJSDoc("/**\n * A useful description.\n * @param id the id\n * More details.\n */"); got != "A useful description.\nMore details." {
		t.Fatalf("CleanJSDoc = %q", got)
	}
	if got := SplitTopLevel(`a, fn(1, 2), {x: [3, 4]}, 'x,y'`, ','); !reflect.DeepEqual(got, []string{"a", "fn(1, 2)", "{x: [3, 4]}", "'x,y'"}) {
		t.Fatalf("SplitTopLevel = %#v", got)
	}
}

func TestParseComplexExtendsAndArrowTypes(t *testing.T) {
	src := []byte(`class Selected extends PickType(CreateUserDto, ['name', 'email'] as const) {
  value: (input: string) => Promise<Array<string>>;
  run<T>(value: T): (result: T) => Promise<T> { return async result => result; }
}`)
	parsed, err := ParseFile("complex.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Classes) != 1 {
		t.Fatalf("classes: %#v", parsed.Classes)
	}
	c := parsed.Classes[0]
	if c.Extends != "PickType(CreateUserDto, ['name', 'email'] as const)" {
		t.Fatalf("extends = %q", c.Extends)
	}
	if len(c.Properties) != 1 || c.Properties[0].TypeExpr != "(input: string) => Promise<Array<string>>" {
		t.Fatalf("property: %#v", c.Properties)
	}
	if len(c.Methods) != 1 || c.Methods[0].ReturnType != "(result: T) => Promise<T>" {
		t.Fatalf("method: %#v", c.Methods)
	}
}

func TestParseSemicolonlessDeclarations(t *testing.T) {
	src := []byte(`class Plain {
  first: string
  second: number
  value = { nested: true }
  next: boolean
}
type First = Promise<string>
type Second = { value: number }
export interface Shape {
  one: string
  two: number
}`)
	parsed, err := ParseFile("plain.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Classes) != 1 || len(parsed.Classes[0].Properties) != 4 {
		t.Fatalf("class properties: %#v", parsed.Classes)
	}
	if parsed.Classes[0].Properties[0].TypeExpr != "string" || parsed.Classes[0].Properties[1].TypeExpr != "number" || parsed.Classes[0].Properties[2].DefaultValue != "{ nested: true }" || parsed.Classes[0].Properties[3].TypeExpr != "boolean" {
		t.Fatalf("semicolonless properties: %#v", parsed.Classes[0].Properties)
	}
	if len(parsed.TypeAliases) != 2 || parsed.TypeAliases[0].TypeExpr != "Promise<string>" || parsed.TypeAliases[1].TypeExpr != "{ value: number }" {
		t.Fatalf("semicolonless aliases: %#v", parsed.TypeAliases)
	}
	if len(parsed.Interfaces) != 1 || len(parsed.Interfaces[0].Properties) != 2 {
		t.Fatalf("interface properties: %#v", parsed.Interfaces)
	}
}
