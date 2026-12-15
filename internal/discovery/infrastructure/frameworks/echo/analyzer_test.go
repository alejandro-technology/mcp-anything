package echo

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
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-echo")
	if got, err := a.Detect(context.Background(), fixture); err != nil || !got {
		t.Fatalf("Detect(Echo fixture) = %v, %v; want true", got, err)
	}

	t.Run("without go.mod", func(t *testing.T) {
		dir := t.TempDir()
		if got, err := a.Detect(context.Background(), dir); err != nil || got {
			t.Fatalf("Detect(empty) = %v, %v; want false", got, err)
		}
	})
	t.Run("different dependency", func(t *testing.T) {
		dir := t.TempDir()
		writeEchoFile(t, dir, "go.mod", "module example.com/other\n\ngo 1.22\n\nrequire github.com/gin-gonic/gin v1.10.0\n")
		if got, err := a.Detect(context.Background(), dir); err != nil || got {
			t.Fatalf("Detect(non-Echo project) = %v, %v; want false", got, err)
		}
	})
}

func TestAnalyzeEchoFixture(t *testing.T) {
	t.Parallel()
	fixture := filepath.Join("..", "..", "..", "..", "..", "testdata", "go-echo")
	fixed := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	a := NewAnalyzer(WithClock(func() time.Time { return fixed }))
	if a.Name() != "echo" {
		t.Fatalf("Name() = %q, want echo", a.Name())
	}
	ir, err := a.Analyze(context.Background(), fixture)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diagnostics, err := ir.Validate(); err != nil {
		t.Fatalf("IR v1.0 validation failed: %v (diagnostics=%+v)", err, diagnostics)
	}
	if ir.IRVersion != shared.IRVersion || ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecGoAST || ir.Source.Framework != "echo" {
		t.Fatalf("unexpected IR source metadata: version=%s source=%+v", ir.IRVersion, ir.Source)
	}
	if ir.GeneratedAt != fixed.Format(time.RFC3339) || ir.API.BaseURL != "http://localhost:8084" {
		t.Fatalf("timestamp/base URL = %q/%q", ir.GeneratedAt, ir.API.BaseURL)
	}
	if got := strings.Join(ir.Groups(), ","); got != "health,invoices" {
		t.Fatalf("groups = %q, want health,invoices", got)
	}

	byRoute := map[string]shared.ToolSpec{}
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, route := range []string{
		"GET /health",
		"GET /api/v1/invoices",
		"GET /api/v1/invoices/{id}",
		"POST /api/v1/invoices",
		"PATCH /api/v1/invoices/{id}",
		"DELETE /api/v1/invoices/{id}",
	} {
		if _, ok := byRoute[route]; !ok {
			t.Errorf("missing route %q; got %v", route, sortedRouteKeys(byRoute))
		}
	}

	list := byRoute["GET /api/v1/invoices"]
	for _, name := range []string{"status", "limit"} {
		if list.InputSchema.Properties[name] == nil {
			t.Errorf("query parameter %q missing from list schema: %+v", name, list.InputSchema)
		}
	}
	if list.DescriptionSource != shared.DescriptionJSDoc || !strings.Contains(list.Description, "status and limited") {
		t.Errorf("list Go doc not preserved: source=%q description=%q", list.DescriptionSource, list.Description)
	}
	if len(list.AuthIDs) != 1 || list.AuthIDs[0] != "bearerAuth" {
		t.Errorf("group middleware auth = %v, want bearerAuth", list.AuthIDs)
	}

	get := byRoute["GET /api/v1/invoices/{id}"]
	if get.InputSchema.Properties["id"] == nil || get.InputSchema.Properties["id"].Type != shared.TypeString {
		t.Errorf("path parameter schema missing: %+v", get.InputSchema)
	}
	create := byRoute["POST /api/v1/invoices"]
	body := create.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject || !create.InputSchema.IsRequired("body") {
		t.Fatalf("create request body missing or optional: %+v", create.InputSchema)
	}
	if body.Properties["customerId"] == nil || body.Properties["customerId"].Format != "uuid" || !body.IsRequired("customerId") {
		t.Errorf("validate tags not reflected on customerId: %+v", body)
	}
	if body.Properties["amount"] == nil || body.Properties["amount"].Type != shared.TypeInteger || body.Properties["amount"].Minimum == nil || *body.Properties["amount"].Minimum != 1 {
		t.Errorf("validate tags not reflected on amount: %+v", body.Properties["amount"])
	}
	if len(create.AuthIDs) != 1 || create.AuthIDs[0] != "bearerAuth" {
		t.Errorf("create auth = %v, want bearerAuth", create.AuthIDs)
	}

	update := byRoute["PATCH /api/v1/invoices/{id}"]
	if update.InputSchema.Properties["id"] == nil || update.InputSchema.Properties["body"] == nil || update.InputSchema.Properties["body"].Properties["id"] == nil {
		t.Errorf("mixed param/json binding not retained: %+v", update.InputSchema)
	}
	if update.InputSchema.Properties["x_tenant_id"] == nil {
		t.Errorf("header read not extracted: %+v", update.InputSchema)
	}
	if !update.InputSchema.IsRequired("body") || update.InputSchema.Properties["body"].Properties["status"].Enum == nil {
		t.Errorf("PATCH body or oneof validation missing: %+v", update.InputSchema)
	}
	if del := byRoute["DELETE /api/v1/invoices/{id}"]; !del.Annotations.DestructiveHint || len(del.AuthIDs) != 1 {
		t.Errorf("DELETE annotations/auth are wrong: %+v", del)
	}
	if health := byRoute["GET /health"]; health.DescriptionSource != shared.DescriptionJSDoc || health.Group != "health" {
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
		t.Fatal("Echo analysis output is not deterministic across runs")
	}
}

func TestAnalyzeNestedGroupsAndRouteMethods(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeEchoFile(t, dir, "go.mod", "module example.com/echo-routes\n\ngo 1.22\n\nrequire github.com/labstack/echo/v4 v4.12.0\n")
	writeEchoFile(t, dir, "main.go", `package main
import "github.com/labstack/echo/v4"
func main() {
 e := echo.New()
 v1 := e.Group("/api/v1")
 v1.Use(authGuard)
 admin := v1.Group("/admin")
 e.GET("/get", handler)
 e.POST("/post", handler, jwtMiddleware)
 e.PUT("/put", handler)
 e.PATCH("/patch", handler)
 e.DELETE("/delete", handler)
 e.HEAD("/head", handler)
 e.OPTIONS("/options", handler)
 e.Add("HEAD", "/added", handler)
 admin.OPTIONS("/reports", handler)
}
func handler(c echo.Context) error { return nil }
func authGuard() {}
func jwtMiddleware() {}
`)
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	want := []string{
		"GET /get", "POST /post", "PUT /put", "PATCH /patch", "DELETE /delete",
		"HEAD /head", "OPTIONS /options", "HEAD /added", "OPTIONS /api/v1/admin/reports",
	}
	byRoute := map[string]shared.ToolSpec{}
	for _, tool := range ir.Tools {
		byRoute[string(tool.HTTP.Method)+" "+tool.HTTP.Path] = tool
	}
	for _, route := range want {
		if _, ok := byRoute[route]; !ok {
			t.Errorf("missing route %q; got %v", route, sortedRouteKeys(byRoute))
		}
	}
	for _, route := range []string{"POST /post", "OPTIONS /api/v1/admin/reports"} {
		if got := byRoute[route].AuthIDs; len(got) != 1 || got[0] != "bearerAuth" {
			t.Errorf("route %q auth = %v, want bearerAuth", route, got)
		}
	}
}

func TestAnalyzeAuthorizationHeaderDetectsBearerAuth(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeEchoFile(t, dir, "go.mod", "module example.com/echo-header-auth\n\ngo 1.22\n\nrequire github.com/labstack/echo/v4 v4.12.0\n")
	writeEchoFile(t, dir, "main.go", `package main
import "github.com/labstack/echo/v4"
func main() { e := echo.New(); e.GET("/private", private) }
func private(c echo.Context) error { _ = c.Request().Header.Get("Authorization"); return nil }
`)
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if len(ir.Tools) != 1 || len(ir.Tools[0].AuthIDs) != 1 || ir.Tools[0].AuthIDs[0] != "bearerAuth" {
		t.Fatalf("Authorization header did not imply bearer auth: %+v", ir.Tools)
	}
}

func TestBindWithoutLocationTagsFallsBackToJSONBody(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeEchoFile(t, dir, "go.mod", "module example.com/echo-untagged-body\n\ngo 1.22\n\nrequire github.com/labstack/echo/v4 v4.12.0\n")
	writeEchoFile(t, dir, "main.go", `package main
import "github.com/labstack/echo/v4"
func main() { e := echo.New(); e.POST("/items", create) }
type createRequest struct { Name string; Quantity int }
func create(c echo.Context) error { var req createRequest; _ = c.Bind(&req); return nil }
`)
	ir, err := NewAnalyzer().Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if len(ir.Tools) != 1 {
		t.Fatalf("tools = %d, want one", len(ir.Tools))
	}
	body := ir.Tools[0].InputSchema.Properties["body"]
	if body == nil || body.Properties["Name"] == nil || body.Properties["Quantity"] == nil || !ir.Tools[0].InputSchema.IsRequired("body") {
		t.Fatalf("untagged Bind request did not fall back to required JSON body: %+v", ir.Tools[0].InputSchema)
	}
}

func writeEchoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sortedRouteKeys(routes map[string]shared.ToolSpec) []string {
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	return keys
}
