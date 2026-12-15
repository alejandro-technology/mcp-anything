package domain

import (
	"reflect"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestMergeIR_PreservesCuratedAndComputesDeterministicDiff(t *testing.T) {
	now1 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	now2 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	existing := shared.New(
		shared.SourceInfo{Type: shared.SourceLocal, Location: "./api", SpecFormat: shared.SpecTSAST, Framework: "express"},
		shared.APIInfo{
			Name:               "tasks-api",
			Title:              "Curated Tasks MCP",
			Version:            "1.0.0",
			BaseURL:            "http://localhost:4000",
			Description:        "Curated API description",
			WebsiteURL:         "https://docs.tasks.local",
			Instructions:       "Always list tasks before deleting.",
			InstructionsSource: shared.InstructionsCurated,
		},
		now1,
	)
	existing.Auth = []shared.AuthScheme{
		{ID: "bearerAuth", Type: shared.AuthBearer, In: shared.AuthInHeader, ParamName: "Authorization", Scheme: "Bearer", EnvVar: "MY_CUSTOM_TOKEN"},
	}
	existing.Tools = []shared.ToolSpec{
		{
			Name:              "list_tasks",
			Group:             "tasks",
			Summary:           "Curated list tasks",
			Description:       "Curated description for listing tasks with pagination.",
			DescriptionSource: shared.DescriptionCurated,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/api/v1/tasks", Accept: shared.ContentTypeJSON},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       shared.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: false},
		},
		{
			Name:              "create_task",
			Group:             "tasks",
			Summary:           "Create task",
			Description:       "POST /api/v1/tasks — Executes create_task",
			DescriptionSource: shared.DescriptionSynthesized,
			HTTP:              shared.HTTPBinding{Method: shared.MethodPost, Path: "/api/v1/tasks", ContentType: shared.ContentTypeJSON, Accept: shared.ContentTypeJSON},
			InputSchema: shared.SchemaNode{
				Type: shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{
					"body": {Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{"title": {Type: shared.TypeString}}, Required: []string{"title"}},
				},
				Required: []string{"body"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "body", In: shared.ParamInBody}},
			AuthIDs:       []string{"bearerAuth"},
			Annotations:   InferAnnotations(shared.MethodPost),
		},
		{
			Name:              "legacy_endpoint",
			Group:             "legacy",
			Summary:           "Old endpoint",
			Description:       "GET /legacy",
			DescriptionSource: shared.DescriptionSynthesized,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/legacy", Accept: shared.ContentTypeJSON},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       InferAnnotations(shared.MethodGet),
		},
	}

	discovered := shared.New(
		shared.SourceInfo{Type: shared.SourceLocal, Location: "./api", SpecFormat: shared.SpecTSAST, Framework: "express"},
		shared.APIInfo{
			Name:               "tasks-api",
			Title:              "Tasks API",
			Version:            "1.1.0",
			BaseURL:            "http://localhost:4000",
			Description:        "Auto description",
			Instructions:       "Synthesized instructions",
			InstructionsSource: shared.InstructionsSynthesized,
		},
		now2,
	)
	discovered.Auth = []shared.AuthScheme{
		{ID: "bearerAuth", Type: shared.AuthBearer, In: shared.AuthInHeader, ParamName: "Authorization", Scheme: "Bearer", EnvVar: "TASKS_API_BEARER_TOKEN"},
	}
	discovered.Tools = []shared.ToolSpec{
		{
			Name:              "list_tasks",
			Group:             "tasks",
			Summary:           "GET /api/v1/tasks",
			Description:       "GET /api/v1/tasks — Executes list_tasks",
			DescriptionSource: shared.DescriptionSynthesized,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/api/v1/tasks", Accept: shared.ContentTypeJSON},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
			Annotations:       InferAnnotations(shared.MethodGet),
		},
		{
			Name:              "create_task",
			Group:             "tasks",
			Summary:           "Create task",
			Description:       "POST /api/v1/tasks — Executes create_task",
			DescriptionSource: shared.DescriptionSynthesized,
			HTTP:              shared.HTTPBinding{Method: shared.MethodPost, Path: "/api/v1/tasks", ContentType: shared.ContentTypeJSON, Accept: shared.ContentTypeJSON},
			InputSchema: shared.SchemaNode{
				Type: shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{
					"body": {
						Type: shared.TypeObject,
						Properties: map[string]*shared.SchemaNode{
							"title":    {Type: shared.TypeString},
							"priority": {Type: shared.TypeString},
						},
						Required: []string{"title"},
					},
				},
				Required: []string{"body"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "body", In: shared.ParamInBody}},
			AuthIDs:       []string{"bearerAuth"},
			Annotations:   InferAnnotations(shared.MethodPost),
		},
		{
			Name:              "delete_task",
			Group:             "tasks",
			Summary:           "Delete task",
			Description:       "DELETE /api/v1/tasks/{id}",
			DescriptionSource: shared.DescriptionJSDoc,
			HTTP:              shared.HTTPBinding{Method: shared.MethodDelete, Path: "/api/v1/tasks/{id}", Accept: shared.ContentTypeJSON},
			InputSchema: shared.SchemaNode{
				Type:       shared.TypeObject,
				Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeString}},
				Required:   []string{"id"},
			},
			ParamBindings: []shared.ParamBinding{{ArgName: "id", In: shared.ParamInPath, WireName: "id"}},
			AuthIDs:       []string{"bearerAuth"},
			Annotations:   InferAnnotations(shared.MethodDelete),
		},
	}

	merged, diff := MergeIR(existing, discovered)

	if !diff.PreservedInstructions {
		t.Fatalf("expected PreservedInstructions=true")
	}
	if merged.API.Instructions != "Always list tasks before deleting." || merged.API.InstructionsSource != shared.InstructionsCurated {
		t.Fatalf("curated instructions not preserved: %+v", merged.API)
	}
	if merged.API.Title != "Curated Tasks MCP" || merged.API.WebsiteURL != "https://docs.tasks.local" {
		t.Fatalf("curated API metadata not preserved: %+v", merged.API)
	}
	if len(merged.Auth) != 1 || merged.Auth[0].EnvVar != "MY_CUSTOM_TOKEN" {
		t.Fatalf("custom auth envVar not preserved: %+v", merged.Auth)
	}
	if !reflect.DeepEqual(diff.Added, []string{"delete_task"}) {
		t.Fatalf("Added = %v, want [delete_task]", diff.Added)
	}
	if !reflect.DeepEqual(diff.Updated, []string{"create_task"}) {
		t.Fatalf("Updated = %v, want [create_task]", diff.Updated)
	}
	if !reflect.DeepEqual(diff.Removed, []string{"legacy_endpoint"}) {
		t.Fatalf("Removed = %v, want [legacy_endpoint]", diff.Removed)
	}
	if !reflect.DeepEqual(diff.PreservedCurated, []string{"list_tasks"}) {
		t.Fatalf("PreservedCurated = %v, want [list_tasks]", diff.PreservedCurated)
	}
	if merged.Tools[0].Description != "Curated description for listing tasks with pagination." ||
		merged.Tools[0].Summary != "Curated list tasks" ||
		merged.Tools[0].Annotations.OpenWorldHint != false {
		t.Fatalf("curated tool fields not preserved: %+v", merged.Tools[0])
	}
	if _, err := merged.Validate(); err != nil {
		t.Fatalf("merged IR invalid: %v", err)
	}
}
