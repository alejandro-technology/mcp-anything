package irbuilder

import (
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestNormalizeRoutePath(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{[]string{"/api/v1/orders", "{id:guid}"}, "/api/v1/orders/{id}"},
		{[]string{"/users", "{id:int?}/posts/{postId:regex(^[0-9]+$)}"}, "/users/{id}/posts/{postId}"},
		{[]string{"/files", "{**slug}"}, "/files/{slug}"},
		{[]string{"", "/"}, "/"},
	}
	for _, tc := range cases {
		got := NormalizeRoutePath(tc.parts...)
		if got != tc.want {
			t.Errorf("NormalizeRoutePath(%v) = %q, want %q", tc.parts, got, tc.want)
		}
	}
}

func TestBuildIR_ValidatesAndBindsPlaceholders(t *testing.T) {
	ir, err := BuildIR(BuildOptions{
		Framework:   "aspnet",
		SpecFormat:  shared.SpecCSharpAST,
		RootDir:     "/tmp/orders-api",
		GeneratedAt: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC),
		API: shared.APIInfo{
			Name:        "orders-api",
			Title:       "Orders API",
			Version:     "1.0.0",
			BaseURL:     "http://localhost:5000",
			Description: "Orders service",
		},
		Endpoints: []EndpointSpec{
			{
				Method:             shared.MethodGet,
				Path:               "/api/v1/orders/{id:guid}",
				Group:              "orders",
				OperationHint:      "GetOrder",
				RequiresBearerAuth: true,
				Params: []ParamSpec{
					{WireName: "X-Tenant-Id", ArgName: "tenant_id", In: shared.ParamInHeader, Required: true, Schema: &shared.SchemaNode{Type: shared.TypeString}},
				},
			},
			{
				Method:       shared.MethodPost,
				Path:         "/api/v1/orders",
				Group:        "orders",
				OperationHint: "CreateOrder",
				BodyRequired: true,
				BodySchema: &shared.SchemaNode{
					Type: shared.TypeObject,
					Properties: map[string]*shared.SchemaNode{
						"email": {Type: shared.TypeString, Format: "email"},
					},
					Required: []string{"email"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildIR failed: %v", err)
	}
	if ir.Source.SpecFormat != shared.SpecCSharpAST || ir.Source.Framework != "aspnet" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if len(ir.Auth) != 1 || ir.Auth[0].EnvVar != "ORDERS_API_BEARER_TOKEN" {
		t.Fatalf("unexpected auth: %+v", ir.Auth)
	}
	if len(ir.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(ir.Tools))
	}
	if _, ok := ir.Tools[0].InputSchema.Properties["id"]; !ok {
		t.Fatalf("expected auto-bound path placeholder 'id', got %+v", ir.Tools[0].InputSchema.Properties)
	}
}
