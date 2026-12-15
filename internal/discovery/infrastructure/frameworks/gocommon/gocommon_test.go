package gocommon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestGoModAndASTStructs(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("go.mod", `module github.com/acme/orders-api

go 1.22

require (
	github.com/gin-gonic/gin v1.10.0
	github.com/labstack/echo/v4 v4.12.0 // indirect
)
`)

	mustWrite("main.go", `package main

import (
	"net/http"
	"time"
)

const apiPrefix = "/api/v1"

// BaseMeta contains common audit timestamps.
type BaseMeta struct {
	CreatedAt time.Time `+"`json:\"createdAt,omitempty\"`"+`
}

// CreateOrderReq represents the payload to create an order.
type CreateOrderReq struct {
	BaseMeta
	// Customer email address.
	Email    string   `+"`json:\"email\" binding:\"required,email\"`"+`
	Quantity int      `+"`json:\"quantity\" binding:\"required,min=1,max=100\"`"+`
	Status   string   `+"`json:\"status,omitempty\" validate:\"oneof=pending paid shipped\"`"+`
	Tags     []string `+"`json:\"tags,omitempty\"`"+`
	Secret   string   `+"`json:\"-\"`"+`
}

type MixedBindReq struct {
	ID     string `+"`param:\"id\"`"+`
	Limit  int    `+"`query:\"limit\" validate:\"min=1,max=50\"`"+`
	Tenant string `+"`header:\"X-Tenant-Id\" validate:\"required\"`"+`
	Title  string `+"`json:\"title\" validate:\"required,min=3\"`"+`
}

// CreateOrder creates a new order in the system.
func CreateOrder(w http.ResponseWriter, r *http.Request) {}

func main() {
	_ = http.ListenAndServe(":9090", nil)
}
`)

	ok, err := DetectGoDependency(context.Background(), dir, "gin.detect", "github.com/gin-gonic/gin")
	if err != nil || !ok {
		t.Fatalf("DetectGoDependency(gin) = %v, %v", ok, err)
	}
	ok, err = DetectGoDependency(context.Background(), dir, "echo.detect", "github.com/labstack/echo")
	if err != nil || !ok {
		t.Fatalf("DetectGoDependency(echo prefix) = %v, %v", ok, err)
	}

	proj, err := ParseProject(context.Background(), dir)
	if err != nil {
		t.Fatalf("ParseProject: %v", err)
	}
	if proj.GoMod.ShortName() != "orders-api" {
		t.Fatalf("ShortName = %q", proj.GoMod.ShortName())
	}
	if port := proj.DetectListenPort(8080); port != 9090 {
		t.Fatalf("DetectListenPort = %d, want 9090", port)
	}

	bodySchema, diags := proj.ResolveStructJSONSchema("CreateOrderReq", "main")
	if len(diags) != 0 {
		t.Fatalf("unexpected diags: %v", diags)
	}
	if bodySchema.Properties["email"] == nil || bodySchema.Properties["email"].Format != "email" {
		t.Fatalf("unexpected email prop: %+v", bodySchema.Properties["email"])
	}
	if bodySchema.Properties["quantity"] == nil || *bodySchema.Properties["quantity"].Minimum != 1 || *bodySchema.Properties["quantity"].Maximum != 100 {
		t.Fatalf("unexpected quantity prop: %+v", bodySchema.Properties["quantity"])
	}
	if bodySchema.Properties["status"] == nil || len(bodySchema.Properties["status"].Enum) != 3 {
		t.Fatalf("unexpected status enum: %+v", bodySchema.Properties["status"])
	}
	if bodySchema.Properties["createdAt"] == nil || bodySchema.Properties["createdAt"].Format != "date-time" {
		t.Fatalf("expected embedded createdAt field, got %+v", bodySchema.Properties)
	}
	if _, exists := bodySchema.Properties["Secret"]; exists {
		t.Fatalf("json:\"-\" field should be excluded")
	}

	params, mixedBody, _ := proj.ExtractStructBinding("MixedBindReq", "main", BindMixed)
	if len(params) != 3 || mixedBody == nil || mixedBody.Properties["title"] == nil {
		t.Fatalf("unexpected mixed bind: params=%+v body=%+v", params, mixedBody)
	}

	ir, err := BuildIR(BuildOptions{
		Framework:   "gin",
		RootDir:     dir,
		GoMod:       proj.GoMod,
		Port:        9090,
		GeneratedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
		Endpoints: []EndpointSpec{
			{
				Method:            shared.MethodPost,
				Path:              "/api/v1/orders/:id",
				OperationHint:     "CreateOrder",
				Summary:           "CreateOrder creates a new order in the system.",
				Description:       "CreateOrder creates a new order in the system.",
				DescriptionSource: shared.DescriptionJSDoc,
				Params:            params,
				BodySchema:        bodySchema,
				BodyRequired:      true,
				RequiresBearerAuth: true,
				RelFile:           "main.go",
				Line:              30,
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildIR: %v", err)
	}
	if ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecGoAST || ir.Source.Framework != "gin" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if ir.Tools[0].HTTP.Path != "/api/v1/orders/{id}" || ir.Tools[0].Group != "orders" {
		t.Fatalf("unexpected tool: %+v", ir.Tools[0])
	}
}

func TestParseGo122PatternAndNormalizePath(t *testing.T) {
	m, p, has := ParseGo122Pattern("GET /api/v1/users/{id}")
	if !has || m != shared.MethodGet || p != "/api/v1/users/{id}" {
		t.Fatalf("got (%s, %s, %v)", m, p, has)
	}
	m2, p2, has2 := ParseGo122Pattern("/health")
	if has2 || m2 != "" || p2 != "/health" {
		t.Fatalf("got (%s, %s, %v)", m2, p2, has2)
	}
	if got := NormalizeRoutePath("/api/v1", "/items/{id:[0-9]+}/files/*filepath"); got != "/api/v1/items/{id}/files/{filepath}" {
		t.Fatalf("NormalizeRoutePath = %q", got)
	}
}
