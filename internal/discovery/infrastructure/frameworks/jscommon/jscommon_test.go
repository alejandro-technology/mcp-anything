package jscommon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestLexerAndCallArgs(t *testing.T) {
	src := []byte(`
/**
 * Fetch user by ID.
 * @param {string} id - User identifier
 */
app.get('/api/v1/users/:id', authMiddleware, async (req, res) => {
  const label = ` + "`hello ${req.params.id}`" + `;
  // app.post('/fake', () => {})
  res.json({ id: req.params.id, label });
});
`)
	toks := Lex("app.ts", src)
	var lparen int = -1
	for i, tk := range toks {
		if tk.Kind == TokIdent && tk.Text == "get" && i+1 < len(toks) && toks[i+1].Kind == TokLParen {
			lparen = i + 1
			break
		}
	}
	if lparen < 0 {
		t.Fatalf("did not find .get(")
	}
	args, closeIdx := SplitCallArgs(src, toks, lparen)
	if closeIdx < 0 || len(args) != 3 {
		t.Fatalf("expected 3 args, got %d (close=%d)", len(args), closeIdx)
	}
	p, ok := ParseStringLiteral(args[0].Raw)
	if !ok || p != "/api/v1/users/:id" {
		t.Fatalf("arg[0] = %q (%v)", p, ok)
	}
	if args[1].Raw != "authMiddleware" {
		t.Fatalf("arg[1] = %q", args[1].Raw)
	}
	jsdoc := PrecedingJSDoc(toks, lparen-3)
	info := ParseJSDoc(jsdoc)
	if info.Summary != "Fetch user by ID." || info.Params["id"] != "User identifier" {
		t.Fatalf("unexpected jsdoc info: %+v", info)
	}
}

func TestNormalizeRoutePath(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{[]string{"/api/v1", "/users/:id"}, "/api/v1/users/{id}"},
		{[]string{"/api", "orders/:orderId{[0-9]+}/items/:itemId?"}, "/api/orders/{orderId}/items/{itemId}"},
		{[]string{"", "/"}, "/"},
		{[]string{"/users", "/:id(\\d+)"}, "/users/{id}"},
	}
	for _, tc := range cases {
		if got := NormalizeRoutePath(tc.parts...); got != tc.want {
			t.Errorf("NormalizeRoutePath(%v) = %q, want %q", tc.parts, got, tc.want)
		}
	}
}

func TestSchemaResolver_ZodJSONSchemaAndTS(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, content string) string {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	mustWrite("src/schemas.ts", `
import { z } from 'zod';

export const CreateTaskSchema = z.object({
  title: z.string().min(3).max(100).describe('Task title'),
  email: z.string().email().optional(),
  priority: z.enum(['low', 'medium', 'high']).default('medium'),
  count: z.coerce.number().int().min(1).max(50),
  tags: z.array(z.string()).optional(),
});

export interface UserDTO {
  /** User display name */
  name: string;
  age?: number;
  role: 'admin' | 'member';
}
`)

	mainFile := mustWrite("src/index.ts", `
import { CreateTaskSchema, UserDTO } from './schemas';
export const UpdateTaskSchema = CreateTaskSchema.partial();
export const bodySchema = {
  type: 'object',
  required: ['sku', 'qty'],
  properties: {
    sku: { type: 'string', minLength: 2, description: 'Product SKU' },
    qty: { type: 'integer', minimum: 1, maximum: 99 },
    status: { type: 'string', enum: ['active', 'archived'] },
  },
};
`)

	resolver := NewSchemaResolver(dir)

	// 1. Zod schema imported
	zodNode, _ := resolver.ResolveZodExpr(mainFile, "CreateTaskSchema", 1)
	if zodNode.Type != shared.TypeObject {
		t.Fatalf("expected object, got %s", zodNode.Type)
	}
	if zodNode.Properties["title"] == nil || *zodNode.Properties["title"].MinLength != 3 || zodNode.Properties["title"].Description != "Task title" {
		t.Fatalf("unexpected title schema: %+v", zodNode.Properties["title"])
	}
	if zodNode.Properties["count"] == nil || zodNode.Properties["count"].Type != shared.TypeInteger {
		t.Fatalf("unexpected count schema: %+v", zodNode.Properties["count"])
	}
	if !zodNode.IsRequired("title") || !zodNode.IsRequired("count") || zodNode.IsRequired("email") || zodNode.IsRequired("priority") {
		t.Fatalf("unexpected required: %v", zodNode.Required)
	}

	// 2. Partial Zod schema
	partialNode, _ := resolver.ResolveZodExpr(mainFile, "UpdateTaskSchema", 2)
	if len(partialNode.Required) != 0 || len(partialNode.Properties) != 5 {
		t.Fatalf("unexpected partial schema: props=%d req=%v", len(partialNode.Properties), partialNode.Required)
	}

	// 3. Fastify JSON Schema object
	jsonNode, _ := resolver.ParseJSONSchemaObject(mainFile, "bodySchema")
	if jsonNode.Type != shared.TypeObject || !jsonNode.IsRequired("sku") || jsonNode.Properties["qty"].Type != shared.TypeInteger {
		t.Fatalf("unexpected JSON schema: %+v", jsonNode)
	}

	// 4. Imported TypeScript interface
	tsNode, _ := resolver.ResolveTSType(mainFile, "UserDTO", 3)
	if tsNode.Type != shared.TypeObject || !tsNode.IsRequired("name") || tsNode.IsRequired("age") || len(tsNode.Properties["role"].Enum) != 2 {
		t.Fatalf("unexpected TS interface schema: %+v", tsNode)
	}
}

func TestProjectDetectAndBuildIR(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
		"name": "@acme/tasks-api",
		"version": "2.1.0",
		"description": "Tasks REST API",
		"dependencies": { "express": "^4.19.0" }
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "server.ts"), []byte(`
const PORT = process.env.PORT || 4100;
app.listen(PORT, () => console.log('listening'));
`), 0o644); err != nil {
		t.Fatal(err)
	}

	ok, err := DetectDependency(context.Background(), dir, "express.detect", "express")
	if err != nil || !ok {
		t.Fatalf("DetectDependency = %v, %v", ok, err)
	}
	files, err := WalkSourceFiles(context.Background(), dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("WalkSourceFiles = %v, %v", files, err)
	}
	if port := DetectPort(dir, files, 3000); port != 4100 {
		t.Fatalf("DetectPort = %d, want 4100", port)
	}
	pkg, err := ReadPackageJSON(dir)
	if err != nil {
		t.Fatal(err)
	}
	ir, err := BuildIR(BuildOptions{
		Framework:   "express",
		RootDir:     dir,
		Package:     pkg,
		Port:        4100,
		GeneratedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
		Endpoints: []EndpointSpec{
			{
				Method:            shared.MethodGet,
				Path:              "/api/v1/tasks/:id",
				Summary:           "Get task",
				Description:       "Fetch task by ID",
				DescriptionSource: shared.DescriptionJSDoc,
				Params: []ParamSpec{
					{WireName: "expand", In: shared.ParamInQuery, Schema: &shared.SchemaNode{Type: shared.TypeBoolean}},
				},
				RequiresBearerAuth: true,
				RelFile:            "src/server.ts",
				Line:               10,
			},
			{
				Method:       shared.MethodPost,
				Path:         "/api/v1/tasks",
				BodySchema:   &shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{"title": {Type: shared.TypeString}}, Required: []string{"title"}},
				BodyRequired: true,
				RelFile:      "src/server.ts",
				Line:         20,
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildIR: %v", err)
	}
	if ir.Source.Type != shared.SourceLocal || ir.Source.SpecFormat != shared.SpecTSAST || ir.Source.Framework != "express" {
		t.Fatalf("unexpected source: %+v", ir.Source)
	}
	if ir.API.BaseURL != "http://localhost:4100" || len(ir.Tools) != 2 || len(ir.Auth) != 1 {
		t.Fatalf("unexpected IR: base=%s tools=%d auth=%d", ir.API.BaseURL, len(ir.Tools), len(ir.Auth))
	}
	if ir.Tools[0].HTTP.Path != "/api/v1/tasks/{id}" || ir.Tools[0].Group != "tasks" {
		t.Fatalf("unexpected tool[0]: %+v", ir.Tools[0])
	}
}
