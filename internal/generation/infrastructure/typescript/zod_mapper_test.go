package typescript

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func mustExpr(t *testing.T, s *shared.SchemaNode, optional bool) string {
	t.Helper()
	got, err := ZodExpression(s, optional)
	if err != nil {
		t.Fatalf("ZodExpression(%+v): %v", s, err)
	}
	return got
}

func TestZodExpression_Primitives(t *testing.T) {
	tests := []struct {
		name string
		node shared.SchemaNode
		want string
	}{
		{"string plain", shared.SchemaNode{Type: shared.TypeString}, "z.string()"},
		{"string min/max", shared.SchemaNode{Type: shared.TypeString, MinLength: shared.Ptr(1), MaxLength: shared.Ptr(10)}, "z.string().min(1).max(10)"},
		{"string email+min", shared.SchemaNode{Type: shared.TypeString, Format: "email", MinLength: shared.Ptr(3)}, "z.email().min(3)"},
		{"string uuid", shared.SchemaNode{Type: shared.TypeString, Format: "uuid"}, "z.uuid()"},
		{"string url", shared.SchemaNode{Type: shared.TypeString, Format: "url"}, "z.url()"},
		{"string uri maps to url", shared.SchemaNode{Type: shared.TypeString, Format: "uri"}, "z.url()"},
		{"string date-time", shared.SchemaNode{Type: shared.TypeString, Format: "date-time"}, "z.iso.datetime()"},
		{"string date", shared.SchemaNode{Type: shared.TypeString, Format: "date"}, "z.iso.date()"},
		{"string unknown format ignored", shared.SchemaNode{Type: shared.TypeString, Format: "hostname"}, "z.string()"},
		{"integer", shared.SchemaNode{Type: shared.TypeInteger}, "z.number().int()"},
		{"integer min/max", shared.SchemaNode{Type: shared.TypeInteger, Minimum: shared.Ptr(1.0), Maximum: shared.Ptr(10.0)}, "z.number().int().min(1).max(10)"},
		{"integer fractional bound", shared.SchemaNode{Type: shared.TypeInteger, Minimum: shared.Ptr(0.5)}, "z.number().int().min(0.5)"},
		{"number", shared.SchemaNode{Type: shared.TypeNumber}, "z.number()"},
		{"number min", shared.SchemaNode{Type: shared.TypeNumber, Minimum: shared.Ptr(-2.25)}, "z.number().min(-2.25)"},
		{"boolean", shared.SchemaNode{Type: shared.TypeBoolean}, "z.boolean()"},
		{"any", shared.SchemaNode{Type: shared.TypeAny}, "z.unknown()"},
		{"free-form object", shared.SchemaNode{Type: shared.TypeObject}, "z.record(z.string(), z.unknown())"},
		{"array of string", shared.SchemaNode{Type: shared.TypeArray, Items: &shared.SchemaNode{Type: shared.TypeString}}, "z.array(z.string())"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := tt.node
			if got := mustExpr(t, &node, false); got != tt.want {
				t.Errorf("got %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestZodExpression_Enums(t *testing.T) {
	tests := []struct {
		name string
		node shared.SchemaNode
		want string
	}{
		{"string enum", shared.SchemaNode{Type: shared.TypeString, Enum: []any{"available", "sold"}}, "z.enum(['available', 'sold'])"},
		{"string enum escapes quotes", shared.SchemaNode{Type: shared.TypeString, Enum: []any{"b'c"}}, `z.enum(['b\'c'])`},
		{"string enum ignores length constraints", shared.SchemaNode{Type: shared.TypeString, Enum: []any{"a"}, MinLength: shared.Ptr(5)}, "z.enum(['a'])"},
		{"integer single literal", shared.SchemaNode{Type: shared.TypeInteger, Enum: []any{json.Number("7")}}, "z.literal(7)"},
		{"integer union", shared.SchemaNode{Type: shared.TypeInteger, Enum: []any{json.Number("1"), json.Number("2")}}, "z.union([z.literal(1), z.literal(2)])"},
		{"integer enum from float64", shared.SchemaNode{Type: shared.TypeInteger, Enum: []any{float64(3), float64(4)}}, "z.union([z.literal(3), z.literal(4)])"},
		{"number enum keeps fractions", shared.SchemaNode{Type: shared.TypeNumber, Enum: []any{json.Number("1.5")}}, "z.literal(1.5)"},
		{"boolean enum", shared.SchemaNode{Type: shared.TypeBoolean, Enum: []any{true}}, "z.literal(true)"},
		{"any enum of strings", shared.SchemaNode{Type: shared.TypeAny, Enum: []any{"x", "y"}}, "z.union([z.literal('x'), z.literal('y')])"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := tt.node
			if got := mustExpr(t, &node, false); got != tt.want {
				t.Errorf("got %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestZodExpression_ModifierOrder(t *testing.T) {
	// Orden de referencia: base -> nullable -> default -> optional -> describe.
	node := shared.SchemaNode{
		Type:        shared.TypeString,
		Nullable:    true,
		Default:     "x",
		Description: "d",
	}
	if got, want := mustExpr(t, &node, true), "z.string().nullable().default('x').optional().describe('d')"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	if got, want := mustExpr(t, &node, false), "z.string().nullable().default('x').describe('d')"; got != want {
		t.Errorf("required: got %s\nwant %s", got, want)
	}
}

func TestZodExpression_Defaults(t *testing.T) {
	tests := []struct {
		name string
		node shared.SchemaNode
		want string
	}{
		{"string default", shared.SchemaNode{Type: shared.TypeString, Default: "available"}, "z.string().default('available')"},
		{"integer json.Number default", shared.SchemaNode{Type: shared.TypeInteger, Default: json.Number("5")}, "z.number().int().default(5)"},
		{"bool default false", shared.SchemaNode{Type: shared.TypeBoolean, Default: false}, "z.boolean().default(false)"},
		{"float default", shared.SchemaNode{Type: shared.TypeNumber, Default: float64(0.25)}, "z.number().default(0.25)"},
		{"object default sorted keys", shared.SchemaNode{Type: shared.TypeObject, Default: map[string]any{"b": "x", "a": json.Number("1")}}, "z.record(z.string(), z.unknown()).default({ 'a': 1, 'b': 'x' })"},
		{"array default", shared.SchemaNode{Type: shared.TypeArray, Items: &shared.SchemaNode{Type: shared.TypeString}, Default: []any{"a", "b"}}, "z.array(z.string()).default(['a', 'b'])"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := tt.node
			if got := mustExpr(t, &node, false); got != tt.want {
				t.Errorf("got %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestZodExpression_NullableAndDescribe(t *testing.T) {
	node := shared.SchemaNode{Type: shared.TypeInteger, Nullable: true}
	if got, want := mustExpr(t, &node, false), "z.number().int().nullable()"; got != want {
		t.Errorf("nullable: got %s want %s", got, want)
	}

	node = shared.SchemaNode{Type: shared.TypeString, Description: "it's\nline \\ two"}
	if got, want := mustExpr(t, &node, false), `z.string().describe('it\'s\nline \\ two')`; got != want {
		t.Errorf("describe escaping: got %s want %s", got, want)
	}

	node = shared.SchemaNode{Type: shared.TypeString}
	if got, want := mustExpr(t, &node, true), "z.string().optional()"; got != want {
		t.Errorf("optional: got %s want %s", got, want)
	}
}

func TestZodExpression_ObjectSortedAndOptional(t *testing.T) {
	node := shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"tags": {Type: shared.TypeString},
			"id":   {Type: shared.TypeInteger},
		},
		Required: []string{"id"},
	}
	want := "z.object({\n" +
		"  id: z.number().int(),\n" +
		"  tags: z.string().optional(),\n" +
		"})"
	if got := mustExpr(t, &node, false); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestZodExpression_NonIdentifierKeysAreQuoted(t *testing.T) {
	node := shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"x-key": {Type: shared.TypeString},
			"class": {Type: shared.TypeBoolean},
			"it's":  {Type: shared.TypeString},
			"$ok_1": {Type: shared.TypeString},
		},
		Required: []string{"x-key", "class", "it's", "$ok_1"},
	}
	got := mustExpr(t, &node, false)
	for _, frag := range []string{
		"'x-key': z.string(),",
		"class: z.boolean(),", // palabra reservada válida como clave de objeto
		`'it\'s': z.string(),`,
		"$ok_1: z.string(),",
	} {
		if !strings.Contains(got, frag) {
			t.Errorf("missing %q in:\n%s", frag, got)
		}
	}
}

func TestZodExpression_NestedObjectsAndArrayIndentation(t *testing.T) {
	node := shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"tags": {
				Type: shared.TypeArray,
				Items: &shared.SchemaNode{
					Type:       shared.TypeObject,
					Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeString}},
					Required:   []string{"id"},
				},
			},
		},
		Required: []string{"tags"},
	}
	want := "z.object({\n" +
		"  tags: z.array(z.object({\n" +
		"    id: z.string(),\n" +
		"  })),\n" +
		"})"
	if got := mustExpr(t, &node, false); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestZodExpression_EmptyNestedObjectIsFreeForm(t *testing.T) {
	node := shared.SchemaNode{
		Type:       shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{},
	}
	if got, want := mustExpr(t, &node, true), "z.record(z.string(), z.unknown()).optional()"; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestZodInputSchema_TopLevelAlwaysObject(t *testing.T) {
	empty := shared.SchemaNode{Type: shared.TypeObject}
	got, err := ZodInputSchema(&empty)
	if err != nil {
		t.Fatalf("ZodInputSchema(empty): %v", err)
	}
	if got != "z.object({})" {
		t.Errorf("empty input schema = %q, want z.object({})", got)
	}

	withProps := shared.SchemaNode{
		Type:       shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{"q": {Type: shared.TypeString}},
	}
	got, err = ZodInputSchema(&withProps)
	if err != nil {
		t.Fatalf("ZodInputSchema: %v", err)
	}
	if !strings.HasPrefix(got, "z.object({\n") || !strings.HasSuffix(got, "})") {
		t.Errorf("top-level object not wrapped in z.object: %s", got)
	}
}

func TestZodInputSchema_RejectsNonObject(t *testing.T) {
	if _, err := ZodInputSchema(nil); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("nil: kind = %q", shared.KindOf(err))
	}
	s := shared.SchemaNode{Type: shared.TypeString}
	if _, err := ZodInputSchema(&s); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("string root: kind = %q", shared.KindOf(err))
	}
}

func TestZodExpression_Errors(t *testing.T) {
	tests := []struct {
		name string
		node *shared.SchemaNode
	}{
		{"nil node", nil},
		{"array without items", &shared.SchemaNode{Type: shared.TypeArray}},
		{"unknown type", &shared.SchemaNode{Type: shared.SchemaType("weird")}},
		{"string enum with non-string", &shared.SchemaNode{Type: shared.TypeString, Enum: []any{float64(1)}}},
		{"integer enum with object", &shared.SchemaNode{Type: shared.TypeInteger, Enum: []any{map[string]any{"a": 1}}}},
		{"NaN minimum", &shared.SchemaNode{Type: shared.TypeNumber, Minimum: shared.Ptr(math.NaN())}},
		{"Inf maximum", &shared.SchemaNode{Type: shared.TypeInteger, Maximum: shared.Ptr(math.Inf(1))}},
		{"NaN default", &shared.SchemaNode{Type: shared.TypeNumber, Default: math.NaN()}},
		{"nested error propagates", &shared.SchemaNode{
			Type:       shared.TypeObject,
			Properties: map[string]*shared.SchemaNode{"bad": {Type: shared.TypeArray}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ZodExpression(tt.node, false)
			if err == nil {
				t.Fatalf("expected error, got %q", got)
			}
			if shared.KindOf(err) != shared.KindGeneration {
				t.Errorf("kind = %q, want generation (err=%v)", shared.KindOf(err), err)
			}
		})
	}
}

func TestZodExpression_AnyOf(t *testing.T) {
	node := shared.SchemaNode{
		Type: shared.TypeAny,
		AnyOf: []*shared.SchemaNode{
			{Type: shared.TypeNumber},
			{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeNumber}}},
		},
	}
	got := mustExpr(t, &node, true)
	want := "z.union([z.number(), z.object({\n  id: z.number().optional(),\n})]).optional()"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
