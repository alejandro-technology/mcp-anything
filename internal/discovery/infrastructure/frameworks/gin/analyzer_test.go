package gin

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
	if a.Name() != "gin" {
		t.Fatalf("Name() = %q, want gin", a.Name())
	}
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-gin")
	if ok, err := a.Detect(context.Background(), fixture); err != nil || !ok {
		t.Fatalf("Detect(fixture) = %v, %v; want true, nil", ok, err)
	}
	if ok, err := a.Detect(context.Background(), t.TempDir()); err != nil || ok {
		t.Fatalf("Detect(empty) = %v, %v; want false, nil", ok, err)
	}

	wrong := t.TempDir()
	writeFixtureFile(t, wrong, "go.mod", "module example.com/other\n\ngo 1.22\n\nrequire github.com/labstack/echo/v4 v4.12.0\n")
	if ok, err := a.Detect(context.Background(), wrong); err != nil || ok {
		t.Fatalf("Detect(non-Gin) = %v, %v; want false, nil", ok, err)
	}
}

func TestAnalyzeGinFixture(t *testing.T) {
	t.Parallel()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-gin")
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
	if ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecGoAST || ir.Source.Framework != "gin" {
		t.Fatalf("unexpected source metadata: %+v", ir.Source)
	}
	if ir.GeneratedAt != fixedNow.Format(time.RFC3339) {
		t.Fatalf("generatedAt = %q, want fixed clock %q", ir.GeneratedAt, fixedNow.Format(time.RFC3339))
	}
	if ir.API.BaseURL != "http://localhost:8083" {
		t.Fatalf("baseUrl = %q, want http://localhost:8083", ir.API.BaseURL)
	}
	byRoute := make(map[string]shared.ToolSpec)
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, route := range []string{
		"GET /health", "GET /api/v1/orders", "GET /api/v1/orders/{id}",
		"POST /api/v1/orders", "DELETE /api/v1/orders/{id}",
	} {
		if _, ok := byRoute[route]; !ok {
			t.Errorf("missing route %q; got %v", route, ginRouteKeys(ir.Tools))
		}
	}
	if len(ir.Tools) != 5 {
		t.Fatalf("got %d tools, want 5: %v", len(ir.Tools), ginRouteKeys(ir.Tools))
	}
	if len(ir.Groups()) != 2 || ir.Groups()[0] != "health" || ir.Groups()[1] != "orders" {
		t.Fatalf("groups = %v, want [health orders]", ir.Groups())
	}

	health := byRoute["GET /health"]
	if health.DescriptionSource != shared.DescriptionJSDoc || health.Description != "healthCheck reports whether the orders API is ready." {
		t.Errorf("health JSDoc not preserved: source=%q description=%q", health.DescriptionSource, health.Description)
	}
	if len(health.AuthIDs) != 0 {
		t.Errorf("health route should be public, auth IDs = %v", health.AuthIDs)
	}
	list := byRoute["GET /api/v1/orders"]
	if list.DescriptionSource != shared.DescriptionJSDoc || list.Description != "listOrders returns a filtered page of orders." {
		t.Errorf("list handler doc not preserved: %+v", list)
	}
	for _, name := range []string{"status", "page", "limit", "cursor"} {
		if list.InputSchema.Properties[name] == nil {
			t.Errorf("list query property %q missing: %+v", name, list.InputSchema.Properties)
		}
	}
	if got := list.InputSchema.Properties["limit"].Default; got != "20" {
		t.Errorf("DefaultQuery limit default = %#v, want \"20\"", got)
	}
	if !hasGinBinding(list, shared.ParamInQuery, "status") || !hasGinBinding(list, shared.ParamInQuery, "cursor") {
		t.Errorf("list query bindings missing: %+v", list.ParamBindings)
	}

	get := byRoute["GET /api/v1/orders/{id}"]
	if !hasGinBinding(get, shared.ParamInPath, "id") || !get.InputSchema.IsRequired("id") {
		t.Errorf("URI binding must produce required id path parameter: bindings=%+v schema=%+v", get.ParamBindings, get.InputSchema)
	}
	if !hasGinBinding(get, shared.ParamInHeader, "X-Tenant-Id") {
		t.Errorf("GetHeader tenant ID binding missing: %+v", get.ParamBindings)
	}
	if !get.InputSchema.IsRequired("x_tenant_id") {
		t.Errorf("required ShouldBindHeader field missing from schema: %+v", get.InputSchema)
	}
	if len(get.AuthIDs) != 1 || get.AuthIDs[0] != "bearerAuth" || len(ir.Auth) != 1 || ir.Auth[0].Type != shared.AuthBearer {
		t.Errorf("group/header bearer auth missing: tool auth=%v IR auth=%+v", get.AuthIDs, ir.Auth)
	}

	create := byRoute["POST /api/v1/orders"]
	body := create.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("create body schema = %+v, want object", body)
	}
	email := body.Properties["customer_email"]
	if email == nil || email.Type != shared.TypeString || email.Format != "email" || email.MinLength == nil || *email.MinLength != 1 || email.MaxLength == nil || *email.MaxLength != 100 {
		t.Errorf("email binding constraints not extracted: %+v", email)
	}
	if !body.IsRequired("customer_email") || !body.IsRequired("status") || !create.InputSchema.IsRequired("body") {
		t.Errorf("required binding tags not extracted: body=%+v outer required=%v", body, create.InputSchema.Required)
	}
	if len(body.Properties["status"].Enum) != 3 {
		t.Errorf("oneof enum not extracted: %+v", body.Properties["status"])
	}
	for _, tool := range ir.Tools {
		if tool.Group == "orders" && (len(tool.AuthIDs) != 1 || tool.AuthIDs[0] != "bearerAuth") {
			t.Errorf("group middleware should secure %s %s, auth IDs=%v", tool.HTTP.Method, tool.HTTP.Path, tool.AuthIDs)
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

func TestAnalyzeRecognizesRouteMethodsAndNestedGroups(t *testing.T) {
	dir := t.TempDir()
	writeFixtureFile(t, dir, "go.mod", "module example.com/nested\n\ngo 1.22\n\nrequire github.com/gin-gonic/gin v1.10.0\n")
	writeFixtureFile(t, dir, "main.go", `package main
import "github.com/gin-gonic/gin"
 func h(c *gin.Context) {}
 func directAuth(c *gin.Context) { _ = c.GetHeader("Authorization") }
 func main() {
 r := gin.New()
 api := r.Group("/api")
 v2 := api.Group("/v2")
 v2.GET("/x/:id", h)
 v2.Handle("PATCH", "/x/*filepath", h)
 v2.PUT("/x", h)
 v2.POST("/x", h)
 v2.DELETE("/x", h)
 v2.HEAD("/x", h)
 v2.OPTIONS("/x", h)
 r.GET("/auth-header", directAuth)
 r.GET("/route-middleware", AuthMiddleware(), h)
}
`)
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v2/x/{id}", "PATCH /api/v2/x/{filepath}", "PUT /api/v2/x", "POST /api/v2/x", "DELETE /api/v2/x", "HEAD /api/v2/x", "OPTIONS /api/v2/x", "GET /auth-header", "GET /route-middleware"}
	got := ginRouteKeys(ir.Tools)
	for _, route := range want {
		if !containsGin(got, route) {
			t.Errorf("route %q missing from %v", route, got)
		}
	}
	for _, route := range []string{"GET /auth-header", "GET /route-middleware"} {
		var tool shared.ToolSpec
		for _, candidate := range ir.Tools {
			if string(candidate.HTTP.Method)+" "+candidate.HTTP.Path == route {
				tool = candidate
				break
			}
		}
		if len(tool.AuthIDs) != 1 || tool.AuthIDs[0] != "bearerAuth" {
			t.Errorf("%s should require bearer auth, auth IDs=%v", route, tool.AuthIDs)
		}
	}
}

func writeFixtureFile(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasGinBinding(tool shared.ToolSpec, location shared.ParamLocation, wire string) bool {
	for _, binding := range tool.ParamBindings {
		if binding.In == location && binding.WireName == wire {
			return true
		}
	}
	return false
}

func ginRouteKeys(tools []shared.ToolSpec) []string {
	keys := make([]string, 0, len(tools))
	for _, tool := range tools {
		keys = append(keys, string(tool.HTTP.Method)+" "+tool.HTTP.Path)
	}
	return keys
}

func containsGin(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
