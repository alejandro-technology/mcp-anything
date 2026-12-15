package application

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func loadReferenceIR(t *testing.T) *shared.IR {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "reference", "petstore-mini-mcp", "mcp-anything.ir.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read reference IR: %v", err)
	}
	ir, diags, err := shared.Unmarshal(data)
	if err != nil {
		t.Fatalf("unmarshal reference IR: %v %v", err, diags)
	}
	return ir
}

func snapshot(t *testing.T, ir *shared.IR) []byte {
	t.Helper()
	b, err := json.Marshal(ir)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return b
}

func hasCode(diags shared.Diagnostics, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func refPtr(v shared.HTTPMethod, path, group, name, desc string) shared.ToolSpec {
	src := shared.DescriptionSpec
	if desc == "" {
		src = shared.DescriptionSynthesized
	}
	return shared.ToolSpec{
		Name:              name,
		Group:             group,
		Description:       desc,
		DescriptionSource: src,
		HTTP:              shared.HTTPBinding{Method: v, Path: path},
		InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
	}
}

func baseIR(t *testing.T, tools ...shared.ToolSpec) *shared.IR {
	t.Helper()
	return &shared.IR{
		IRVersion:   shared.IRVersion,
		GeneratedAt: "2026-12-15T12:00:00Z",
		Source: shared.SourceInfo{
			Type:       shared.SourceHTTPOpenAPI,
			Location:   "https://example.com/openapi.json",
			SpecFormat: shared.SpecOpenAPI30,
		},
		API: shared.APIInfo{
			Name:               "test-api",
			Title:              "Test API",
			Version:            "1.0.0",
			BaseURL:            "https://example.com/v1",
			Description:        "Test API description",
			Instructions:       "old instructions",
			InstructionsSource: shared.InstructionsSynthesized,
		},
		Tools:    tools,
		Warnings: shared.Diagnostics{},
	}
}

func TestCurateReferenceIR(t *testing.T) {
	ref := loadReferenceIR(t)
	before := snapshot(t, ref)

	uc := NewCurateIRUseCase()
	curated, diags, err := uc.Execute(context.Background(), ref, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v (diags=%v)", err, diags)
	}
	if curated == ref {
		t.Fatal("must return a clone, not the input pointer")
	}
	if after := snapshot(t, ref); string(after) != string(before) {
		t.Fatal("input IR was mutated")
	}
	if len(curated.Tools) != len(ref.Tools) {
		t.Fatalf("expected %d tools, got %d", len(ref.Tools), len(curated.Tools))
	}
	for i, tl := range curated.Tools {
		if tl.Name != ref.Tools[i].Name {
			t.Errorf("tool %d name = %q, want %q", i, tl.Name, ref.Tools[i].Name)
		}
		if tl.Group != ref.Tools[i].Group {
			t.Errorf("tool %d group = %q, want %q", i, tl.Group, ref.Tools[i].Group)
		}
		if tl.Description != ref.Tools[i].Description {
			t.Errorf("tool %d description changed", i)
		}
		if tl.Annotations != ref.Tools[i].Annotations {
			t.Errorf("tool %d annotations changed", i)
		}
	}
	if len(curated.Auth) != 1 || curated.Auth[0].ID != "api_key" {
		t.Fatalf("auth should be kept: %+v", curated.Auth)
	}
	if curated.API.InstructionsSource != shared.InstructionsSynthesized {
		t.Fatalf("instructionsSource = %q", curated.API.InstructionsSource)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected error diagnostics: %v", diags)
	}
}

func TestCurateOverridesAndAPINameNormalization(t *testing.T) {
	ref := loadReferenceIR(t)
	uc := NewCurateIRUseCase()
	curated, _, err := uc.Execute(context.Background(), ref, domain.FilterOptions{
		BaseURLOverride: "https://api.example.com/v2",
		NameOverride:    "My Petstore!!",
		TitleOverride:   "Custom Title",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if curated.API.BaseURL != "https://api.example.com/v2" {
		t.Errorf("baseUrl = %q", curated.API.BaseURL)
	}
	if curated.API.Name != "my-petstore" {
		t.Errorf("name = %q, want my-petstore", curated.API.Name)
	}
	if curated.API.Title != "Custom Title" {
		t.Errorf("title = %q", curated.API.Title)
	}
}

func TestCurateFilterPrunesAuth(t *testing.T) {
	ref := loadReferenceIR(t)
	uc := NewCurateIRUseCase()
	curated, diags, err := uc.Execute(context.Background(), ref, domain.FilterOptions{
		Include: []string{"pet"},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(curated.Tools) != 4 {
		t.Fatalf("expected 4 pet tools, got %d", len(curated.Tools))
	}
	for _, tl := range curated.Tools {
		if tl.Group != "pet" {
			t.Errorf("non-pet tool kept: %+v", tl)
		}
	}
	if len(curated.Auth) != 0 {
		t.Fatalf("unreferenced auth should be pruned, got %+v", curated.Auth)
	}
	if diags.HasErrors() {
		t.Fatalf("unexpected errors: %v", diags)
	}
}

func TestCurateReadOnlyFilterAndNoToolsWarning(t *testing.T) {
	ref := loadReferenceIR(t)
	uc := NewCurateIRUseCase()
	curated, _, err := uc.Execute(context.Background(), ref, domain.FilterOptions{ReadOnly: true})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, tl := range curated.Tools {
		if !tl.HTTP.Method.IsSafe() {
			t.Errorf("non read-only tool kept: %+v", tl)
		}
	}

	empty, diags, err := uc.Execute(context.Background(), ref, domain.FilterOptions{Exclude: []string{"**"}})
	if err != nil {
		t.Fatalf("Execute with everything excluded: %v", err)
	}
	if len(empty.Tools) != 0 {
		t.Fatalf("expected no tools, got %d", len(empty.Tools))
	}
	if len(empty.Auth) != 0 {
		t.Fatalf("expected auth pruned, got %+v", empty.Auth)
	}
	if !hasCode(diags, shared.CodeNoTools) {
		t.Fatalf("expected CodeNoTools diagnostic, got %v", diags)
	}
}

func TestCurateNormalizesNamesGroupsDescriptionsAndAnnotations(t *testing.T) {
	tools := []shared.ToolSpec{
		{
			Name:        "findUsersByName",
			Group:       "User Management",
			HTTP:        shared.HTTPBinding{Method: shared.MethodGet, Path: "/users"},
			InputSchema: shared.SchemaNode{Type: shared.TypeObject},
		},
		{
			Name:  "",
			Group: "{id}",
			HTTP:  shared.HTTPBinding{Method: shared.MethodGet, Path: "/users/{id}/orders"},
			InputSchema: shared.SchemaNode{
				Type:       shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeString}},
				Required:   []string{"id"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "id", In: shared.ParamInPath, WireName: "id"}},
		},
		{
			Name:  "deleteUser",
			Group: "user-management",
			HTTP:  shared.HTTPBinding{Method: shared.MethodDelete, Path: "/users/{id}"},
			InputSchema: shared.SchemaNode{
				Type:       shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeString}},
				Required:   []string{"id"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "id", In: shared.ParamInPath, WireName: "id"}},
		},
		{
			Name:              "alreadyCurated",
			Group:             "users",
			Description:       "Annotated by a human",
			DescriptionSource: shared.DescriptionCurated,
			HTTP:              shared.HTTPBinding{Method: shared.MethodPost, Path: "/users"},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       shared.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: true},
		},
	}
	ir := baseIR(t, tools...)
	uc := NewCurateIRUseCase()
	curated, _, err := uc.Execute(context.Background(), ir, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if got := curated.Tools[0]; got.Name != "find_users_by_name" || got.Group != "user-management" {
		t.Errorf("tool0 = %+v", got)
	}
	if got := curated.Tools[0]; got.Description != "GET /users — Executes find_users_by_name" || got.DescriptionSource != shared.DescriptionSynthesized {
		t.Errorf("tool0 description = %q / %q", got.Description, got.DescriptionSource)
	}
	if got := curated.Tools[0]; got.Annotations != domain.InferAnnotations(shared.MethodGet) {
		t.Errorf("tool0 annotations = %+v", got.Annotations)
	}

	if got := curated.Tools[1]; got.Name != "get_users_by_id_orders" {
		t.Errorf("tool1 name = %q", got.Name)
	}
	if got := curated.Tools[1]; got.Group != "users" {
		t.Errorf("tool1 group = %q", got.Group)
	}

	deleteTool := curated.Tools[2]
	if deleteTool.Name != "delete_user" || deleteTool.Annotations != domain.InferAnnotations(shared.MethodDelete) {
		t.Errorf("tool2 = %+v", deleteTool)
	}
	if !deleteTool.Annotations.DestructiveHint {
		t.Error("DELETE must be destructive")
	}

	curatedTool := curated.Tools[3]
	if curatedTool.Description != "Annotated by a human" || curatedTool.DescriptionSource != shared.DescriptionCurated {
		t.Errorf("curated description not preserved: %+v", curatedTool)
	}
	if curatedTool.Annotations != domain.InferAnnotations(shared.MethodPost) {
		t.Errorf("inconsistent POST annotations should be inferred, got %+v", curatedTool.Annotations)
	}
}

func TestCuratePreservesConsistentAnnotations(t *testing.T) {
	tools := []shared.ToolSpec{
		{
			Name:        "get_thing",
			Group:       "things",
			HTTP:        shared.HTTPBinding{Method: shared.MethodGet, Path: "/things"},
			InputSchema: shared.SchemaNode{Type: shared.TypeObject},
			// Consistent curated annotation (read-only true, destructive false) with a tweak.
			Annotations: shared.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: false, OpenWorldHint: false},
		},
		{
			Name:        "create_thing",
			Group:       "things",
			HTTP:        shared.HTTPBinding{Method: shared.MethodPost, Path: "/things"},
			InputSchema: shared.SchemaNode{Type: shared.TypeObject},
			// Curated conservative destructive hint on POST (consistent: not read-only).
			Annotations: shared.ToolAnnotations{DestructiveHint: true, OpenWorldHint: true},
		},
	}
	ir := baseIR(t, tools...)
	curated, _, err := NewCurateIRUseCase().Execute(context.Background(), ir, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if curated.Tools[0].Annotations != tools[0].Annotations {
		t.Errorf("consistent GET annotations not preserved: %+v", curated.Tools[0].Annotations)
	}
	if curated.Tools[1].Annotations != tools[1].Annotations {
		t.Errorf("consistent POST annotations not preserved: %+v", curated.Tools[1].Annotations)
	}
}

func TestCurateNameCollisionWarning(t *testing.T) {
	tools := []shared.ToolSpec{
		refPtr(shared.MethodGet, "/users", "users", "get_users", "a"),
		refPtr(shared.MethodGet, "/users", "users", "get_users", "b"),
		refPtr(shared.MethodGet, "/users", "users", "get_users", "c"),
	}
	ir := baseIR(t, tools...)
	curated, diags, err := NewCurateIRUseCase().Execute(context.Background(), ir, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if curated.Tools[0].Name != "get_users" {
		t.Errorf("first name = %q", curated.Tools[0].Name)
	}
	if curated.Tools[1].Name != "users_get_users" {
		t.Errorf("second name = %q", curated.Tools[1].Name)
	}
	if curated.Tools[2].Name != "get_users_2" {
		t.Errorf("third name = %q", curated.Tools[2].Name)
	}
	if !hasCode(diags, shared.CodeNameCollision) {
		t.Fatalf("expected CodeNameCollision diagnostic, got %v", diags)
	}
	if !hasCode(curated.Warnings, shared.CodeNameCollision) {
		t.Fatalf("expected warning stored in IR, got %v", curated.Warnings)
	}
	// Names must be unique and valid.
	seen := map[string]bool{}
	for _, tl := range curated.Tools {
		if seen[tl.Name] {
			t.Fatalf("duplicate name %q", tl.Name)
		}
		seen[tl.Name] = true
		if !shared.ToolNamePattern.MatchString(tl.Name) {
			t.Fatalf("invalid name %q", tl.Name)
		}
	}
}

func TestCurateTruncatedNameWarning(t *testing.T) {
	long := strings.Repeat("a", 70)
	ir := baseIR(t, refPtr(shared.MethodGet, "/x", "x", long, "desc"))
	curated, diags, err := NewCurateIRUseCase().Execute(context.Background(), ir, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	name := curated.Tools[0].Name
	if len(name) != domain.MaxToolNameLength {
		t.Fatalf("len = %d", len(name))
	}
	if !hasCode(diags, shared.CodeNameTruncated) {
		t.Fatalf("expected CodeNameTruncated in diagnostics: %v", diags)
	}
	if !hasCode(curated.Warnings, shared.CodeNameTruncated) {
		t.Fatalf("expected CodeNameTruncated in IR warnings: %v", curated.Warnings)
	}
}

func TestCurateInstructionsPreservationAndSynthesis(t *testing.T) {
	ir := baseIR(t, refPtr(shared.MethodGet, "/things", "things", "get_things", "desc"))
	ir.API.Instructions = "Custom curated instructions"
	ir.API.InstructionsSource = shared.InstructionsCurated
	curated, _, err := NewCurateIRUseCase().Execute(context.Background(), ir, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if curated.API.Instructions != "Custom curated instructions" || curated.API.InstructionsSource != shared.InstructionsCurated {
		t.Fatalf("curated instructions not preserved: %q / %q", curated.API.Instructions, curated.API.InstructionsSource)
	}

	// Curated source with empty body must be synthesized.
	ir2 := baseIR(t, refPtr(shared.MethodGet, "/things", "things", "get_things", "desc"))
	ir2.API.Instructions = "   "
	ir2.API.InstructionsSource = shared.InstructionsCurated
	curated2, _, err := NewCurateIRUseCase().Execute(context.Background(), ir2, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if curated2.API.InstructionsSource != shared.InstructionsSynthesized {
		t.Fatalf("empty curated instructions should be synthesized, got %q", curated2.API.InstructionsSource)
	}
	if !strings.Contains(curated2.API.Instructions, "get_things") || !strings.Contains(curated2.API.Instructions, "Test API") {
		t.Fatalf("synthesized instructions missing content: %q", curated2.API.Instructions)
	}

	// Synthesized instructions include destructive warning for DELETE.
	ir3 := baseIR(t, refPtr(shared.MethodDelete, "/things", "things", "delete_thing", "desc"))
	curated3, _, err := NewCurateIRUseCase().Execute(context.Background(), ir3, domain.FilterOptions{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(curated3.API.Instructions, "destructiveHint: true") || !strings.Contains(curated3.API.Instructions, "delete_thing") {
		t.Fatalf("missing destructive guidance: %q", curated3.API.Instructions)
	}
}

func TestCurateValidationFailureAndNilInput(t *testing.T) {
	ref := loadReferenceIR(t)
	curated, diags, err := NewCurateIRUseCase().Execute(context.Background(), ref, domain.FilterOptions{
		BaseURLOverride: "not-a-url",
	})
	if err == nil {
		t.Fatal("expected validation error")
	}
	if !errors.Is(err, shared.ErrInvalidIR) {
		t.Fatalf("error kind = %v, want invalid_ir", err)
	}
	if curated == nil {
		t.Fatal("curated IR should still be returned")
	}
	if !diags.HasErrors() {
		t.Fatalf("expected error diagnostics, got %v", diags)
	}

	res, diags, err := NewCurateIRUseCase().Execute(context.Background(), nil, domain.FilterOptions{})
	if err == nil || res != nil {
		t.Fatalf("nil input should error, got res=%v err=%v", res, err)
	}
	if !errors.Is(err, shared.ErrInvalidInput) {
		t.Fatalf("nil input error kind = %v, want invalid_input", err)
	}
	if !diags.HasErrors() {
		t.Fatalf("expected diagnostics, got %v", diags)
	}
}

func TestCurateCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := NewCurateIRUseCase().Execute(ctx, baseIR(t), domain.FilterOptions{})
	if err == nil {
		t.Fatal("expected error on canceled context")
	}
}

func TestCurateDeterministic(t *testing.T) {
	ref := loadReferenceIR(t)
	uc := NewCurateIRUseCase()
	a, _, err := uc.Execute(context.Background(), ref, domain.FilterOptions{Include: []string{"**"}})
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	b, _, err := uc.Execute(context.Background(), ref, domain.FilterOptions{Include: []string{"**"}})
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("curation must be deterministic")
	}
	ma, _, err := shared.Marshal(a)
	if err != nil {
		t.Fatalf("marshal a: %v", err)
	}
	mb, _, err := shared.Marshal(b)
	if err != nil {
		t.Fatalf("marshal b: %v", err)
	}
	if string(ma) != string(mb) {
		t.Fatal("serialized output must be deterministic")
	}
}
