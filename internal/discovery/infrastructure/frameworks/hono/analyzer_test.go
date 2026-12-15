package hono

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func testdataHonoDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "..", "testdata", "hono")
	return filepath.Clean(dir)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findTool(t *testing.T, ir *shared.IR, method shared.HTTPMethod, path string) shared.ToolSpec {
	t.Helper()
	for _, tool := range ir.Tools {
		if tool.HTTP.Method == method && tool.HTTP.Path == path {
			return tool
		}
	}
	names := make([]string, 0, len(ir.Tools))
	for _, tool := range ir.Tools {
		names = append(names, string(tool.HTTP.Method)+" "+tool.HTTP.Path)
	}
	t.Fatalf("missing tool %s %s (got %v)", method, path, names)
	return shared.ToolSpec{}
}

func TestAnalyzer_Name(t *testing.T) {
	if got := NewAnalyzer().Name(); got != "hono" {
		t.Fatalf("Name() = %q, want hono", got)
	}
}

func TestAnalyzer_Detect(t *testing.T) {
	t.Parallel()
	analyzer := NewAnalyzer()
	ctx := context.Background()

	t.Run("positive fixture", func(t *testing.T) {
		ok, err := analyzer.Detect(ctx, testdataHonoDir(t))
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if !ok {
			t.Fatal("Detect() = false, want true")
		}
	})

	t.Run("empty dir", func(t *testing.T) {
		dir := t.TempDir()
		ok, err := analyzer.Detect(ctx, dir)
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if ok {
			t.Fatal("Detect() = true for empty dir, want false")
		}
	})

	t.Run("express dir", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"name":"express-app","version":"1.0.0","dependencies":{"express":"^4.19.0"}}`)
		writeFile(t, dir, "index.js", "const express = require('express'); const app = express(); app.get('/', (req, res) => res.send('ok'));\n")
		ok, err := analyzer.Detect(ctx, dir)
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if ok {
			t.Fatal("Detect() = true for express dir, want false")
		}
	})

	t.Run("nestjs dir", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"name":"nest-app","version":"1.0.0","dependencies":{"@nestjs/core":"^10.0.0","@nestjs/common":"^10.0.0"}}`)
		writeFile(t, dir, "src/main.ts", "import { NestFactory } from '@nestjs/core';\n")
		ok, err := analyzer.Detect(ctx, dir)
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if ok {
			t.Fatal("Detect() = true for nestjs dir, want false")
		}
	})

	t.Run("nestjs plus hono is rejected", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"name":"mixed","version":"1.0.0","dependencies":{"hono":"^4.5.0","@nestjs/core":"^10.0.0"}}`)
		writeFile(t, dir, "src/index.ts", "import { Hono } from 'hono';\nconst app = new Hono();\n")
		ok, err := analyzer.Detect(ctx, dir)
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if ok {
			t.Fatal("Detect() = true for mixed nestjs+hono dir, want false")
		}
	})

	t.Run("hono dependency without source files", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "package.json", `{"name":"empty-hono","version":"1.0.0","dependencies":{"hono":"^4.5.0"}}`)
		ok, err := analyzer.Detect(ctx, dir)
		if err != nil {
			t.Fatalf("Detect() error: %v", err)
		}
		if ok {
			t.Fatal("Detect() = true without source files, want false")
		}
	})
}

func TestAnalyzer_AnalyzeFixture(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	analyzer := NewAnalyzer(WithClock(func() time.Time { return fixedNow }))
	dir := testdataHonoDir(t)

	ir, err := analyzer.Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
	}

	if ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecTSAST || ir.Source.Framework != "hono" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if ir.Source.Location == "" {
		t.Fatal("source.location is empty")
	}
	if ir.API.Name != "hono-notes-api" || ir.API.Version != "1.0.0" {
		t.Fatalf("unexpected api metadata: %+v", ir.API)
	}
	if ir.API.BaseURL != "http://localhost:8787" {
		t.Fatalf("api.baseUrl = %q, want http://localhost:8787", ir.API.BaseURL)
	}
	if ir.GeneratedAt != "2026-12-15T12:00:00Z" {
		t.Fatalf("generatedAt = %q", ir.GeneratedAt)
	}

	groups := ir.Groups()
	groupSet := map[string]bool{}
	for _, g := range groups {
		groupSet[g] = true
	}
	for _, want := range []string{"notes", "health"} {
		if !groupSet[want] {
			t.Errorf("missing group %q (got %v)", want, groups)
		}
	}

	if len(ir.Tools) != 6 {
		t.Fatalf("expected 6 tools, got %d", len(ir.Tools))
	}
	if len(ir.Auth) != 1 || ir.Auth[0].ID != "bearerAuth" || ir.Auth[0].Type != shared.AuthBearer {
		t.Fatalf("expected single bearerAuth scheme, got %+v", ir.Auth)
	}

	// GET /api/v1/notes -> zValidator('query', ListNotesQuerySchema)
	list := findTool(t, ir, shared.MethodGet, "/api/v1/notes")
	if list.Group != "notes" {
		t.Errorf("list group = %q, want notes", list.Group)
	}
	if len(list.AuthIDs) != 1 || list.AuthIDs[0] != "bearerAuth" {
		t.Errorf("list authIds = %+v, want [bearerAuth]", list.AuthIDs)
	}
	if list.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("list descriptionSource = %q, want jsdoc", list.DescriptionSource)
	}
	if list.Description == "" || list.Summary == "" {
		t.Errorf("list expected non-empty jsdoc summary/description, got %+v", list)
	}
	if list.HTTP.ContentType != shared.ContentTypeNone {
		t.Errorf("list contentType = %q, want empty", list.HTTP.ContentType)
	}
	q := list.InputSchema.Properties["q"]
	if q == nil || q.Type != shared.TypeString || list.InputSchema.IsRequired("q") {
		t.Errorf("unexpected q query schema: %+v (required=%v)", q, list.InputSchema.IsRequired("q"))
	}
	limit := list.InputSchema.Properties["limit"]
	if limit == nil || limit.Type != shared.TypeInteger || list.InputSchema.IsRequired("limit") {
		t.Errorf("unexpected limit query schema: %+v", limit)
	}
	if limit != nil && (limit.Minimum == nil || *limit.Minimum != 1 || limit.Maximum == nil || *limit.Maximum != 100) {
		t.Errorf("unexpected limit min/max: %+v", limit)
	}
	offset := list.InputSchema.Properties["offset"]
	if offset == nil || offset.Type != shared.TypeInteger {
		t.Errorf("unexpected offset query schema: %+v", offset)
	}
	bindingsByWire := map[string]shared.ParamBinding{}
	for _, b := range list.ParamBindings {
		bindingsByWire[string(b.In)+":"+b.WireName] = b
	}
	for _, wire := range []string{"q", "limit", "offset"} {
		if _, ok := bindingsByWire[string(shared.ParamInQuery)+":"+wire]; !ok {
			t.Errorf("missing query binding for %q (got %+v)", wire, list.ParamBindings)
		}
	}

	// GET /api/v1/notes/{id} -> zValidator('param', NoteParamSchema)
	getOne := findTool(t, ir, shared.MethodGet, "/api/v1/notes/{id}")
	if getOne.Group != "notes" || len(getOne.AuthIDs) != 1 || getOne.AuthIDs[0] != "bearerAuth" {
		t.Errorf("unexpected getOne metadata: %+v", getOne)
	}
	if getOne.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("getOne descriptionSource = %q, want jsdoc", getOne.DescriptionSource)
	}
	idParam := getOne.InputSchema.Properties["id"]
	if idParam == nil || idParam.Type != shared.TypeString || !getOne.InputSchema.IsRequired("id") {
		t.Errorf("unexpected id path schema: %+v", idParam)
	}
	if idParam != nil && (idParam.MinLength == nil || *idParam.MinLength != 1) {
		t.Errorf("id minLength = %+v, want 1", idParam.MinLength)
	}
	if len(getOne.ParamBindings) != 1 || getOne.ParamBindings[0].In != shared.ParamInPath || getOne.ParamBindings[0].WireName != "id" {
		t.Errorf("unexpected getOne bindings: %+v", getOne.ParamBindings)
	}

	// POST /api/v1/notes -> zValidator('json', CreateNoteSchema)
	create := findTool(t, ir, shared.MethodPost, "/api/v1/notes")
	if create.HTTP.ContentType != shared.ContentTypeJSON {
		t.Errorf("create contentType = %q, want application/json", create.HTTP.ContentType)
	}
	if len(create.AuthIDs) != 1 || create.AuthIDs[0] != "bearerAuth" {
		t.Errorf("create authIds = %+v", create.AuthIDs)
	}
	if create.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("create descriptionSource = %q, want jsdoc", create.DescriptionSource)
	}
	body := create.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("create body schema missing/not object: %+v", body)
	}
	if !create.InputSchema.IsRequired("body") {
		t.Error("create body should be required")
	}
	if !body.IsRequired("title") || !body.IsRequired("content") || body.IsRequired("tags") {
		t.Errorf("unexpected CreateNoteSchema required fields: %+v", body.Required)
	}
	title := body.Properties["title"]
	if title == nil || title.Type != shared.TypeString || title.MinLength == nil || *title.MinLength != 1 || title.MaxLength == nil || *title.MaxLength != 120 {
		t.Errorf("unexpected title schema: %+v", title)
	}
	tags := body.Properties["tags"]
	if tags == nil || tags.Type != shared.TypeArray || tags.Items == nil || tags.Items.Type != shared.TypeString {
		t.Errorf("unexpected tags schema: %+v", tags)
	}

	// PATCH /api/v1/notes/{id} -> param + json UpdateNoteSchema
	patch := findTool(t, ir, shared.MethodPatch, "/api/v1/notes/{id}")
	if patch.HTTP.ContentType != shared.ContentTypeJSON || len(patch.AuthIDs) != 1 {
		t.Errorf("unexpected patch http/auth: %+v %+v", patch.HTTP, patch.AuthIDs)
	}
	if patch.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("patch descriptionSource = %q, want jsdoc", patch.DescriptionSource)
	}
	patchBody := patch.InputSchema.Properties["body"]
	if patchBody == nil || patchBody.Type != shared.TypeObject || len(patchBody.Required) != 0 {
		t.Errorf("expected UpdateNoteSchema all-optional body, got %+v", patchBody)
	}
	if patchBody != nil && patchBody.Properties["title"] == nil {
		t.Errorf("missing title in UpdateNoteSchema: %+v", patchBody.Properties)
	}
	if patch.InputSchema.Properties["id"] == nil {
		t.Errorf("missing id param on patch: %+v", patch.InputSchema.Properties)
	}

	// DELETE /api/v1/notes/{id}
	del := findTool(t, ir, shared.MethodDelete, "/api/v1/notes/{id}")
	if del.Group != "notes" || len(del.AuthIDs) != 1 || del.AuthIDs[0] != "bearerAuth" {
		t.Errorf("unexpected delete metadata: %+v", del)
	}
	if !del.Annotations.DestructiveHint {
		t.Error("delete should be destructive")
	}
	if del.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("delete descriptionSource = %q, want jsdoc", del.DescriptionSource)
	}
	if del.InputSchema.Properties["id"] == nil {
		t.Errorf("missing id param on delete: %+v", del.InputSchema.Properties)
	}

	// GET /health -> no auth, synthesized description
	health := findTool(t, ir, shared.MethodGet, "/health")
	if health.Group != "health" {
		t.Errorf("health group = %q, want health", health.Group)
	}
	if len(health.AuthIDs) != 0 {
		t.Errorf("health authIds = %+v, want none", health.AuthIDs)
	}
	if health.DescriptionSource != shared.DescriptionSynthesized {
		t.Errorf("health descriptionSource = %q, want synthesized", health.DescriptionSource)
	}
	if !health.Annotations.ReadOnlyHint || health.Annotations.DestructiveHint {
		t.Errorf("unexpected health annotations: %+v", health.Annotations)
	}
}

func TestAnalyzer_Deterministic(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	analyzer := NewAnalyzer(WithClock(func() time.Time { return fixedNow }))
	dir := testdataHonoDir(t)

	ir1, err := analyzer.Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() run 1 error: %v", err)
	}
	ir2, err := analyzer.Analyze(context.Background(), dir)
	if err != nil {
		t.Fatalf("Analyze() run 2 error: %v", err)
	}
	b1, err := json.Marshal(ir1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := json.Marshal(ir2)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatalf("non-deterministic output:\nrun1=%s\nrun2=%s", b1, b2)
	}
}

func TestAnalyzer_ChainedRoutesPerRouteAuthHeaderAndNamedHandler(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "package.json", `{"name":"hono-extra-api","version":"1.0.0","dependencies":{"hono":"^4.5.0","@hono/zod-validator":"^0.3.0","zod":"^3.23.0"}}`)
	writeFile(t, root, "src/index.ts", `
import { Hono } from 'hono';
import { zValidator } from '@hono/zod-validator';
import { z } from 'zod';

const app = new Hono();

/**
 * Echo handler reading query and header directly.
 */
function echoHandler(c) {
  const q = c.req.query('q');
  const tenant = c.req.header('X-Tenant-Id');
  return c.json({ q, tenant });
}

const HeaderSchema = z.object({
  'x-tenant-id': z.string(),
});

app.get('/a', echoHandler).post('/a', (c) => c.json({}));

app.get('/secure/:id', requireAuth, zValidator('header', HeaderSchema), (c) => {
  return c.json({ id: c.req.param('id') });
});

app.use('/admin/*', jwt({ secret: 's' }));
app.get('/admin/users', (c) => c.json([]));

const sub = new Hono().basePath('/v2');
sub.get('/items', (c) => c.json([]));
app.route('/sub', sub);
`)

	ir, err := NewAnalyzer().Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
	}

	// Chained routes: GET and POST /a
	getA := findTool(t, ir, shared.MethodGet, "/a")
	if getA.DescriptionSource != shared.DescriptionJSDoc {
		t.Errorf("getA descriptionSource = %q, want jsdoc from handler", getA.DescriptionSource)
	}
	if getA.InputSchema.Properties["q"] == nil {
		t.Errorf("getA missing q from c.req.query: %+v", getA.InputSchema.Properties)
	}
	if getA.InputSchema.Properties["x_tenant_id"] == nil {
		t.Errorf("getA missing header from c.req.header: %+v", getA.InputSchema.Properties)
	}
	getAHeaderBindingOK := false
	for _, b := range getA.ParamBindings {
		if b.In == shared.ParamInHeader && b.WireName == "X-Tenant-Id" {
			getAHeaderBindingOK = true
		}
	}
	if !getAHeaderBindingOK {
		t.Errorf("getA missing header binding for X-Tenant-Id: %+v", getA.ParamBindings)
	}
	findTool(t, ir, shared.MethodPost, "/a")

	// Per-route auth + header zValidator + handler path param
	secure := findTool(t, ir, shared.MethodGet, "/secure/{id}")
	if len(secure.AuthIDs) != 1 || secure.AuthIDs[0] != "bearerAuth" {
		t.Errorf("secure authIds = %+v, want bearerAuth", secure.AuthIDs)
	}
	if secure.InputSchema.Properties["id"] == nil || !secure.InputSchema.IsRequired("id") {
		t.Errorf("secure missing required id: %+v", secure.InputSchema.Properties)
	}
	secureHeader := secure.InputSchema.Properties["x_tenant_id"]
	if secureHeader == nil || secureHeader.Type != shared.TypeString {
		t.Errorf("secure missing x-tenant-id header schema: %+v", secure.InputSchema.Properties)
	}
	headerBindingOK := false
	for _, b := range secure.ParamBindings {
		if b.In == shared.ParamInHeader && b.WireName == "x-tenant-id" {
			headerBindingOK = true
		}
	}
	if !headerBindingOK {
		t.Errorf("secure missing header binding: %+v", secure.ParamBindings)
	}

	// Scope-level auth via jwt on /admin/*
	admin := findTool(t, ir, shared.MethodGet, "/admin/users")
	if len(admin.AuthIDs) != 1 || admin.AuthIDs[0] != "bearerAuth" {
		t.Errorf("admin authIds = %+v, want bearerAuth from jwt scope", admin.AuthIDs)
	}

	// Sub-app with basePath mounted via route -> /sub/v2/items
	items := findTool(t, ir, shared.MethodGet, "/sub/v2/items")
	if len(items.AuthIDs) != 0 {
		t.Errorf("items authIds = %+v, want none", items.AuthIDs)
	}
}

func TestAnalyzer_NamedImportMount(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, root, "package.json", `{"name":"hono-named-import-api","version":"1.0.0","dependencies":{"hono":"^4.5.0"}}`)
	writeFile(t, root, "src/routes/users.ts", `
import { Hono } from 'hono';

export const usersApp = new Hono();

usersApp.get('/me', (c) => c.json({ id: 'me' }));
`)
	writeFile(t, root, "src/index.ts", `
import { Hono } from 'hono';
import { usersApp } from './routes/users';

const app = new Hono();

app.route('/users', usersApp);
`)

	ir, err := NewAnalyzer().Analyze(context.Background(), root)
	if err != nil {
		t.Fatalf("Analyze() error: %v", err)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Fatalf("ir.Validate() failed: %v (diags=%+v)", err, diags)
	}
	tool := findTool(t, ir, shared.MethodGet, "/users/me")
	if tool.Group != "users" {
		t.Errorf("group = %q, want users", tool.Group)
	}
}
