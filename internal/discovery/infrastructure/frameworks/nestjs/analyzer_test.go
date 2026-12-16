package nestjs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestAnalyzer_AllFourFixtures(t *testing.T) {
	t.Parallel()

	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	analyzer := NewAnalyzer(WithClock(func() time.Time { return fixedNow }))

	if analyzer.Name() != "nestjs" {
		t.Fatalf("Name() = %q, want nestjs", analyzer.Name())
	}

	t.Run("01-basic-crud", func(t *testing.T) {
		t.Parallel()
		dir := fixtureDir(t, "01-basic-crud")
		ok, err := analyzer.Detect(context.Background(), dir)
		if err != nil || !ok {
			t.Fatalf("Detect() = %v, %v", ok, err)
		}

		ir, err := analyzer.Analyze(context.Background(), dir)
		if err != nil {
			t.Fatalf("Analyze() error: %v", err)
		}
		if diags, err := ir.Validate(); err != nil {
			t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
		}

		if ir.Source.Type != shared.SourceLocalNestJS || ir.Source.SpecFormat != shared.SpecNestJSAST || ir.Source.Framework != "nestjs" {
			t.Fatalf("unexpected source: %+v", ir.Source)
		}
		if ir.API.Name != "basic-crud-api" || ir.API.BaseURL != "http://localhost:3000" {
			t.Fatalf("unexpected api info: %+v", ir.API)
		}
		if len(ir.Auth) != 0 {
			t.Fatalf("expected 0 auth schemes, got %+v", ir.Auth)
		}
		if len(ir.Tools) != 5 {
			t.Fatalf("expected 5 tools, got %d: %+v", len(ir.Tools), toolNames(ir.Tools))
		}

		byName := indexTools(ir.Tools)
		for _, want := range []string{"users_find_all", "users_find_one", "users_create", "users_update", "users_remove"} {
			if _, exists := byName[want]; !exists {
				t.Errorf("missing expected tool %q (got %v)", want, toolNames(ir.Tools))
			}
		}

		create := byName["users_create"]
		if create.HTTP.Method != shared.MethodPost || create.HTTP.Path != "/users" || create.HTTP.ContentType != shared.ContentTypeJSON {
			t.Fatalf("unexpected users_create HTTP: %+v", create.HTTP)
		}
		bodySchema := create.InputSchema.Properties["body"]
		if bodySchema == nil || bodySchema.Type != shared.TypeObject || bodySchema.Properties["email"] == nil {
			t.Fatalf("unexpected users_create body schema: %+v", bodySchema)
		}
		if !create.Annotations.OpenWorldHint || create.Annotations.ReadOnlyHint || create.Annotations.DestructiveHint {
			t.Fatalf("unexpected users_create annotations: %+v", create.Annotations)
		}
		if !byName["users_remove"].Annotations.DestructiveHint {
			t.Fatalf("expected users_remove destructiveHint=true")
		}
		if !byName["users_find_one"].Annotations.ReadOnlyHint {
			t.Fatalf("expected users_find_one readOnlyHint=true")
		}
	})

	t.Run("02-dtos-and-validation", func(t *testing.T) {
		t.Parallel()
		dir := fixtureDir(t, "02-dtos-and-validation")
		ir, err := analyzer.Analyze(context.Background(), dir)
		if err != nil {
			t.Fatalf("Analyze() error: %v", err)
		}
		if diags, err := ir.Validate(); err != nil {
			t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
		}
		if ir.API.BaseURL != "http://localhost:3001" {
			t.Fatalf("baseUrl = %q, want http://localhost:3001", ir.API.BaseURL)
		}

		byName := indexTools(ir.Tools)
		create, ok := byName["users_create"]
		if !ok {
			t.Fatalf("missing users_create tool (got %v)", toolNames(ir.Tools))
		}
		body := create.InputSchema.Properties["body"]
		if body == nil || body.Properties["email"] == nil || body.Properties["email"].Format != "email" {
			t.Fatalf("expected email format in CreateUserDto: %+v", body)
		}
		if body.Properties["age"] == nil || body.Properties["age"].Type != shared.TypeInteger || body.Properties["age"].Minimum == nil || *body.Properties["age"].Minimum != 18 {
			t.Fatalf("expected age integer min=18: %+v", body.Properties["age"])
		}
		if body.Properties["role"] == nil || len(body.Properties["role"].Enum) != 3 {
			t.Fatalf("expected UserRole enum: %+v", body.Properties["role"])
		}

		update, ok := byName["users_update"]
		if !ok {
			t.Fatalf("missing users_update tool (got %v)", toolNames(ir.Tools))
		}
		updBody := update.InputSchema.Properties["body"]
		if updBody == nil || len(updBody.Required) != 0 || len(updBody.Properties) < 5 {
			t.Fatalf("expected PartialType body with 0 required fields: %+v", updBody)
		}
	})

	t.Run("03-swagger-and-prefix", func(t *testing.T) {
		t.Parallel()
		dir := fixtureDir(t, "03-swagger-and-prefix")
		ir, err := analyzer.Analyze(context.Background(), dir)
		if err != nil {
			t.Fatalf("Analyze() error: %v", err)
		}
		if diags, err := ir.Validate(); err != nil {
			t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
		}

		if ir.API.BaseURL != "http://localhost:4000" {
			t.Fatalf("baseUrl = %q, want http://localhost:4000", ir.API.BaseURL)
		}
		if ir.API.WebsiteURL != "https://docs.orders.example.com" {
			t.Fatalf("websiteUrl = %q", ir.API.WebsiteURL)
		}
		if len(ir.Auth) != 1 || ir.Auth[0].Type != shared.AuthBearer || ir.Auth[0].ID != "bearerAuth" {
			t.Fatalf("expected bearerAuth scheme, got %+v", ir.Auth)
		}

		byName := indexTools(ir.Tools)
		if byName["orders_find_all"].HTTP.Path != "/api/v1/orders" {
			t.Fatalf("orders_find_all path = %q", byName["orders_find_all"].HTTP.Path)
		}
		if byName["orders_find_all"].DescriptionSource != shared.DescriptionSpec {
			t.Fatalf("orders_find_all descriptionSource = %q, want spec", byName["orders_find_all"].DescriptionSource)
		}
		if byName["orders_find_all_v2"].HTTP.Path != "/api/v1/v2/orders" {
			t.Fatalf("orders_find_all_v2 path = %q, want /api/v1/v2/orders", byName["orders_find_all_v2"].HTTP.Path)
		}
		if byName["orders_find_all_v2"].DescriptionSource != shared.DescriptionJSDoc {
			t.Fatalf("orders_find_all_v2 descriptionSource = %q, want jsdoc", byName["orders_find_all_v2"].DescriptionSource)
		}
		if byName["orders_remove"].DescriptionSource != shared.DescriptionSynthesized {
			t.Fatalf("orders_remove descriptionSource = %q, want synthesized", byName["orders_remove"].DescriptionSource)
		}
		for _, tool := range ir.Tools {
			if len(tool.AuthIDs) != 1 || tool.AuthIDs[0] != "bearerAuth" {
				t.Errorf("tool %s expected bearerAuth, got %+v", tool.Name, tool.AuthIDs)
			}
		}
	})

	t.Run("04-edge-cases", func(t *testing.T) {
		t.Parallel()
		dir := fixtureDir(t, "04-edge-cases")
		ir, err := analyzer.Analyze(context.Background(), dir)
		if err != nil {
			t.Fatalf("Analyze() error: %v", err)
		}
		if diags, err := ir.Validate(); err != nil {
			t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
		}

		if ir.API.BaseURL != "http://localhost:3005" {
			t.Fatalf("baseUrl = %q, want http://localhost:3005", ir.API.BaseURL)
		}
		groups := ir.Groups()
		if len(groups) != 2 {
			t.Fatalf("expected 2 groups (projects, tasks), got %v", groups)
		}
		// 3 project routes + 2 task routes = 5 (0 false positives from comments/strings/templates/spec)
		if len(ir.Tools) != 5 {
			t.Fatalf("expected 5 tools, got %d: %v", len(ir.Tools), toolNames(ir.Tools))
		}
		hasPartialWarning := false
		for _, w := range ir.Warnings {
			if (w.Code == shared.CodePartialDTO || w.Code == shared.CodeUnsupportedType) && w.File != "" && w.Line > 0 {
				hasPartialWarning = true
				break
			}
		}
		if !hasPartialWarning {
			t.Fatalf("expected PARTIAL_DTO or UNSUPPORTED_TYPE warning with File and Line, got %+v", ir.Warnings)
		}
	})
}

func TestAnalyzer_ArgCollisionsMissingPathParamsAndPartialBody(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("package.json", `{"name":"@acme/collision-api","version":"1.0.0","dependencies":{"@nestjs/core":"^10.0.0"}}`)
	mustWrite("src/items/items.controller.ts", `
import { Body, Controller, Get, Param, Post, Query } from '@nestjs/common';

export class FilterDto {
  q: string;
  limit?: number;
}

@Controller('items')
export class ItemsController {
  @Get(':id')
  findOne(
    @Param('id') id: string,
    @Query('id') queryId?: string,
  ) {
    return { id, queryId };
  }

  @Get(':tenantId/nested/:itemId')
  missingParams() {
    return {};
  }

  @Get('search/filter')
  search(@Query() filter: FilterDto) {
    return filter;
  }

  @Post('partial')
  partialBody(@Body('title') title: string, @Body('count') count?: number) {
    return { title, count };
  }
}
`)

	ir, err := NewAnalyzer().Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
	}
	if ir.API.Name != "acme-collision-api" {
		t.Fatalf("api.name = %q, want acme-collision-api", ir.API.Name)
	}

	byName := indexTools(ir.Tools)

	// 1. Arg collision between @Param('id') and @Query('id')
	findOne := byName["items_find_one"]
	if len(findOne.ParamBindings) != 2 {
		t.Fatalf("expected 2 bindings on items_find_one, got %+v", findOne.ParamBindings)
	}
	if findOne.ParamBindings[0].ArgName == findOne.ParamBindings[1].ArgName {
		t.Fatalf("argName collision not resolved: %+v", findOne.ParamBindings)
	}

	// 2. Synthesized missing path params
	missing := byName["items_missing_params"]
	if len(missing.ParamBindings) != 2 || !missing.InputSchema.IsRequired("tenantId") || !missing.InputSchema.IsRequired("itemId") {
		t.Fatalf("expected synthesized tenantId and itemId required path params, got %+v", missing)
	}

	// 3. Expanded @Query() DTO
	search := byName["items_search"]
	if search.InputSchema.Properties["q"] == nil || search.InputSchema.Properties["limit"] == nil {
		t.Fatalf("expected expanded FilterDto query params, got %+v", search.InputSchema.Properties)
	}

	// 4. Merged partial @Body('title') + @Body('count') into single body object
	partial := byName["items_partial_body"]
	body := partial.InputSchema.Properties["body"]
	if body == nil || body.Properties["title"] == nil || body.Properties["count"] == nil || !body.IsRequired("title") || body.IsRequired("count") {
		t.Fatalf("expected merged partial body schema, got %+v", body)
	}
}

func TestAnalyzer_GuardsMultipartQueryAndImplicitHeaders(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("package.json", `{"name":"pelusky-sample","version":"1.0.0","dependencies":{"@nestjs/core":"^11.0.0"}}`)
	mustWrite("src/guards/jwt-auth.guard.ts", `export class JwtAuthGuard {}`)
	mustWrite("src/guards/admin.guard.ts", `
import { JwtAuthGuard } from './jwt-auth.guard';
export class AdminGuard extends JwtAuthGuard {}
`)
	mustWrite("src/items/items.controller.ts", `
import { Body, Controller, Get, Headers, Post, Query, UploadedFile, UseGuards, UseInterceptors } from '@nestjs/common';
import { FileInterceptor } from '@nestjs/platform-express';
import { AdminGuard } from '../guards/admin.guard';

@Controller('items')
export class ItemsController {
  @UseGuards(AdminGuard)
  @Post('upload')
  @UseInterceptors(FileInterceptor('file'))
  upload(@UploadedFile() file: any, @Body() dto: { name: string }) {
    return dto;
  }

  @Get('search')
  search(@Query() query: Record<string, string>) {
    return query;
  }

  @Post('login')
  login(@Body() body: { email: string }, @Headers('user-agent') userAgent: string) {
    return { body, userAgent };
  }
}
`)

	ir, err := NewAnalyzer().Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	byName := indexTools(ir.Tools)

	upload := byName["items_upload"]
	if len(upload.AuthIDs) != 1 || upload.AuthIDs[0] != "bearerAuth" {
		t.Fatalf("expected bearerAuth on AdminGuard endpoint, got %v", upload.AuthIDs)
	}
	hasMultipartWarn := false
	for _, w := range ir.Warnings {
		if w.Code == shared.CodeUnsupportedMultipart {
			hasMultipartWarn = true
			break
		}
	}
	if !hasMultipartWarn {
		t.Fatalf("expected UNSUPPORTED_MULTIPART warning, got %+v", ir.Warnings)
	}

	search := byName["items_search"]
	if search.InputSchema.IsRequired("query") {
		t.Fatalf("expected free-form @Query() Record to be optional, got required=%v", search.InputSchema.Required)
	}

	login := byName["items_login"]
	if login.InputSchema.IsRequired("userAgent") {
		t.Fatalf("expected implicit user-agent header to be optional, got required=%v", login.InputSchema.Required)
	}
}

func indexTools(tools []shared.ToolSpec) map[string]shared.ToolSpec {
	m := make(map[string]shared.ToolSpec, len(tools))
	for _, tool := range tools {
		m[tool.Name] = tool
	}
	return m
}

func toolNames(tools []shared.ToolSpec) []string {
	out := make([]string, 0, len(tools))
	for _, tool := range tools {
		out = append(out, tool.Name)
	}
	return out
}
