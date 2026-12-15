package domain

import (
	"reflect"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func tool(method shared.HTTPMethod, path, group, name string) shared.ToolSpec {
	return shared.ToolSpec{
		Name:  name,
		Group: group,
		HTTP:  shared.HTTPBinding{Method: method, Path: path},
	}
}

func TestParsePatternList(t *testing.T) {
	got := ParsePatternList([]string{"pet, store", " get_* , ,orders", ""})
	want := []string{"pet", "store", "get_*", "orders"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := ParsePatternList(nil); len(got) != 0 {
		t.Fatalf("nil should return empty, got %v", got)
	}
}

func TestMatchesPattern(t *testing.T) {
	tl := tool(shared.MethodGet, "/pet/{petId}", "pet", "get_pet_by_id")

	cases := []struct {
		pattern string
		want    bool
	}{
		{"pet", true},
		{"get_pet_by_id", true},
		{"/pet/{petId}", true},
		{"/pet/*", true},
		{"/pet/**", true},
		{"get_*", true},
		{"*_by_id", true},
		{"pet*", true},
		{"store", false},
		{"/store/*", false},
		{"/pet/*/orders", false},
		{"/**/petId}", false},
		{"", false},
		{"   ", false},
		{"get_pet_by_i?", true},
	}
	for _, tc := range cases {
		if got := MatchesPattern(tc.pattern, tl); got != tc.want {
			t.Errorf("MatchesPattern(%q) = %v, want %v", tc.pattern, got, tc.want)
		}
	}
}

func TestMatchesPatternGlobSeparators(t *testing.T) {
	tl := tool(shared.MethodGet, "/pet/a/b", "pet", "nested")
	if MatchesPattern("/pet/*", tl) {
		t.Fatal("single * must not cross slash")
	}
	if !MatchesPattern("/pet/**", tl) {
		t.Fatal("** must cross slash")
	}
	if !MatchesPattern("**", tl) {
		t.Fatal("** must match everything")
	}
}

func TestFilterToolsReadOnly(t *testing.T) {
	tools := []shared.ToolSpec{
		tool(shared.MethodGet, "/a", "a", "get_a"),
		tool(shared.MethodPost, "/a", "a", "create_a"),
		tool(shared.MethodHead, "/a", "a", "head_a"),
		tool(shared.MethodPut, "/a", "a", "put_a"),
		tool(shared.MethodPatch, "/a", "a", "patch_a"),
		tool(shared.MethodDelete, "/a", "a", "delete_a"),
		tool(shared.MethodOptions, "/a", "a", "options_a"),
	}
	got := FilterTools(tools, FilterOptions{ReadOnly: true})
	var names []string
	for _, tl := range got {
		names = append(names, tl.Name)
	}
	want := []string{"get_a", "head_a", "options_a"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("got %v want %v", names, want)
	}
}

func TestFilterToolsIncludeExcludeAndPrecedence(t *testing.T) {
	tools := []shared.ToolSpec{
		tool(shared.MethodGet, "/pet/findByStatus", "pet", "find_pets_by_status"),
		tool(shared.MethodGet, "/pet/{petId}", "pet", "get_pet_by_id"),
		tool(shared.MethodDelete, "/pet/{petId}", "pet", "delete_pet"),
		tool(shared.MethodGet, "/store/inventory", "store", "get_inventory"),
	}

	got := FilterTools(tools, FilterOptions{Include: []string{"pet", "/store/**"}})
	if len(got) != 4 {
		t.Fatalf("include pet + store should keep 4, got %d", len(got))
	}

	got = FilterTools(tools, FilterOptions{Include: []string{"pet"}, Exclude: []string{"delete_*"}})
	if len(got) != 2 || got[0].Name != "find_pets_by_status" || got[1].Name != "get_pet_by_id" {
		t.Fatalf("unexpected result: %+v", got)
	}

	got = FilterTools(tools, FilterOptions{Exclude: []string{"pet"}})
	if len(got) != 1 || got[0].Name != "get_inventory" {
		t.Fatalf("exclude pet should keep only store tool, got %+v", got)
	}

	// Exclude wins even when include matches.
	got = FilterTools(tools, FilterOptions{Include: []string{"get_*"}, Exclude: []string{"get_inventory"}})
	if len(got) != 1 || got[0].Name != "get_pet_by_id" {
		t.Fatalf("expected only get_pet_by_id, got %+v", got)
	}

	got = FilterTools(tools, FilterOptions{ReadOnly: true, Include: []string{"pet"}})
	if len(got) != 2 {
		t.Fatalf("read-only + include pet expected 2, got %d", len(got))
	}
}

func TestFilterToolsEmptyAndNonNil(t *testing.T) {
	got := FilterTools(nil, FilterOptions{})
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", got)
	}
	got = FilterTools([]shared.ToolSpec{tool(shared.MethodPost, "/x", "x", "create_x")}, FilterOptions{ReadOnly: true})
	if got == nil || len(got) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", got)
	}
}

func TestFilterToolsIgnoresBlankPatterns(t *testing.T) {
	tools := []shared.ToolSpec{tool(shared.MethodGet, "/a", "a", "get_a")}
	got := FilterTools(tools, FilterOptions{Include: []string{"", "  "}, Exclude: []string{" ", ""}})
	if len(got) != 1 {
		t.Fatalf("blank patterns should be ignored, got %d", len(got))
	}
}
