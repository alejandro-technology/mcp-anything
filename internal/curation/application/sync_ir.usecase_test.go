package application

import (
	"context"
	"testing"
	"time"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestSyncIRUseCase_Execute(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	existing := shared.New(
		shared.SourceInfo{Type: shared.SourceLocal, Location: "./api", SpecFormat: shared.SpecGoAST, Framework: "gin"},
		shared.APIInfo{
			Name:               "orders-api",
			Title:              "Orders API",
			Version:            "1.0.0",
			BaseURL:            "http://localhost:8083",
			Description:        "Orders service",
			Instructions:       "Curated global instructions for Orders.",
			InstructionsSource: shared.InstructionsCurated,
		},
		now,
	)
	existing.Tools = []shared.ToolSpec{
		{
			Name:              "list_orders",
			Group:             "orders",
			Summary:           "Curated summary",
			Description:       "Curated list_orders description",
			DescriptionSource: shared.DescriptionCurated,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/api/v1/orders", Accept: shared.ContentTypeJSON},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       domain.InferAnnotations(shared.MethodGet),
		},
	}

	discovered := shared.New(
		shared.SourceInfo{Type: shared.SourceLocal, Location: "./api", SpecFormat: shared.SpecGoAST, Framework: "gin"},
		shared.APIInfo{
			Name:               "orders-api",
			Title:              "Orders API",
			Version:            "1.1.0",
			BaseURL:            "http://localhost:8083",
			Description:        "Auto description",
			Instructions:       "Auto instructions",
			InstructionsSource: shared.InstructionsSynthesized,
		},
		now.Add(time.Hour),
	)
	discovered.Tools = []shared.ToolSpec{
		{
			Name:              "list_orders",
			Group:             "orders",
			Summary:           "GET /api/v1/orders",
			Description:       "Auto list_orders description",
			DescriptionSource: shared.DescriptionSynthesized,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/api/v1/orders", Accept: shared.ContentTypeJSON},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       domain.InferAnnotations(shared.MethodGet),
		},
		{
			Name:              "get_order",
			Group:             "orders",
			Summary:           "GET /api/v1/orders/{id}",
			Description:       "Fetch an order by ID",
			DescriptionSource: shared.DescriptionJSDoc,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/api/v1/orders/{id}", Accept: shared.ContentTypeJSON},
			InputSchema: shared.SchemaNode{
				Type:       shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeString}},
				Required:   []string{"id"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "id", In: shared.ParamInPath, WireName: "id"}},
			Annotations:   domain.InferAnnotations(shared.MethodGet),
		},
	}

	uc := NewSyncIRUseCase(NewCurateIRUseCase())
	res, err := uc.Execute(context.Background(), existing, discovered, domain.FilterOptions{
		BaseURLOverride: "http://localhost:9999",
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !res.Diff.PreservedInstructions || len(res.Diff.PreservedCurated) != 1 || res.Diff.PreservedCurated[0] != "list_orders" {
		t.Fatalf("unexpected diff: %+v", res.Diff)
	}
	if len(res.Diff.Added) != 1 || res.Diff.Added[0] != "get_order" {
		t.Fatalf("expected get_order added, got %+v", res.Diff)
	}
	if res.IR.API.BaseURL != "http://localhost:9999" {
		t.Fatalf("BaseURL = %q, want http://localhost:9999", res.IR.API.BaseURL)
	}
	if res.IR.Tools[0].Description != "Curated list_orders description" || res.IR.Tools[0].DescriptionSource != shared.DescriptionCurated {
		t.Fatalf("curated description lost: %+v", res.IR.Tools[0])
	}
}
