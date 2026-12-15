package stdlib

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetectRequiresNetHTTPRoutesAndSkipsFrameworkDependencies(t *testing.T) {
	a := NewAnalyzer()
	ctx := context.Background()
	noMod := t.TempDir()
	if got, err := a.Detect(ctx, noMod); err != nil || got {
		t.Fatalf("Detect without go.mod = %v, %v; want false, nil", got, err)
	}
	for name, files := range map[string]map[string]string{
		"library":        {"go.mod": "module example.com/lib\n\ngo 1.22\n", "lib.go": "package lib\nfunc Value() int { return 1 }\n"},
		"chi dependency": {"go.mod": "module example.com/api\n\ngo 1.22\nrequire github.com/go-chi/chi/v5 v5.1.0\n", "main.go": "package main\nimport \"net/http\"\nfunc main(){ http.HandleFunc(\"/x\", func(http.ResponseWriter,*http.Request){}) }\n"},
		"gin dependency": {"go.mod": "module example.com/api\n\ngo 1.22\nrequire github.com/gin-gonic/gin v1.10.0\n", "main.go": "package main\nimport \"net/http\"\nfunc main(){ http.HandleFunc(\"/x\", func(http.ResponseWriter,*http.Request){}) }\n"},
	} {
		dir := t.TempDir()
		writeFiles(t, dir, files)
		got, err := a.Detect(ctx, dir)
		if err != nil || got {
			t.Errorf("Detect(%s) = %v, %v; want false, nil", name, got, err)
		}
	}
	for _, mod := range []string{"github.com/labstack/echo", "github.com/gofiber/fiber"} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{
			"go.mod":  "module example.com/api\n\ngo 1.22\nrequire " + mod + " v1.0.0\n",
			"main.go": "package main\nimport \"net/http\"\nfunc main(){ http.HandleFunc(\"/x\", func(http.ResponseWriter,*http.Request){}) }\n",
		})
		if got, err := a.Detect(ctx, dir); err != nil || got {
			t.Errorf("Detect(%s dependency) = %v, %v; want false, nil", mod, got, err)
		}
	}
}

func TestAnalyzeFixtureProducesDeterministicValidatedIR(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixed }))
	root := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-stdlib")
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	detected, err := a.Detect(context.Background(), root)
	if err != nil || !detected {
		t.Fatalf("Detect fixture = %v, %v; want true, nil", detected, err)
	}
	first, err := a.Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze fixture: %v", err)
	}
	second, err := a.Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze fixture again: %v", err)
	}
	if first.IRVersion != shared.IRVersion || first.Source.Type != shared.SourceLocal || first.Source.SpecFormat != shared.SpecGoAST || first.Source.Framework != "go-stdlib" {
		t.Fatalf("unexpected IR source metadata: %#v", first.Source)
	}
	if diags, err := first.Validate(); err != nil {
		t.Fatalf("Validate: %v (%v)", err, diags)
	}
	if first.GeneratedAt != "2026-12-15T10:30:00Z" || first.API.BaseURL != "http://localhost:8081" {
		t.Fatalf("clock/port not applied: generatedAt=%q baseURL=%q", first.GeneratedAt, first.API.BaseURL)
	}
	if len(first.Tools) != 5 {
		t.Fatalf("got %d tools, want 5", len(first.Tools))
	}
	if !hasAuth(first, "POST", "/api/v1/users") || !hasAuth(first, "DELETE", "/api/v1/users/{id}") {
		t.Fatal("wrapped write handlers should require bearer auth")
	}
	if len(first.Auth) != 1 || first.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("unexpected auth schemes: %#v", first.Auth)
	}
	list := findTool(first, "GET", "/api/v1/users")
	if list == nil || !hasParam(list, shared.ParamInQuery, "page") || !hasParam(list, shared.ParamInQuery, "role") || !hasParam(list, shared.ParamInHeader, "X-Tenant-Id") {
		t.Fatalf("list query params missing: %#v", list)
	}
	get := findTool(first, "GET", "/api/v1/users/{id}")
	if get == nil || !hasParam(get, shared.ParamInPath, "id") || get.DescriptionSource != shared.DescriptionJSDoc {
		t.Fatalf("path binding or Go doc missing: %#v", get)
	}
	create := findTool(first, "POST", "/api/v1/users")
	bodyBinding, ok := create.BodyBinding()
	if !ok {
		t.Fatal("create tool missing JSON body binding")
	}
	body := create.InputSchema.Properties[bodyBinding.ArgName]
	if body == nil || body.Type != shared.TypeObject || body.Properties["name"] == nil || body.Properties["name"].Type != shared.TypeString {
		t.Fatalf("request body schema not resolved: %#v", body)
	}
	if !body.IsRequired("name") || !body.IsRequired("email") {
		t.Fatalf("validate required tags not reflected: %#v", body.Required)
	}
	if create.DescriptionSource != shared.DescriptionJSDoc {
		t.Fatalf("expected handler Go doc source, got %q", create.DescriptionSource)
	}
	firstJSON, _ := first.MarshalJSON()
	secondJSON, _ := second.MarshalJSON()
	if string(firstJSON) != string(secondJSON) {
		t.Fatal("Analyze output is not deterministic")
	}
}

func TestAnalyzeInfersMethodAndAuthorizationHeader(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod": "module example.com/infer\n\ngo 1.22\n",
		"main.go": `package main
import "net/http"
func main() { http.HandleFunc("/items", items) }
func items(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost { _ = r.Header.Get("Authorization") }
}`,
	})
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ir.Tools) != 1 || ir.Tools[0].HTTP.Method != shared.MethodPost {
		t.Fatalf("method inference failed: %#v", ir.Tools)
	}
	if len(ir.Auth) != 1 || len(ir.Tools[0].AuthIDs) != 1 {
		t.Fatalf("Authorization header did not infer bearer auth: %#v", ir)
	}
}

func TestDetectDoesNotCaptureGoProjectWithoutRegistrations(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":  "module example.com/empty\n\ngo 1.22\n",
		"main.go": "package main\nfunc main() {}\n",
	})
	if got, err := NewAnalyzer().Detect(context.Background(), dir); err != nil || got {
		t.Fatalf("Detect empty project = %v, %v", got, err)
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

func hasAuth(ir *shared.IR, method, path string) bool {
	t := findTool(ir, method, path)
	return t != nil && len(t.AuthIDs) > 0 && t.AuthIDs[0] == "bearerAuth"
}

func hasParam(tool *shared.ToolSpec, location shared.ParamLocation, wire string) bool {
	for _, binding := range tool.ParamBindings {
		if binding.In == location && binding.WireName == wire {
			return true
		}
	}
	return false
}
