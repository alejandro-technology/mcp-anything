package fastify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetect(t *testing.T) {
	t.Parallel()
	a := NewAnalyzer()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "fastify")
	if ok, err := a.Detect(context.Background(), fixture); err != nil || !ok {
		t.Fatalf("Detect(fastify fixture) = %v, %v; want true", ok, err)
	}

	t.Run("empty directory", func(t *testing.T) {
		dir := t.TempDir()
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(empty) = %v, %v; want false", ok, err)
		}
	})
	t.Run("NestJS takes precedence", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "package.json", `{"dependencies":{"fastify":"^4","@nestjs/core":"^10","@nestjs/common":"^10"}}`)
		writeFixture(t, dir, "src/index.ts", `import Fastify from 'fastify';`)
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(NestJS project) = %v, %v; want false", ok, err)
		}
	})
	t.Run("Express project", func(t *testing.T) {
		dir := t.TempDir()
		writeFixture(t, dir, "package.json", `{"dependencies":{"express":"^4"}}`)
		writeFixture(t, dir, "src/index.js", `const app = require('express')();`)
		if ok, err := a.Detect(context.Background(), dir); err != nil || ok {
			t.Fatalf("Detect(Express project) = %v, %v; want false", ok, err)
		}
	})
}

func TestAnalyzeFastifyFixture(t *testing.T) {
	t.Parallel()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "fastify")
	fixed := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixed }))
	ir, err := a.Analyze(context.Background(), fixture)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("IR v1.0 validation failed: %v (diagnostics=%+v)", err, diags)
	}
	if ir.IRVersion != shared.IRVersion || ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecTSAST || ir.Source.Framework != "fastify" {
		t.Fatalf("unexpected source or IR version: version=%s source=%+v", ir.IRVersion, ir.Source)
	}
	if ir.API.BaseURL != "http://localhost:3100" {
		t.Fatalf("baseUrl = %q, want http://localhost:3100", ir.API.BaseURL)
	}
	if got := strings.Join(ir.Groups(), ","); got != "health,products" {
		t.Fatalf("groups = %q, want health,products", got)
	}
	byRoute := map[string]shared.ToolSpec{}
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, path := range []string{"GET /api/v1/products", "GET /api/v1/products/{id}", "POST /api/v1/products", "DELETE /api/v1/products/{id}", "GET /health"} {
		if _, ok := byRoute[path]; !ok {
			t.Errorf("missing route %q; got %v", path, routeKeys(byRoute))
		}
	}

	list := byRoute["GET /api/v1/products"]
	if list.InputSchema.Properties["limit"] == nil || list.InputSchema.Properties["limit"].Type != shared.TypeInteger || !list.InputSchema.IsRequired("limit") {
		t.Errorf("querystring schema did not expand required integer limit: %+v", list.InputSchema)
	}
	if list.DescriptionSource != shared.DescriptionJSDoc || !strings.Contains(list.Description, "List products") {
		t.Errorf("list route JSDoc not preserved: source=%q description=%q", list.DescriptionSource, list.Description)
	}
	getOne := byRoute["GET /api/v1/products/{id}"]
	if getOne.InputSchema.Properties["id"] == nil || getOne.InputSchema.Properties["id"].Type != shared.TypeString {
		t.Errorf("path params schema missing: %+v", getOne.InputSchema)
	}
	create := byRoute["POST /api/v1/products"]
	body := create.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject || body.Properties["name"] == nil || body.Properties["price"] == nil || !create.InputSchema.IsRequired("body") {
		t.Errorf("body JSON schema missing or not required: %+v", create.InputSchema)
	}
	if len(create.AuthIDs) != 1 || create.AuthIDs[0] != "bearerAuth" {
		t.Errorf("POST route auth = %v, want bearerAuth", create.AuthIDs)
	}
	delete := byRoute["DELETE /api/v1/products/{id}"]
	if !delete.Annotations.DestructiveHint || len(delete.AuthIDs) != 1 || delete.AuthIDs[0] != "bearerAuth" {
		t.Errorf("DELETE full route should be destructive and protected: %+v", delete)
	}
	if getOne.DescriptionSource != shared.DescriptionJSDoc || delete.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("JSDoc sources not retained: get=%q delete=%q", getOne.DescriptionSource, delete.DescriptionSource)
	}
	if health := byRoute["GET /health"]; health.DescriptionSource != shared.DescriptionJSDoc || health.Group != "health" {
		t.Errorf("health route metadata is wrong: %+v", health)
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
		t.Fatalf("output is not deterministic across runs")
	}
}

func TestAnalyzeInlinePluginAndTypeScriptGenerics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFixture(t, dir, "package.json", `{"name":"inline-api","version":"1.0.0","dependencies":{"fastify":"^4"}}`)
	writeFixture(t, dir, "src/index.ts", `
import Fastify from 'fastify';
const app = Fastify();
app.register(async (instance) => {
  instance.register(async (server) => {
    /** Nested route docs. */
	    server.post<{ Params: { id: string }; Querystring: { page?: number }; Body: { title: string }; Headers: { 'x-mode'?: string } }>('/items/:id', async () => ({}));
  }, { prefix: '/nested' });
}, { prefix: '/api' });
app.listen({ port: 3200 });
`)
	if ok, err := NewAnalyzer().Detect(context.Background(), dir); err != nil || !ok {
		t.Fatalf("Detect() = %v, %v; want true", ok, err)
	}
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if ir.API.BaseURL != "http://localhost:3200" || len(ir.Tools) != 1 {
		t.Fatalf("unexpected API metadata or routes: base=%s tools=%d", ir.API.BaseURL, len(ir.Tools))
	}
	tool := ir.Tools[0]
	if tool.HTTP.Path != "/api/nested/items/{id}" || tool.HTTP.Method != shared.MethodPost {
		t.Errorf("nested prefix path = %q", tool.HTTP.Path)
	}
	for _, arg := range []string{"id", "page", "x_mode"} {
		if tool.InputSchema.Properties[arg] == nil {
			t.Errorf("generic type property %q missing from schema %+v", arg, tool.InputSchema.Properties)
		}
	}
	if tool.InputSchema.Properties["body"] == nil || !tool.InputSchema.IsRequired("body") {
		t.Errorf("generic Body type missing or not required: %+v", tool.InputSchema)
	}
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func routeKeys(routes map[string]shared.ToolSpec) []string {
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	return keys
}
