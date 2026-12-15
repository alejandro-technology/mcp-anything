package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestNormalizeAPIName(t *testing.T) {
	cases := map[string]string{
		"petstore-mini-mcp": "petstore-mini-mcp",
		"Petstore Mini MCP": "petstore-mini-mcp",
		"My_API  v2":        "my-api-v2",
		"---":               "api-mcp",
		"":                  "api-mcp",
		"123 API":           "123-api",
		"  __  ":            "api-mcp",
	}
	for in, want := range cases {
		got := NormalizeAPIName(in)
		if got != want {
			t.Errorf("NormalizeAPIName(%q) = %q, want %q", in, got, want)
		}
		if !shared.APINamePattern.MatchString(got) {
			t.Errorf("NormalizeAPIName(%q) = %q does not match APINamePattern", in, got)
		}
	}
}

func TestNormalizeGroup(t *testing.T) {
	cases := []struct {
		raw, path, want string
	}{
		{"pet", "/pet", "pet"},
		{"Pet Store", "/pet", "pet-store"},
		{"pet_store", "/pet", "pet-store"},
		{"", "/users/{id}/orders", "users"},
		{"{id}", "/users/{id}/orders", "users"},
		{"123", "/{id}/orders", "orders"},
		{"", "/{id}", "default"},
		{"", "/", "default"},
		{"", "", "default"},
		{"!!!", "/Orders/{orderId}", "orders"},
	}
	for _, tc := range cases {
		got := NormalizeGroup(tc.raw, tc.path)
		if got != tc.want {
			t.Errorf("NormalizeGroup(%q, %q) = %q, want %q", tc.raw, tc.path, got, tc.want)
		}
		if !shared.GroupPattern.MatchString(got) {
			t.Errorf("NormalizeGroup(%q, %q) = %q invalid group", tc.raw, tc.path, got)
		}
	}
}

func TestNormalizeToolName(t *testing.T) {
	cases := []struct {
		raw    string
		method shared.HTTPMethod
		path   string
		want   string
	}{
		{"findPetsByStatus", shared.MethodGet, "/pet/findByStatus", "find_pets_by_status"},
		{"find_pets_by_status", shared.MethodGet, "/pet/findByStatus", "find_pets_by_status"},
		{"GetPetById", shared.MethodGet, "/pet/{petId}", "get_pet_by_id"},
		{"getHTTPResponse", shared.MethodGet, "/x", "get_http_response"},
		{"", shared.MethodGet, "/users/{id}/orders", "get_users_by_id_orders"},
		{"", shared.MethodPost, "/pet/{petId}", "post_pet_by_pet_id"},
		{"123get", shared.MethodGet, "/x", "op_123get"},
		{"get-pet!!", shared.MethodGet, "/x", "get_pet"},
		{"", shared.MethodGet, "/", "get"},
		{"", shared.MethodGet, "", "get"},
		{"", "", "", "op"},
	}
	for _, tc := range cases {
		got, truncated := NormalizeToolName(tc.raw, tc.method, tc.path)
		if got != tc.want || truncated {
			t.Errorf("NormalizeToolName(%q, %q, %q) = (%q, %v), want (%q, false)", tc.raw, tc.method, tc.path, got, truncated, tc.want)
		}
		if !shared.ToolNamePattern.MatchString(got) {
			t.Errorf("NormalizeToolName(...) = %q invalid", got)
		}
	}
}

func TestNormalizeToolNamePathFallbackExactExample(t *testing.T) {
	got, truncated := NormalizeToolName("", shared.MethodGet, "/users/{id}/orders")
	if got != "get_users_by_id_orders" || truncated {
		t.Fatalf("got (%q,%v), want (get_users_by_id_orders,false)", got, truncated)
	}
}

func TestNormalizeToolNameTruncation(t *testing.T) {
	raw := strings.Repeat("a", 70)
	got, truncated := NormalizeToolName(raw, shared.MethodGet, "/x")
	if !truncated {
		t.Fatal("expected truncated=true")
	}
	if len(got) != MaxToolNameLength {
		t.Fatalf("len = %d, want %d", len(got), MaxToolNameLength)
	}
	if !shared.ToolNamePattern.MatchString(got) {
		t.Fatalf("truncated name %q invalid", got)
	}
	sum := sha256.Sum256([]byte(raw))
	want := raw[:55] + "_" + hex.EncodeToString(sum[:])[:8]
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	again, againTrunc := NormalizeToolName(raw, shared.MethodGet, "/x")
	if again != got || !againTrunc {
		t.Fatal("truncation must be deterministic")
	}
	if len(got) > MaxToolNameLength {
		t.Fatal("exceeds max length")
	}
}

func TestNormalizeToolNameTruncationAfterPrefix(t *testing.T) {
	raw := "9" + strings.Repeat("b", 70)
	got, truncated := NormalizeToolName(raw, shared.MethodGet, "/x")
	if !truncated || len(got) != MaxToolNameLength || !strings.HasPrefix(got, "op_9") {
		t.Fatalf("unexpected truncated name %q (truncated=%v)", got, truncated)
	}
	if !shared.ToolNamePattern.MatchString(got) {
		t.Fatalf("invalid name %q", got)
	}
}

func TestDisambiguateName(t *testing.T) {
	used := map[string]bool{}
	name, collided := DisambiguateName("get_pet", "pet", used)
	if name != "get_pet" || collided {
		t.Fatalf("first call = (%q,%v)", name, collided)
	}
	if !used["get_pet"] {
		t.Fatal("used map should be updated")
	}

	name, collided = DisambiguateName("get_pet", "pet", used)
	if !collided || name != "pet_get_pet" {
		t.Fatalf("collision = (%q,%v), want (pet_get_pet,true)", name, collided)
	}

	name, collided = DisambiguateName("get_pet", "pet", used)
	if !collided || name != "get_pet_2" {
		t.Fatalf("second collision = (%q,%v), want (get_pet_2,true)", name, collided)
	}

	name, collided = DisambiguateName("get_pet", "pet-store", used)
	if !collided || name != "pet_store_get_pet" {
		t.Fatalf("group prefix snake = (%q,%v), want (pet_store_get_pet,true)", name, collided)
	}

	name, collided = DisambiguateName("get_pet", "", used)
	if !collided || name != "get_pet_3" {
		t.Fatalf("empty group numeric = (%q,%v), want (get_pet_3,true)", name, collided)
	}
}

func TestDisambiguateNameLongAndNilMap(t *testing.T) {
	base := strings.Repeat("a", 64)
	name, collided := DisambiguateName(base, "grp", nil)
	if collided || name != base {
		t.Fatalf("nil map first = (%q,%v)", name, collided)
	}

	used := map[string]bool{base: true}
	name, collided = DisambiguateName(base, "grp", used)
	if !collided {
		t.Fatal("expected collision")
	}
	if len(name) > MaxToolNameLength {
		t.Fatalf("len %d > max", len(name))
	}
	if !shared.ToolNamePattern.MatchString(name) {
		t.Fatalf("invalid name %q", name)
	}
	if !used[name] {
		t.Fatal("final name must be recorded")
	}
}

func TestInferAnnotations(t *testing.T) {
	cases := []struct {
		method shared.HTTPMethod
		want   shared.ToolAnnotations
	}{
		{shared.MethodGet, shared.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}},
		{shared.MethodHead, shared.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}},
		{shared.MethodOptions, shared.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}},
		{shared.MethodPost, shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: true}},
		{shared.MethodPut, shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}},
		{shared.MethodPatch, shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: true}},
		{shared.MethodDelete, shared.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: true, IdempotentHint: true, OpenWorldHint: true}},
	}
	for _, tc := range cases {
		if got := InferAnnotations(tc.method); got != tc.want {
			t.Errorf("InferAnnotations(%s) = %+v, want %+v", tc.method, got, tc.want)
		}
	}
}

func TestEnsureDescription(t *testing.T) {
	curated := shared.ToolSpec{
		Name:              "get_pet",
		Description:       "Descripción curada",
		DescriptionSource: shared.DescriptionCurated,
		HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/pet/{id}"},
	}
	EnsureDescription(&curated)
	if curated.Description != "Descripción curada" || curated.DescriptionSource != shared.DescriptionCurated {
		t.Fatalf("curated description was modified: %+v", curated)
	}

	spec := shared.ToolSpec{
		Name:              "get_pet",
		Description:       "Spec description",
		DescriptionSource: shared.DescriptionSpec,
		HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/pet/{id}"},
	}
	EnsureDescription(&spec)
	if spec.Description != "Spec description" || spec.DescriptionSource != shared.DescriptionSpec {
		t.Fatalf("spec description was modified: %+v", spec)
	}

	empty := shared.ToolSpec{
		Name: "get_pet",
		HTTP: shared.HTTPBinding{Method: shared.MethodGet, Path: "/pet/{id}"},
	}
	EnsureDescription(&empty)
	want := "GET /pet/{id} — Executes get_pet"
	if empty.Description != want {
		t.Fatalf("got %q, want %q", empty.Description, want)
	}
	if empty.DescriptionSource != shared.DescriptionSynthesized {
		t.Fatalf("source = %q, want synthesized", empty.DescriptionSource)
	}

	ws := shared.ToolSpec{
		Name:              "x",
		Description:       "   ",
		DescriptionSource: shared.DescriptionCurated,
		HTTP:              shared.HTTPBinding{Method: shared.MethodPost, Path: "/x"},
	}
	EnsureDescription(&ws)
	if ws.Description != "POST /x — Executes x" || ws.DescriptionSource != shared.DescriptionSynthesized {
		t.Fatalf("whitespace description not synthesized: %+v", ws)
	}

	EnsureDescription(nil)
}

func TestSynthesizeInstructions(t *testing.T) {
	ir := &shared.IR{
		API: shared.APIInfo{
			Name:        "petstore-mini-mcp",
			Title:       "Petstore Mini MCP",
			Description: "Un subconjunto de Petstore.",
		},
		Auth: []shared.AuthScheme{{ID: "a", EnvVar: "PETSTORE_API_KEY"}, {ID: "b", EnvVar: "PETSTORE_API_KEY"}},
		Tools: []shared.ToolSpec{
			{Name: "find_pets", Group: "pet", Annotations: shared.ToolAnnotations{ReadOnlyHint: true}},
			{Name: "delete_pet", Group: "pet", Annotations: shared.ToolAnnotations{DestructiveHint: true}},
			{Name: "get_inventory", Group: "store"},
		},
	}
	got := SynthesizeInstructions(ir)
	for _, want := range []string{
		"Petstore Mini MCP",
		"Un subconjunto de Petstore.",
		"pet (find_pets, delete_pet)",
		"store (get_inventory)",
		"PETSTORE_API_KEY",
		"delete_pet",
		"destructiveHint: true",
		"readOnlyHint: true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "PETSTORE_API_KEY") != 1 {
		t.Errorf("env var should appear exactly once:\n%s", got)
	}
	if got != SynthesizeInstructions(ir) {
		t.Fatal("instructions must be deterministic")
	}
	if got := SynthesizeInstructions(nil); got != "" {
		t.Fatalf("nil IR should yield empty instructions, got %q", got)
	}

	noAuthNoDestructive := &shared.IR{
		API: shared.APIInfo{Name: "simple-mcp", Title: "Simple"},
		Tools: []shared.ToolSpec{
			{Name: "get_thing", Group: "things", Annotations: shared.ToolAnnotations{ReadOnlyHint: true}},
		},
	}
	simple := SynthesizeInstructions(noAuthNoDestructive)
	if strings.Contains(simple, "Variables de entorno") {
		t.Errorf("unexpected auth warning: %s", simple)
	}
	if strings.Contains(simple, "destructiveHint") || strings.Contains(simple, "confirmación") {
		t.Errorf("unexpected destructive warning: %s", simple)
	}
	if !strings.Contains(simple, "things (get_thing)") {
		t.Errorf("missing group map: %s", simple)
	}
}
