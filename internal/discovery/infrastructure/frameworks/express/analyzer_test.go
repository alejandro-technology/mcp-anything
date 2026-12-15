package express

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetect(t *testing.T) {
	t.Parallel()
	a := NewAnalyzer()
	if a.Name() != "express" {
		t.Fatalf("Name() = %q, want express", a.Name())
	}
	if ok, err := a.Detect(context.Background(), filepath.Join("..", "..", "..", "..", "..", "testdata", "express")); err != nil || !ok {
		t.Fatalf("Detect(fixture) = %v, %v; want true, nil", ok, err)
	}

	t.Run("empty directory", func(t *testing.T) {
		dir := t.TempDir()
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(empty) = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("NestJS wins over Express dependency", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"dependencies":{"express":"^4","@nestjs/core":"^10"}}`)
		writeFile(t, dir, "src/index.ts", `export const ready = true;`)
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(NestJS) = %v, %v; want false, nil", ok, err)
		}
	})
	t.Run("Express without source", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"dependencies":{"express":"^4"}}`)
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(no source) = %v, %v; want false, nil", ok, err)
		}
	})
}

func TestAnalyzeExpressFixture(t *testing.T) {
	t.Parallel()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "express")
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixedNow }))
	ir, err := a.Analyze(context.Background(), fixture)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("IR validation failed: %v (diagnostics: %+v)", err, diags)
	}
	if ir.IRVersion != shared.IRVersion {
		t.Fatalf("irVersion = %q, want %q", ir.IRVersion, shared.IRVersion)
	}
	if ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecTSAST || ir.Source.Framework != "express" {
		t.Fatalf("unexpected source metadata: %+v", ir.Source)
	}
	if ir.API.BaseURL != "http://localhost:4000" {
		t.Fatalf("baseUrl = %q, want http://localhost:4000", ir.API.BaseURL)
	}
	if len(ir.Tools) != 6 {
		t.Fatalf("expected six route tools, got %d: %+v", len(ir.Tools), ir.Tools)
	}
	groups := map[string]bool{}
	for _, group := range ir.Groups() {
		groups[group] = true
	}
	if !groups["tasks"] || !groups["health"] || len(groups) != 2 {
		t.Fatalf("groups = %v, want tasks and health", ir.Groups())
	}
	byRoute := make(map[string]shared.ToolSpec)
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, key := range []string{
		"GET /api/v1/tasks", "GET /api/v1/tasks/{id}", "POST /api/v1/tasks",
		"PATCH /api/v1/tasks/{id}", "DELETE /api/v1/tasks/{id}", "GET /health",
	} {
		if _, ok := byRoute[key]; !ok {
			t.Errorf("missing route %q; got %v", key, routeKeys(ir.Tools))
		}
	}
	for _, key := range []string{"GET /api/v1/tasks/{id}", "PATCH /api/v1/tasks/{id}", "DELETE /api/v1/tasks/{id}"} {
		tool := byRoute[key]
		if !hasBinding(tool, shared.ParamInPath, "id") || !tool.InputSchema.IsRequired("id") {
			t.Errorf("%s must bind required path parameter id: bindings=%+v schema=%+v", key, tool.ParamBindings, tool.InputSchema)
		}
	}
	if len(ir.Auth) != 1 || ir.Auth[0].ID != "bearerAuth" || ir.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("expected bearer auth scheme, got %+v", ir.Auth)
	}
	for _, path := range []string{"/api/v1/tasks", "/api/v1/tasks/{id}"} {
		for _, method := range []shared.HTTPMethod{shared.MethodGet, shared.MethodPost, shared.MethodPatch, shared.MethodDelete} {
			if tool, ok := byRoute[string(method)+" "+path]; ok && (len(tool.AuthIDs) != 1 || tool.AuthIDs[0] != "bearerAuth") {
				t.Errorf("%s %s authIds = %v", method, path, tool.AuthIDs)
			}
		}
	}
	if health := byRoute["GET /health"]; len(health.AuthIDs) != 0 {
		t.Errorf("health route must be public, authIds = %v", health.AuthIDs)
	}
	list := byRoute["GET /api/v1/tasks"]
	for _, name := range []string{"page", "limit", "status"} {
		if list.InputSchema.Properties[name] == nil {
			t.Errorf("list route missing query property %q: %+v", name, list.InputSchema.Properties)
		}
	}
	if !hasBinding(list, shared.ParamInQuery, "page") || !hasBinding(list, shared.ParamInQuery, "limit") {
		t.Errorf("list route missing query bindings: %+v", list.ParamBindings)
	}
	createBody := byRoute["POST /api/v1/tasks"].InputSchema.Properties["body"]
	if createBody == nil || createBody.Type != shared.TypeObject {
		t.Fatalf("create route body schema = %+v, want object", createBody)
	}
	title := createBody.Properties["title"]
	if title == nil || title.Type != shared.TypeString || title.MinLength == nil || *title.MinLength != 3 || title.MaxLength == nil || *title.MaxLength != 120 {
		t.Errorf("unexpected title constraints: %+v", title)
	}
	if !createBody.IsRequired("title") {
		t.Errorf("CreateTaskSchema.title should be required: %+v", createBody.Required)
	}
	if createBody.Properties["priority"] == nil || len(createBody.Properties["priority"].Enum) != 3 {
		t.Errorf("priority enum missing: %+v", createBody.Properties["priority"])
	}
	updateBody := byRoute["PATCH /api/v1/tasks/{id}"].InputSchema.Properties["body"]
	if updateBody == nil || updateBody.Type != shared.TypeObject || updateBody.Properties["completed"] == nil {
		t.Errorf("UpdateTaskDto body schema missing fields: %+v", updateBody)
	}
	if updateBody != nil && len(updateBody.Required) != 0 {
		t.Errorf("optional UpdateTaskDto fields unexpectedly required: %v", updateBody.Required)
	}
	for _, tool := range ir.Tools {
		if tool.DescriptionSource != shared.DescriptionJSDoc || tool.Description == "" {
			t.Errorf("route %s %s lacks JSDoc description: source=%q desc=%q", tool.HTTP.Method, tool.HTTP.Path, tool.DescriptionSource, tool.Description)
		}
	}
	first, err := json.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	secondIR, err := a.Analyze(context.Background(), fixture)
	if err != nil {
		t.Fatal(err)
	}
	second, err := json.Marshal(secondIR)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("Analyze() output is not deterministic across runs")
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasBinding(tool shared.ToolSpec, loc shared.ParamLocation, wire string) bool {
	for _, binding := range tool.ParamBindings {
		if binding.In == loc && binding.WireName == wire {
			return true
		}
	}
	return false
}

func routeKeys(tools []shared.ToolSpec) []string {
	keys := make([]string, 0, len(tools))
	for _, tool := range tools {
		keys = append(keys, string(tool.HTTP.Method)+" "+tool.HTTP.Path)
	}
	return keys
}
