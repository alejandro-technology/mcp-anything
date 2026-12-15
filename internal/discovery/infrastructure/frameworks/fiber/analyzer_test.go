package fiber

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/token"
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
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-fiber")
	if got, err := a.Detect(context.Background(), fixture); err != nil || !got {
		t.Fatalf("Detect(Fiber fixture) = %v, %v; want true", got, err)
	}
	if got, err := a.Detect(context.Background(), t.TempDir()); err != nil || got {
		t.Fatalf("Detect(empty) = %v, %v; want false", got, err)
	}
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/other\n\ngo 1.22\n\nrequire github.com/gin-gonic/gin v1.10.0\n")
	if got, err := a.Detect(context.Background(), dir); err != nil || got {
		t.Fatalf("Detect(non-Fiber module) = %v, %v; want false", got, err)
	}
}

func TestRouteCallSupportsFiberMethods(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Get", "Post", "Put", "Patch", "Delete", "Head", "Options"} {
		if _, _, ok := routeCall(name, []ast.Expr{ast.NewIdent("path"), ast.NewIdent("handler")}); !ok {
			t.Errorf("routeCall(%q) was not recognized", name)
		}
	}
	args := []ast.Expr{
		&ast.BasicLit{Kind: token.STRING, Value: `"PATCH"`},
		ast.NewIdent("path"),
		ast.NewIdent("handler"),
	}
	method, gotArgs, ok := routeCall("Add", args)
	if !ok || method != shared.MethodPatch || len(gotArgs) != 2 {
		t.Fatalf("routeCall(Add) = %q, %d args, %v; want PATCH, 2 args, true", method, len(gotArgs), ok)
	}
}

func TestAnalyzeFiberFixture(t *testing.T) {
	t.Parallel()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-fiber")
	fixed := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixed }))
	ir, err := a.Analyze(context.Background(), fixture)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("IR v1.0 validation failed: %v (diagnostics=%+v)", err, diags)
	}
	if ir.IRVersion != shared.IRVersion || ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecGoAST || ir.Source.Framework != "fiber" {
		t.Fatalf("unexpected source or IR version: version=%s source=%+v", ir.IRVersion, ir.Source)
	}
	if ir.API.BaseURL != "http://localhost:8085" {
		t.Fatalf("baseUrl = %q, want http://localhost:8085", ir.API.BaseURL)
	}
	if got := strings.Join(ir.Groups(), ","); got != "health,projects" {
		t.Fatalf("groups = %q, want health,projects", got)
	}
	byRoute := make(map[string]shared.ToolSpec)
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, route := range []string{
		"GET /health", "GET /api/v1/projects", "GET /api/v1/projects/{id}",
		"POST /api/v1/projects", "PUT /api/v1/projects/{id}", "DELETE /api/v1/projects/{id}",
	} {
		if _, ok := byRoute[route]; !ok {
			t.Errorf("missing route %q; got %v", route, routeNames(byRoute))
		}
	}

	list := byRoute["GET /api/v1/projects"]
	for name, wantType := range map[string]shared.SchemaType{"status": shared.TypeString, "page": shared.TypeInteger, "archived": shared.TypeBoolean} {
		if prop := list.InputSchema.Properties[name]; prop == nil || prop.Type != wantType {
			t.Errorf("query property %q = %+v, want type %q", name, prop, wantType)
		}
	}
	if list.DescriptionSource != shared.DescriptionJSDoc || !strings.Contains(list.Description, "returns projects") {
		t.Errorf("list JSDoc not preserved: source=%q description=%q", list.DescriptionSource, list.Description)
	}
	get := byRoute["GET /api/v1/projects/{id}"]
	if get.InputSchema.Properties["id"] == nil || get.InputSchema.Properties["id"].Type != shared.TypeString {
		t.Errorf("path parameter missing: %+v", get.InputSchema)
	}
	if len(get.AuthIDs) != 1 || get.AuthIDs[0] != "bearerAuth" {
		t.Errorf("group/Authorization auth = %v, want bearerAuth", get.AuthIDs)
	}
	create := byRoute["POST /api/v1/projects"]
	body := create.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject || !create.InputSchema.IsRequired("body") {
		t.Fatalf("BodyParser schema missing or optional: %+v", create.InputSchema)
	}
	if body.Properties["name"] == nil || !body.IsRequired("name") || body.Properties["name"].MinLength == nil || *body.Properties["name"].MinLength != 3 {
		t.Errorf("validate tags not reflected in name schema: %+v", body.Properties["name"])
	}
	if got := body.Properties["status"].Enum; len(got) != 2 || got[0] != "active" || got[1] != "archived" {
		t.Errorf("status enum = %v, want [active archived]", got)
	}
	for _, route := range []string{"POST /api/v1/projects", "PUT /api/v1/projects/{id}", "DELETE /api/v1/projects/{id}"} {
		if len(byRoute[route].AuthIDs) != 1 || byRoute[route].AuthIDs[0] != "bearerAuth" {
			t.Errorf("route %s did not inherit group auth: %v", route, byRoute[route].AuthIDs)
		}
	}
	if health := byRoute["GET /health"]; health.Group != "health" || health.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("health metadata incorrect: %+v", health)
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
		t.Fatal("output is not deterministic across runs")
	}
}

func TestAnalyzeNestedGroupsAddAndFiberContextParsers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/nested-fiber\n\ngo 1.22\n\nrequire github.com/gofiber/fiber/v2 v2.52.5\n")
	writeFile(t, dir, "main.go", `package main
import "github.com/gofiber/fiber/v2"
func main() {
 app := fiber.New()
 api := app.Group("/api")
 api.Use(requireAuth)
 v2 := api.Group("/v2")
 v2.Add("PATCH", "/items/:id?", auditMiddleware, patchItem)
 _ = app.Listen(":8091")
}
func requireAuth(c *fiber.Ctx) error { return c.Next() }
func auditMiddleware(c *fiber.Ctx) error { return c.Next() }
type Query struct { Term string `+"`query:\"term\"`"+` }
type Path struct { ID string `+"`params:\"id\"`"+` }
type Headers struct { Tenant string `+"`header:\"X-Tenant-Id\"`"+` }
// patchItem applies a nested update to the item.
func patchItem(c *fiber.Ctx) error {
 _ = c.ParamsInt("id")
 _ = c.QueryInt("page")
 _ = c.QueryBool("archived")
 _ = c.Get("X-Tenant-Id")
 _ = c.Get("Authorization")
 var q Query; _ = c.QueryParser(&q)
 var p Path; _ = c.ParamsParser(&p)
 var h Headers; _ = c.ReqHeaderParser(&h)
 return nil
}
`)
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if ir.API.BaseURL != "http://localhost:8091" || len(ir.Tools) != 1 {
		t.Fatalf("unexpected API metadata/routes: base=%q tools=%d", ir.API.BaseURL, len(ir.Tools))
	}
	tool := ir.Tools[0]
	if tool.HTTP.Method != shared.MethodPatch || tool.HTTP.Path != "/api/v2/items/{id}" {
		t.Errorf("nested route = %s %s", tool.HTTP.Method, tool.HTTP.Path)
	}
	if tool.DescriptionSource != shared.DescriptionJSDoc || !strings.Contains(tool.Description, "nested update") {
		t.Errorf("handler comment not preserved: %+v", tool)
	}
	if len(tool.AuthIDs) != 1 || tool.AuthIDs[0] != "bearerAuth" {
		t.Errorf("nested Use/auth header not detected: %v", tool.AuthIDs)
	}
	for name, wantType := range map[string]shared.SchemaType{
		"id": shared.TypeInteger, "page": shared.TypeInteger, "archived": shared.TypeBoolean,
		"term": shared.TypeString, "x_tenant_id": shared.TypeString,
	} {
		if prop := tool.InputSchema.Properties[name]; prop == nil || prop.Type != wantType {
			t.Errorf("input property %q = %+v, want %q", name, prop, wantType)
		}
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("generated IR failed validation: %v (%+v)", err, diags)
	}
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func routeNames(routes map[string]shared.ToolSpec) []string {
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	return keys
}
