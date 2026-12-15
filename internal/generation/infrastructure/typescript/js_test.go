package typescript

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func TestJSString(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"plain", "'plain'"},
		{"", "''"},
		{"it's", `'it\'s'`},
		{`back\slash`, `'back\\slash'`},
		{"line\nbreak", `'line\nbreak'`},
		{"cr\rtab\t", `'cr\rtab\t'`},
		{"\u2028\u2029", `'\u2028\u2029'`},
		{"ctrl\x01\x7f", `'ctrl\u0001\u007f'`},
		{"`${x}`", "'`${x}`'"}, // dentro de comillas simples no hay interpolación
		{"ñ — 日本", "'ñ — 日本'"},
		{"</script>", "'</script>'"},
	}
	for _, tt := range tests {
		if got := JSString(tt.in); got != tt.want {
			t.Errorf("JSString(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestTemplateLiteralText(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"/pet/", "/pet/"},
		{"a`b", "a\\`b"},
		{"${x}", `\${x}`},
		{`c\d`, `c\\d`},
		{"$plain", "$plain"},
	}
	for _, tt := range tests {
		if got := TemplateLiteralText(tt.in); got != tt.want {
			t.Errorf("TemplateLiteralText(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestIdentifiersAndKeys(t *testing.T) {
	if !IsIdentifier("pet_id") || !IsIdentifier("$x") || IsIdentifier("x-key") || IsIdentifier("1a") || IsIdentifier("") {
		t.Errorf("IsIdentifier classification wrong")
	}
	if !IsReservedWord("class") || !IsReservedWord("await") || IsReservedWord("pet") {
		t.Errorf("IsReservedWord classification wrong")
	}
	if got := PropKey("pet_id"); got != "pet_id" {
		t.Errorf("PropKey(identifier) = %s", got)
	}
	if got := PropKey("x-key"); got != "'x-key'" {
		t.Errorf("PropKey(x-key) = %s", got)
	}
	if got := MemberAccess("input", "pet_id"); got != "input.pet_id" {
		t.Errorf("MemberAccess(identifier) = %s", got)
	}
	if got := MemberAccess("input", "x-key"); got != "input['x-key']" {
		t.Errorf("MemberAccess(non-identifier) = %s", got)
	}
	if got := MemberAccess("input", "class"); got != "input.class" {
		t.Errorf("keywords are valid member names: %s", got)
	}
	if got := SafeIdentifier("class"); got != "class_" {
		t.Errorf("SafeIdentifier(class) = %s", got)
	}
	if got := SafeIdentifier("findPet"); got != "findPet" {
		t.Errorf("SafeIdentifier(findPet) = %s", got)
	}
}

func TestNamingConventions(t *testing.T) {
	pascal := map[string]string{
		"pet":          "Pet",
		"user-profile": "UserProfile",
		"user_profile": "UserProfile",
		"v2-api":       "V2Api",
		"a--b":         "AB",
	}
	for in, want := range pascal {
		if got := PascalCase(in); got != want {
			t.Errorf("PascalCase(%q) = %q, want %q", in, got, want)
		}
	}

	camel := map[string]string{
		"find_pets_by_status": "findPetsByStatus",
		"get_inventory":       "getInventory",
		"delete":              "delete",
		"a__b":                "aB",
		"item2_get":           "item2Get",
	}
	for in, want := range camel {
		if got := CamelCase(in); got != want {
			t.Errorf("CamelCase(%q) = %q, want %q", in, got, want)
		}
	}

	if got := methodName("delete_pet"); got != "deletePet" {
		t.Errorf("methodName(delete_pet) = %s", got)
	}
}

func TestJSLiteral(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"nil", nil, "null"},
		{"true", true, "true"},
		{"false", false, "false"},
		{"string", "a'b", `'a\'b'`},
		{"json.Number", json.Number("1e3"), "1e3"},
		{"float64 integral", float64(2), "2"},
		{"float64 fraction", float64(0.5), "0.5"},
		{"float32", float32(1.25), "1.25"},
		{"int", 7, "7"},
		{"int32", int32(-3), "-3"},
		{"int64", int64(9), "9"},
		{"[]string", []string{"a", "b"}, "['a', 'b']"},
		{"[]any mixed", []any{json.Number("1"), "x", nil}, "[1, 'x', null]"},
		{"map sorted", map[string]any{"z": true, "a": "1"}, "{ 'a': '1', 'z': true }"},
		{"empty map", map[string]any{}, "{}"},
		{"nested", map[string]any{"k": []any{map[string]any{"n": json.Number("2")}}}, "{ 'k': [{ 'n': 2 }] }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := JSLiteral(tt.in)
			if err != nil {
				t.Fatalf("JSLiteral: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %s want %s", got, tt.want)
			}
		})
	}
}

func TestJSLiteral_Errors(t *testing.T) {
	bad := []any{
		math.NaN(),
		math.Inf(-1),
		json.Number("not-a-number"),
		struct{}{},
		[]any{math.Inf(1)},
	}
	for _, v := range bad {
		if _, err := JSLiteral(v); err == nil {
			t.Errorf("JSLiteral(%v) expected error", v)
		}
	}
}

func TestTemplateEscapingRoundTripsInPath(t *testing.T) {
	// Un path con caracteres especiales no debe romper la plantilla literal.
	got := TemplateLiteralText("/a`b/${c}\\d")
	if strings.Contains(got, "${c}") && !strings.Contains(got, `\${c}`) {
		t.Errorf("interpolation not escaped: %s", got)
	}
}
