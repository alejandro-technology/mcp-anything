package chi

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetectRequiresChiDependency(t *testing.T) {
	a := NewAnalyzer()
	if got, err := a.Detect(context.Background(), t.TempDir()); err != nil || got {
		t.Fatalf("Detect without go.mod = %v, %v; want false, nil", got, err)
	}
	for name, files := range map[string]map[string]string{
		"chi":           {"go.mod": "module example.com/api\n\ngo 1.22\nrequire github.com/go-chi/chi/v5 v5.1.0\n", "main.go": "package main\n"},
		"chi submodule": {"go.mod": "module example.com/api\n\ngo 1.22\nrequire github.com/go-chi/chi/v5/middleware v5.1.0\n", "main.go": "package main\n"},
	} {
		dir := t.TempDir()
		writeFiles(t, dir, files)
		got, err := a.Detect(context.Background(), dir)
		if err != nil || !got {
			t.Errorf("Detect(%s) = %v, %v; want true, nil", name, got, err)
		}
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"go.mod": "module example.com/api\n\ngo 1.22\n", "main.go": "package main\n"})
	if got, err := a.Detect(context.Background(), dir); err != nil || got {
		t.Fatalf("Detect without Chi = %v, %v; want false, nil", got, err)
	}
}

func TestAnalyzeFixtureProducesValidatedDeterministicIR(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixed }))
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "testdata", "go-chi"))
	if err != nil {
		t.Fatal(err)
	}
	detected, err := a.Detect(context.Background(), root)
	if err != nil || !detected {
		t.Fatalf("Detect fixture = %v, %v", detected, err)
	}
	first, err := a.Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze fixture: %v", err)
	}
	second, err := a.Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze fixture again: %v", err)
	}
	if first.IRVersion != shared.IRVersion || first.Source.Type != shared.SourceLocal || first.Source.SpecFormat != shared.SpecGoAST || first.Source.Framework != "chi" {
		t.Fatalf("unexpected IR metadata: %#v", first.Source)
	}
	if diags, err := first.Validate(); err != nil {
		t.Fatalf("Validate: %v (%v)", err, diags)
	}
	if first.GeneratedAt != "2026-12-15T11:00:00Z" || first.API.BaseURL != "http://localhost:8082" {
		t.Fatalf("clock/port not applied: %q %q", first.GeneratedAt, first.API.BaseURL)
	}
	if len(first.Tools) != 5 {
		t.Fatalf("got %d tools, want 5: %#v", len(first.Tools), first.Tools)
	}
	if findTool(first, "GET", "/api/v1/books") == nil || findTool(first, "GET", "/api/v1/books/{id}") == nil || findTool(first, "GET", "/health") == nil {
		t.Fatalf("nested route prefixes not applied: %#v", first.Tools)
	}
	list := findTool(first, "GET", "/api/v1/books")
	if !hasParam(list, shared.ParamInQuery, "page") || !hasParam(list, shared.ParamInHeader, "X-Tenant-Id") {
		t.Fatalf("query parameter not detected: %#v", list.ParamBindings)
	}
	get := findTool(first, "GET", "/api/v1/books/{id}")
	if !hasParam(get, shared.ParamInPath, "id") || get.DescriptionSource != shared.DescriptionJSDoc {
		t.Fatalf("path parameter or JSDoc missing: %#v", get)
	}
	create := findTool(first, "POST", "/api/v1/books")
	if create == nil || len(create.AuthIDs) != 1 || create.DescriptionSource != shared.DescriptionJSDoc {
		t.Fatalf("create endpoint auth/docs missing: %#v", create)
	}
	bodyBinding, ok := create.BodyBinding()
	if !ok {
		t.Fatal("create endpoint missing body binding")
	}
	body := create.InputSchema.Properties[bodyBinding.ArgName]
	if body == nil || body.Type != shared.TypeObject || body.Properties["title"] == nil || !body.IsRequired("title") || !body.IsRequired("author") {
		t.Fatalf("body schema/validation tags missing: %#v", body)
	}
	if len(first.Auth) != 1 || first.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("unexpected auth schemes: %#v", first.Auth)
	}
	if !hasAuth(first, "DELETE", "/api/v1/books/{id}") {
		t.Fatal("With(requireAuth) delete route missing auth")
	}
	b1, _ := first.MarshalJSON()
	b2, _ := second.MarshalJSON()
	if string(b1) != string(b2) {
		t.Fatal("Analyze output is not deterministic")
	}
}

func TestAnalyzeMountMethodAndScopedGroupMiddleware(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example.com/chimount\n\ngo 1.22\nrequire github.com/go-chi/chi/v5 v5.1.0\n",
		"main.go": `package main
import (
	"net/http"
	"github.com/go-chi/chi/v5"
)
func main() {
	r := chi.NewRouter()
	r.Mount("/books", booksRouter())
	r.Group(func(r chi.Router) {
		r.Use(requireAuth)
		r.Method("PATCH", "/secure/{id:[0-9]+}", patch)
	})
	_ = http.ListenAndServe(":8090", r)
}
func booksRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/{id}", get)
	return r
}
func get(http.ResponseWriter, *http.Request) {}
func patch(http.ResponseWriter, *http.Request) {}
func requireAuth(next http.Handler) http.Handler { return next }
`,
	})
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ir.Tools) != 2 {
		t.Fatalf("got %d tools, want mounted and Method routes: %#v", len(ir.Tools), ir.Tools)
	}
	if findTool(ir, "GET", "/books/{id}") == nil {
		t.Fatalf("Mount helper route not prefixed: %#v", ir.Tools)
	}
	secured := findTool(ir, "PATCH", "/secure/{id}")
	if secured == nil || len(secured.AuthIDs) != 1 {
		t.Fatalf("group middleware/method route missing: %#v", secured)
	}
	if ir.API.BaseURL != "http://localhost:8090" {
		t.Fatalf("port detection failed: %s", ir.API.BaseURL)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func findTool(ir *shared.IR, method, path string) *shared.ToolSpec {
	for i := range ir.Tools {
		if string(ir.Tools[i].HTTP.Method) == method && ir.Tools[i].HTTP.Path == path {
			return &ir.Tools[i]
		}
	}
	return nil
}

func hasParam(tool *shared.ToolSpec, location shared.ParamLocation, wire string) bool {
	for _, binding := range tool.ParamBindings {
		if binding.In == location && binding.WireName == wire {
			return true
		}
	}
	return false
}

func hasAuth(ir *shared.IR, method, path string) bool {
	t := findTool(ir, method, path)
	return t != nil && len(t.AuthIDs) > 0 && t.AuthIDs[0] == "bearerAuth"
}
