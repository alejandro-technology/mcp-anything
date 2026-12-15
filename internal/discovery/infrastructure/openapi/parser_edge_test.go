package openapi_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/openapi"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// parseInline parsea un spec embebido y exige un IR válido (0 errores).
func parseInline(t *testing.T, spec string, sourceType shared.SourceType, location string, override string) *shared.IR {
	t.Helper()
	ir, err := openapi.NewParser(openapi.WithClock(fixedClock)).Parse(
		context.Background(), []byte(spec), location, sourceType, override)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	diags, err := ir.Validate()
	if err != nil {
		var detail []string
		for _, d := range diags.Errors() {
			detail = append(detail, d.String())
		}
		t.Fatalf("IR inválido:\n%s\nIR: %s", strings.Join(detail, "\n"), jsonDump(t, ir))
	}
	return ir
}

func jsonDump(t *testing.T, ir *shared.IR) string {
	t.Helper()
	raw, _, err := shared.Marshal(ir)
	if err != nil {
		return "<no serializable>"
	}
	return string(raw)
}

const tinyBase = `openapi: 3.0.0
info: {title: Tiny, version: "1"}
servers: [{url: "https://tiny.example.com"}]
paths: {}
`

func TestParse_CyclicRef(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Tree, version: "1"}
servers: [{url: "https://tree.example.com"}]
paths:
  /nodes:
    post:
      operationId: create_node
      requestBody:
        required: true
        content:
          application/json:
            schema: { $ref: "#/components/schemas/Node" }
      responses:
        "200": {description: ok}
components:
  schemas:
    Node:
      type: object
      required: [name]
      properties:
        name: {type: string}
        parent: { $ref: "#/components/schemas/Node" }
        children:
          type: array
          items: { $ref: "#/components/schemas/Node" }
        meta: { $ref: "#/components/schemas/Missing" }
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "tree.yaml", "")
	tool := findToolMust(t, ir, "create_node")
	body := tool.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("body = %+v", body)
	}
	parent := body.Properties["parent"]
	if parent == nil || parent.Type != shared.TypeAny {
		t.Errorf("parent (ciclo) debe degradarse a any: %+v", parent)
	}
	children := body.Properties["children"]
	if children == nil || children.Type != shared.TypeArray || children.Items == nil || children.Items.Type != shared.TypeAny {
		t.Errorf("children/items cíclico debe ser array de any: %+v", children)
	}
	if warningCount(ir, shared.CodeRefCycle) < 2 {
		t.Errorf("se esperaban >=2 warnings REF_CYCLE, obtenido %d (%+v)", warningCount(ir, shared.CodeRefCycle), ir.Warnings)
	}
	if warningCount(ir, shared.CodeUnresolvedRef) != 1 {
		t.Errorf("se esperaba 1 warning REF_UNRESOLVED por Missing")
	}
}

func TestParse_UnresolvedAndExternalRef(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Refs, version: "1"}
servers: [{url: "https://refs.example.com"}]
paths:
  /things:
    post:
      operationId: create_thing
      requestBody:
        content:
          application/json:
            schema:
              type: object
              properties:
                local: { $ref: "#/components/schemas/Absent" }
                external: { $ref: "https://other.example.com/schema.json#/Foo" }
                otherFile: { $ref: "common.yaml#/components/schemas/Base" }
      responses:
        "200": {description: ok}
`
	ir := parseInline(t, spec, shared.SourceHTTPOpenAPI, "https://refs.example.com/openapi.json", "")
	tool := findToolMust(t, ir, "create_thing")
	body := tool.InputSchema.Properties["body"]
	for _, name := range []string{"local", "external", "otherFile"} {
		node := body.Properties[name]
		if node == nil || node.Type != shared.TypeAny {
			t.Errorf("%s debe degradarse a any: %+v", name, node)
		}
	}
	if got := warningCount(ir, shared.CodeUnresolvedRef); got != 3 {
		t.Errorf("warnings REF_UNRESOLVED = %d, esperadas 3", got)
	}
}

func TestParse_OpenAPI31NullableArraysAndTypes(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.1.0
info: {title: V31, version: "1"}
servers: [{url: "https://v31.example.com"}]
paths:
  /items:
    post:
      operationId: create_item
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [id]
              properties:
                id: { type: ["string", "null"] }
                tags:
                  type: ["array", "null"]
                  items: { type: ["string", "null"] }
                score: { type: ["integer", "number"] }
                anything: true
                never: false
                count: { type: integer, exclusiveMinimum: 5 }
                ratio: { type: number, exclusiveMaximum: 1.5 }
                kind: { enum: ["a", "b"] }
      responses:
        "200": {description: ok}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "v31.yaml", "")
	if ir.Source.SpecFormat != shared.SpecOpenAPI31 {
		t.Errorf("specFormat = %q", ir.Source.SpecFormat)
	}
	tool := findToolMust(t, ir, "create_item")
	body := tool.InputSchema.Properties["body"]

	id := body.Properties["id"]
	if id == nil || id.Type != shared.TypeString || !id.Nullable {
		t.Errorf("id = %+v", id)
	}
	tags := body.Properties["tags"]
	if tags == nil || tags.Type != shared.TypeArray || !tags.Nullable {
		t.Fatalf("tags = %+v", tags)
	}
	if tags.Items == nil || tags.Items.Type != shared.TypeString || !tags.Items.Nullable {
		t.Errorf("tags.items = %+v", tags.Items)
	}
	score := body.Properties["score"]
	if score == nil || score.Type != shared.TypeAny {
		t.Errorf("score con dos tipos debe ser any: %+v", score)
	}
	if warningCount(ir, shared.CodeUnsupportedType) == 0 {
		t.Errorf("se esperaba warning por type multi-valores")
	}
	anything := body.Properties["anything"]
	if anything == nil || anything.Type != shared.TypeAny {
		t.Errorf("schema booleano true = any: %+v", anything)
	}
	never := body.Properties["never"]
	if never == nil || never.Type != shared.TypeAny {
		t.Errorf("schema booleano false = any: %+v", never)
	}
	count := body.Properties["count"]
	if count == nil || count.Type != shared.TypeInteger || count.Minimum == nil || *count.Minimum != 6 {
		t.Errorf("exclusiveMinimum 5 en integer => minimum 6: %+v", count)
	}
	ratio := body.Properties["ratio"]
	if ratio == nil || ratio.Maximum == nil || *ratio.Maximum != 1.5 {
		t.Errorf("exclusiveMaximum 1.5: %+v", ratio)
	}
	kind := body.Properties["kind"]
	if kind == nil || kind.Type != shared.TypeString || len(kind.Enum) != 2 {
		t.Errorf("enum sin type debe inferirse string: %+v", kind)
	}
	if !tool.InputSchema.IsRequired("body") {
		t.Errorf("body requerido")
	}
}

func TestParse_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		data  string
		kind  shared.ErrorKind
		where string
	}{
		{"vacío", "", shared.KindSpecInvalid, "vacío"},
		{"no objeto raíz", `- 1
- 2`, shared.KindSpecInvalid, "objeto"},
		{"mal formado", `{"openapi": "3.0.0", "paths": `, shared.KindSpecInvalid, "mal formado"},
		{"sin versión", `{"title": "x", "paths": {}}`, shared.KindUnsupportedSpec, "no declara"},
		{"openapi 3.2", `{"openapi": "3.2.0", "info": {"title":"t","version":"1"}, "paths": {}}`, shared.KindUnsupportedSpec, "no soportado"},
		{"swagger 1.2", `{"swagger": "1.2", "basePath": "/"} `, shared.KindUnsupportedSpec, "no soportado"},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := openapi.NewParser().Parse(context.Background(), []byte(tc.data), "https://x/y.json", shared.SourceHTTPOpenAPI, "")
			if shared.KindOf(err) != tc.kind {
				t.Fatalf("kind = %q, esperado %q (err=%v)", shared.KindOf(err), tc.kind, err)
			}
			if !strings.Contains(err.Error(), tc.where) {
				t.Errorf("mensaje %q sin %q", err.Error(), tc.where)
			}
			if errors.Is(err, shared.ErrSpecInvalid) != (tc.kind == shared.KindSpecInvalid) {
				t.Errorf("errors.Is no coincide con el kind: %v", err)
			}
		})
	}

	t.Run("sourceType no openapi", func(t *testing.T) {
		t.Parallel()
		_, err := openapi.NewParser().Parse(context.Background(), []byte(tinyBase), "x", shared.SourceLocalNestJS, "")
		if shared.KindOf(err) != shared.KindInvalidInput {
			t.Fatalf("kind = %q", shared.KindOf(err))
		}
	})

	t.Run("contexto cancelado", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := openapi.NewParser().Parse(ctx, []byte(tinyBase), "x", shared.SourceFileOpenAPI, "")
		if err == nil {
			t.Fatal("se esperaba error")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("errors.Is(context.Canceled) = false (%v)", err)
		}
	})
}

func TestParse_MinimalSpecDefaults(t *testing.T) {
	t.Parallel()
	ir := parseInline(t, tinyBase, shared.SourceFileOpenAPI, "tiny.yaml", "")

	if ir.API.Name != "tiny" {
		t.Errorf("name = %q", ir.API.Name)
	}
	if ir.API.Version != "1" {
		t.Errorf("version = %q", ir.API.Version)
	}
	if ir.API.BaseURL != "https://tiny.example.com" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if len(ir.Tools) != 0 {
		t.Errorf("tools = %v", toolNames(ir))
	}
	if ir.Tools == nil {
		t.Errorf("Tools debe ser slice vacío, no nil")
	}
	if ir.IRVersion != shared.IRVersion || ir.GeneratedAt != "2026-12-15T12:00:00Z" {
		t.Errorf("header = %+v", *ir)
	}
	if warningCount(ir, shared.CodeNoTools) != 1 {
		t.Errorf("se esperaba 1 warning IR_NO_TOOLS: %+v", ir.Warnings)
	}
	if !strings.Contains(ir.API.Instructions, "Tiny") {
		t.Errorf("instructions = %q", ir.API.Instructions)
	}
}

func TestParse_NoServersFallsBackToLocalhost(t *testing.T) {
	t.Parallel()
	spec := `swagger: "2.0"
info: {title: Bare}
paths:
  /x:
    get:
      operationId: get_x
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "bare.yaml", "")
	if ir.API.BaseURL != "http://localhost:3000" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if warningCount(ir, shared.CodeRequired) < 2 {
		t.Errorf("se esperaban warnings por baseUrl y version sintéticos: %+v", ir.Warnings)
	}
	if ir.API.Version != shared.DefaultAPIVersion {
		t.Errorf("version = %q, esperaba el default %q", ir.API.Version, shared.DefaultAPIVersion)
	}
	if !shared.APINamePattern.MatchString(ir.API.Name) {
		t.Errorf("api.name = %q", ir.API.Name)
	}
	tool := findToolMust(t, ir, "get_x")
	if tool.DescriptionSource != shared.DescriptionSynthesized {
		t.Errorf("descriptionSource = %q", tool.DescriptionSource)
	}
	if !strings.Contains(tool.Description, "GET /x") {
		t.Errorf("description = %q", tool.Description)
	}
}

func TestParse_SpecWithoutInfoOrPaths(t *testing.T) {
	t.Parallel()

	// ni info ni servers: todo el api.* se sintetiza y el IR sigue siendo válido.
	ir := parseInline(t, `{"openapi":"3.0.0","paths":{}}`, shared.SourceHTTPOpenAPI, "https://bare-api.example.com/docs", "")
	if ir.API.Title != "bare-api.example.com" {
		t.Errorf("title = %q", ir.API.Title)
	}
	if !shared.APINamePattern.MatchString(ir.API.Name) || ir.API.Name == "" {
		t.Errorf("name = %q", ir.API.Name)
	}
	if ir.API.Version != shared.DefaultAPIVersion {
		t.Errorf("version = %q", ir.API.Version)
	}
	if ir.API.BaseURL != "http://localhost:3000" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if ir.API.Description == "" || ir.API.Instructions == "" {
		t.Errorf("description/instructions vacíos: %q / %q", ir.API.Description, ir.API.Instructions)
	}

	// location no URL (ruta local): título derivado del fallback.
	ir2 := parseInline(t, `{"swagger":"2.0","paths":{"/a":{"get":{"responses":{"200":{"description":"ok"}}}}}}`,
		shared.SourceFileOpenAPI, "/tmp/spec.json", "")
	if ir2.API.Title == "" || ir2.API.Name == "" {
		t.Errorf("api = %+v", ir2.API)
	}
	if len(ir2.Tools) != 1 {
		t.Errorf("tools = %v", toolNames(ir2))
	}
}

func TestParse_RelativeServerResolvesAgainstLocation(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Relative, version: "1"}
servers:
  - url: ../api/v2
paths: {}
`
	ir := parseInline(t, spec, shared.SourceHTTPOpenAPI, "https://host/docs/index.html", "")
	if ir.API.BaseURL != "https://host/api/v2" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
}

func TestParse_ServerVariablesAndBadServer(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Vars, version: "1"}
servers:
  - url: https://{region}.example.com/{basePath}
    variables:
      region: { default: eu }
      basePath: { default: api }
paths: {}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "vars.yaml", "")
	if ir.API.BaseURL != "https://eu.example.com/api" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}

	bad := `openapi: 3.0.0
info: {title: Bad, version: "1"}
servers:
  - url: "javascript:alert(1)"
  - url: https://good.example.com
paths: {}
`
	ir2 := parseInline(t, bad, shared.SourceFileOpenAPI, "bad.yaml", "")
	if ir2.API.BaseURL != "https://good.example.com" {
		t.Errorf("baseUrl = %q", ir2.API.BaseURL)
	}
	if warningCount(ir2, shared.CodeInvalidFormat) != 1 {
		t.Errorf("warnings = %+v", ir2.Warnings)
	}
}

func TestParse_PathWithoutPathParameters(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Missing, version: "1"}
servers: [{url: "https://m.example.com"}]
paths:
  /orders/{orderId}/items/{sku}:
    get:
      operationId: get_order_item
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "missing.yaml", "")
	tool := findToolMust(t, ir, "get_order_item")
	if len(tool.ParamBindings) != 2 {
		t.Fatalf("bindings = %+v", tool.ParamBindings)
	}
	for _, b := range tool.ParamBindings {
		if b.In != shared.ParamInPath || !tool.InputSchema.IsRequired(b.ArgName) {
			t.Errorf("binding de ruta sintético inválido: %+v", b)
		}
	}
	if warningCount(ir, shared.CodePartialDTO) != 2 {
		t.Errorf("se esperaban 2 warnings de placeholder sintetizado: %+v", ir.Warnings)
	}
}

func TestParse_BodyArgumentCollision(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Collide, version: "1"}
servers: [{url: "https://c.example.com"}]
paths:
  /upload:
    post:
      operationId: upload
      parameters:
        - {name: body, in: query, schema: {type: string}}
        - {name: BODY, in: header, schema: {type: string}}
        - {name: "bad header", in: header, schema: {type: string}}
        - {name: session, in: cookie, schema: {type: string}}
      requestBody:
        required: true
        content:
          application/json:
            schema: {type: object, properties: {a: {type: string}}}
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "collide.yaml", "")
	tool := findToolMust(t, ir, "upload")

	args := map[string]bool{}
	for _, b := range tool.ParamBindings {
		args[b.ArgName] = true
	}
	if !args["body"] || !args["body_2"] {
		t.Errorf("colisión body/query no resuelta: %+v", tool.ParamBindings)
	}
	for name := range tool.InputSchema.Properties {
		if !args[name] {
			t.Errorf("propiedad %q sin binding", name)
		}
	}
	if warningCount(ir, shared.CodeUnsupportedType) == 0 {
		t.Errorf("se esperaba warning por el parámetro cookie")
	}
	if warningCount(ir, shared.CodeInvalidFormat) == 0 {
		t.Errorf("se esperaba warning por el header con espacio")
	}
}

func TestParse_Swagger2BasicAuthAndFormData(t *testing.T) {
	t.Parallel()
	spec := `swagger: "2.0"
info: {title: Legacy, version: "1"}
host: legacy.example.com
basePath: /api
schemes: [http]
consumes: [application/x-www-form-urlencoded]
produces: [application/json]
securityDefinitions:
  Basic: {type: basic}
  QueryKey: {type: apiKey, in: query, name: api_key}
  Weird: {type: apiKey, in: header, name: "not valid token"}
security:
  - Basic: []
paths:
  /login:
    post:
      operationId: login
      consumes: [multipart/form-data]
      parameters:
        - {name: user, in: formData, required: true, type: string}
        - {name: pass, in: formData, required: true, type: string, format: password}
      responses: {"200": {description: ok}}
  /public:
    get:
      operationId: public
      security: []
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "legacy.yaml", "")
	if ir.API.BaseURL != "http://legacy.example.com/api" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if len(ir.Auth) != 2 {
		t.Errorf("auth = %+v (Weird debe descartarse)", ir.Auth)
	}
	var queryKey string
	for _, a := range ir.Auth {
		if a.Type == shared.AuthAPIKey {
			queryKey = a.ID
			if a.In != shared.AuthInQuery || a.ParamName != "api_key" {
				t.Errorf("apiKey = %+v", a)
			}
		}
	}
	if queryKey == "" {
		t.Errorf("falta el apiKey de query")
	}

	login := findToolMust(t, ir, "login")
	if len(login.AuthIDs) != 1 {
		t.Errorf("authIds = %v", login.AuthIDs)
	}
	body, ok := login.BodyBinding()
	if !ok {
		t.Fatalf("login sin body")
	}
	if login.HTTP.ContentType != shared.ContentTypeMultipart {
		t.Errorf("contentType = %q", login.HTTP.ContentType)
	}
	node := login.InputSchema.Properties[body.ArgName]
	if node == nil || !node.IsRequired("user") || !node.IsRequired("pass") {
		t.Errorf("body formData = %+v", node)
	}
	if login.HTTP.Accept != shared.ContentTypeJSON {
		t.Errorf("accept = %q", login.HTTP.Accept)
	}

	public := findToolMust(t, ir, "public")
	if len(public.AuthIDs) != 0 {
		t.Errorf("security: [] debe anular la seguridad global, obtenido %v", public.AuthIDs)
	}
}

func TestParse_Oas3BasicAuthAndNoAuthTools(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: AuthN, version: "1"}
servers: [{url: "https://auth.example.com"}]
components:
  securitySchemes:
    basic: {type: http, scheme: basic}
    digest: {type: http, scheme: digest}
    oidc: {type: openIdConnect, openIdConnectUrl: "https://id.example/.well-known/openid-configuration"}
paths:
  /a:
    get:
      operationId: a
      security: [{basic: []}, {oidc: []}]
      responses: {"200": {description: ok}}
  /b:
    get:
      operationId: b
      security: [{digest: []}, {unknown: []}]
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "authn.yaml", "")
	ids := map[string]shared.AuthType{}
	for _, a := range ir.Auth {
		ids[a.ID] = a.Type
	}
	if ids["basic"] != shared.AuthBasic || ids["oidc"] != shared.AuthBearer {
		t.Errorf("auth = %+v", ir.Auth)
	}
	if _, bad := ids["digest"]; bad {
		t.Errorf("http digest no debe registrarse: %+v", ir.Auth)
	}
	a := findToolMust(t, ir, "a")
	if len(a.AuthIDs) != 2 {
		t.Errorf("authIds = %v", a.AuthIDs)
	}
	b := findToolMust(t, ir, "b")
	if len(b.AuthIDs) != 0 {
		t.Errorf("digest y unknown descartados => authIds vacío, obtenido %v", b.AuthIDs)
	}
	if warningCount(ir, shared.CodeUnknownReference) != 2 {
		t.Errorf("se esperaba 1 warning de referencia de seguridad desconocida: %+v", ir.Warnings)
	}
}

func TestParse_YAMLEquivalenceWithJSON(t *testing.T) {
	t.Parallel()

	asJSON := `{"openapi":"3.0.0","info":{"title":"Dual","version":"1"},"servers":[{"url":"https://d.example.com"}],"paths":{"/x":{"get":{"operationId":"getX","responses":{"200":{"description":"ok"}}}}}}`
	asYAML := `openapi: 3.0.0
info:
  title: Dual
  version: "1"
servers:
  - url: https://d.example.com
paths:
  /x:
    get:
      operationId: getX
      responses:
        "200":
          description: ok
`
	a := parseInline(t, asJSON, shared.SourceFileOpenAPI, "dual.spec", "")
	b := parseInline(t, asYAML, shared.SourceFileOpenAPI, "dual.spec", "")

	rawA, _, err := shared.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	rawB, _, err := shared.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawA) != string(rawB) {
		t.Errorf("JSON y YAML debieron producir el mismo IR:\n%s\n---\n%s", rawA, rawB)
	}
	if tool := findToolMust(t, a, "get_x"); tool.Name != "get_x" {
		t.Errorf("operationId getX => get_x, obtenido %q", tool.Name)
	}
}

func TestParse_ToolNameCollisionsAndFallbacks(t *testing.T) {
	t.Parallel()
	spec := `openapi: 3.0.0
info: {title: Names, version: "1"}
servers: [{url: "https://n.example.com"}]
paths:
  /a:
    get:
      operationId: same
      responses: {"200": {description: ok}}
    post:
      operationId: same
      responses: {"200": {description: ok}}
  /b:
    get:
      operationId: "123 numeric"
      responses: {"200": {description: ok}}
  /c:
    get:
      responses: {"200": {description: ok}}
  /{dynamic}:
    delete:
      responses: {"200": {description: ok}}
`
	ir := parseInline(t, spec, shared.SourceFileOpenAPI, "names.yaml", "")
	seen := map[string]bool{}
	for _, name := range toolNames(ir) {
		if seen[name] {
			t.Errorf("nombre duplicado %q", name)
		}
		seen[name] = true
		if !shared.ToolNamePattern.MatchString(name) {
			t.Errorf("nombre inválido %q", name)
		}
	}
	if len(seen) != 5 {
		t.Errorf("tools = %v", toolNames(ir))
	}
	if !seen["same"] || !seen["same_2"] {
		t.Errorf("operación duplicada no desambiguada: %v", toolNames(ir))
	}
	if _, ok := findTool(ir, "get_c"); !ok {
		t.Errorf("operación sin operationId debe derivarse del path: %v", toolNames(ir))
	}
	dyn := findToolMust(t, ir, "delete_dynamic")
	if len(dyn.ParamBindings) != 1 || dyn.ParamBindings[0].WireName != "dynamic" {
		t.Errorf("bindings = %+v", dyn.ParamBindings)
	}
}

func TestParse_EmptySpecStillValidIR(t *testing.T) {
	t.Parallel()
	ir := parseInline(t, tinyBase, shared.SourceFileOpenAPI, "https://x/openapi.json", "")
	diags, err := ir.Validate()
	if err != nil {
		t.Fatalf("validate: %v", diags)
	}
	if !diags.HasErrors() && len(diags) == 0 {
		t.Logf("sin diagnósticos")
	}
	for _, d := range diags {
		if d.Severity == shared.SeverityError {
			t.Errorf("error inesperado: %s", d)
		}
	}
	if ir.Source.Location != "https://x/openapi.json" {
		t.Errorf("location = %q", ir.Source.Location)
	}
}
