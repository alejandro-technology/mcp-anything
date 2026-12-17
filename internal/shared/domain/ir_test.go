package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// --- helpers -----------------------------------------------------------------

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("leyendo fixture %s: %v", name, err)
	}
	return data
}

// canonical decodifica JSON genérico para comparar documentos semánticamente.
func canonical(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("JSON inválido: %v\n%s", err, data)
	}
	return v
}

// validIR construye un IR mínimo pero completo que supera la validación sin warnings.
func validIR() *IR {
	ir := New(
		SourceInfo{Type: SourceFileOpenAPI, Location: "./openapi.yaml", SpecFormat: SpecOpenAPI31},
		APIInfo{
			Name: "users-api-mcp", Title: "Users API MCP", Version: DefaultAPIVersion,
			BaseURL: "https://api.example.com/v1", Description: "Gestión de usuarios",
			Instructions: "Lista usuarios antes de modificar.", InstructionsSource: InstructionsSynthesized,
		},
		time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	)
	ir.Auth = []AuthScheme{
		{ID: "bearerAuth", Type: AuthBearer, In: AuthInHeader, ParamName: "Authorization", Scheme: "Bearer", EnvVar: "USERS_API_TOKEN"},
		{ID: "tenant", Type: AuthAPIKey, In: AuthInQuery, ParamName: "tenant_key", EnvVar: "USERS_TENANT_KEY"},
	}
	ir.Tools = []ToolSpec{
		{
			Name: "users_update", Group: "users", Summary: "Actualiza un usuario",
			Description: "PATCH /users/{id} — Actualiza un usuario", DescriptionSource: DescriptionSpec,
			HTTP: HTTPBinding{Method: MethodPatch, Path: "/users/{id}", ContentType: ContentTypeJSON, Accept: ContentTypeJSON},
			InputSchema: SchemaNode{
				Type: TypeObject,
				Properties: map[string]*SchemaNode{
					"user_id":   {Type: TypeString, Format: "uuid"},
					"page_size": {Type: TypeInteger, Minimum: Ptr(1.0), Maximum: Ptr(100.0)},
					"tenant_id": {Type: TypeString},
					"body": {
						Type: TypeObject,
						Properties: map[string]*SchemaNode{
							"id":    {Type: TypeString, Description: "mismo nombre que el path param: sin colisión"},
							"email": {Type: TypeString, Format: "email", MinLength: Ptr(3), MaxLength: Ptr(254)},
							"role":  {Type: TypeString, Enum: []any{"admin", "member"}, Default: "member"},
							"level": {Type: TypeInteger, Enum: []any{1, 2, 3}},
							"tags":  {Type: TypeArray, Items: &SchemaNode{Type: TypeString}},
							"meta":  {Type: TypeObject, AdditionalProperties: Ptr(true), Nullable: true},
							"extra": {Type: TypeAny},
						},
						Required: []string{"email"},
					},
				},
				Required: []string{"user_id", "body"},
			},
			ParamBindings: []ParamBinding{
				{ArgName: "user_id", In: ParamInPath, WireName: "id"},
				{ArgName: "page_size", In: ParamInQuery, WireName: "page_size"},
				{ArgName: "tenant_id", In: ParamInHeader, WireName: "X-Tenant-Id"},
				{ArgName: "body", In: ParamInBody},
			},
			AuthIDs:     []string{"bearerAuth", "tenant"},
			Annotations: ToolAnnotations{IdempotentHint: false, OpenWorldHint: true},
		},
		{
			Name: "users_list", Group: "users", Summary: "Lista usuarios",
			Description: "GET /users — Lista usuarios", DescriptionSource: DescriptionSynthesized,
			HTTP:        HTTPBinding{Method: MethodGet, Path: "/users", Accept: ContentTypeJSON},
			InputSchema: SchemaNode{Type: TypeObject},
			Annotations: ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: true},
		},
	}
	return ir
}

func hasDiag(ds Diagnostics, sev Severity, code, path string) bool {
	for _, d := range ds {
		if d.Severity == sev && d.Code == code && d.Path == path {
			return true
		}
	}
	return false
}

// --- fixtures & serialización -----------------------------------------------

func TestUnmarshal_Fixtures(t *testing.T) {
	for _, name := range []string{"doc-example.ir.json", "reference-petstore.ir.json"} {
		t.Run(name, func(t *testing.T) {
			ir, diags, err := Unmarshal(readFixture(t, name))
			if err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			if len(diags) != 0 {
				t.Fatalf("se esperaban 0 diagnósticos, hay %d: %v", len(diags), diags)
			}
			if ir.IRVersion != IRVersion || len(ir.Tools) == 0 {
				t.Fatalf("IR incompleto: %+v", ir)
			}
		})
	}
}

func TestUnmarshal_DocExampleFields(t *testing.T) {
	ir, _, err := Unmarshal(readFixture(t, "doc-example.ir.json"))
	if err != nil {
		t.Fatal(err)
	}
	if ir.Source.Type != SourceLocalNestJS || ir.Source.Framework != "nestjs" {
		t.Errorf("source inesperado: %+v", ir.Source)
	}
	if ir.API.InstructionsSource != InstructionsCurated || ir.API.WebsiteURL == "" {
		t.Errorf("api inesperada: %+v", ir.API)
	}
	tool := ir.Tools[0]
	if tool.Name != "tasks_create" || tool.HTTP.Method != MethodPost || tool.DescriptionSource != DescriptionJSDoc {
		t.Errorf("tool inesperada: %+v", tool)
	}
	body := tool.InputSchema.Properties["body"]
	if body == nil || *body.Properties["title"].MinLength != 3 || !body.IsRequired("title") || body.IsRequired("done") {
		t.Errorf("schema del body inesperado: %+v", body)
	}
	if b, ok := tool.BodyBinding(); !ok || b.ArgName != "body" {
		t.Errorf("BodyBinding = %+v, %v", b, ok)
	}
	if a, ok := ir.FindAuth("bearerAuth"); !ok || a.EnvVar != "TASKS_API_TOKEN" {
		t.Errorf("FindAuth = %+v, %v", a, ok)
	}
}

func TestRoundTrip_PreservesDocument(t *testing.T) {
	for _, name := range []string{"doc-example.ir.json", "reference-petstore.ir.json"} {
		t.Run(name, func(t *testing.T) {
			in := readFixture(t, name)
			ir, _, err := Unmarshal(in)
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := Marshal(ir)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(canonical(t, in), canonical(t, out)) {
				t.Fatalf("el round-trip altera el documento:\n--- in\n%s\n--- out\n%s", in, out)
			}
			// Determinismo: re-serializar produce exactamente los mismos bytes.
			ir2, _, err := Unmarshal(out)
			if err != nil {
				t.Fatal(err)
			}
			out2, _, err := Marshal(ir2)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, out2) {
				t.Fatalf("Marshal no es determinista")
			}
		})
	}
}

func TestMarshal_GoBuiltIR(t *testing.T) {
	ir := validIR()
	out, diags, err := Marshal(ir)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if len(diags) != 0 {
		t.Fatalf("diagnósticos inesperados: %v", diags)
	}
	s := string(out)
	for _, want := range []string{
		`"irVersion": "1.0"`,
		`"generatedAt": "2026-12-15T12:00:00Z"`,
		`"warnings": []`,
		`"paramBindings": []`, // users_list sin bindings → [] y no null
		`"authIds": []`,
		`"contentType": ""`, // vacío significativo, no se omite
		`"wireName": ""`,
		"— Actualiza", // sin escape HTML/unicode innecesario
	} {
		if !strings.Contains(s, want) {
			t.Errorf("salida sin %q", want)
		}
	}
	if strings.Contains(s, ": null") {
		t.Errorf("la salida no debería contener null:\n%s", s)
	}
	if !strings.HasSuffix(s, "}\n") {
		t.Errorf("la salida debe terminar en salto de línea")
	}
	// Y se puede volver a leer.
	if _, _, err := Unmarshal(out); err != nil {
		t.Fatalf("Unmarshal de la salida: %v", err)
	}
}

func TestMarshal_NilSlicesViaEncodingJSON(t *testing.T) {
	ir := &IR{IRVersion: IRVersion}
	data, err := json.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"tools":[]`) || !strings.Contains(string(data), `"warnings":[]`) {
		t.Fatalf("tools/warnings deben ser []: %s", data)
	}
	if strings.Contains(string(data), `"auth"`) {
		t.Fatalf("auth vacío debe omitirse: %s", data)
	}
}

func TestMarshal_RejectsInvalidIR(t *testing.T) {
	ir := validIR()
	ir.Tools[0].Name = "Bad-Name"
	out, diags, err := Marshal(ir)
	if out != nil || !errors.Is(err, ErrInvalidIR) || !diags.HasErrors() {
		t.Fatalf("Marshal debe rechazar IR inválido: out=%v err=%v diags=%v", out, err, diags)
	}
}

func TestNew(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	ir := New(SourceInfo{}, APIInfo{}, time.Date(2026, 12, 15, 13, 0, 0, 0, loc))
	if ir.IRVersion != "1.0" || ir.GeneratedAt != "2026-12-15T12:00:00Z" {
		t.Fatalf("New = %+v", ir)
	}
	if ir.Tools == nil || ir.Warnings == nil {
		t.Fatalf("New debe inicializar slices")
	}
	ir.AddWarning(NewWarning(CodeRefCycle, "/tools/0", "ciclo"))
	if len(ir.Warnings) != 1 {
		t.Fatalf("AddWarning no añadió")
	}
}

func TestGroups(t *testing.T) {
	ir, _, err := Unmarshal(readFixture(t, "reference-petstore.ir.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := ir.Groups(); !reflect.DeepEqual(got, []string{"pet", "store"}) {
		t.Fatalf("Groups = %v", got)
	}
	if got := len(ir.ToolsByGroup("pet")); got != 4 {
		t.Fatalf("ToolsByGroup(pet) = %d", got)
	}
}

// --- decodificación estricta ------------------------------------------------

func TestUnmarshal_Errors(t *testing.T) {
	valid := string(readFixture(t, "doc-example.ir.json"))
	cases := []struct {
		name     string
		input    string
		sentinel error
		code     string
	}{
		{"json mal formado", `{"irVersion": `, ErrInvalidIR, ""},
		{"sin irVersion", `{"api": {}}`, ErrInvalidIR, CodeRequired},
		{"versión futura", `{"irVersion": "2.0"}`, ErrUnsupportedIRVersion, CodeUnsupportedIR},
		{"versión menor desconocida", `{"irVersion": "1.1"}`, ErrUnsupportedIRVersion, CodeUnsupportedIR},
		{"campo desconocido (typo)", strings.Replace(valid, `"summary"`, `"sumary"`, 1), ErrInvalidIR, ""},
		{"tipo incorrecto", strings.Replace(valid, `"deprecated": false`, `"deprecated": "no"`, 1), ErrInvalidIR, ""},
		{"contenido extra", valid + `{}`, ErrInvalidIR, ""},
		{"falla validación", strings.Replace(valid, `"tasks_create"`, `"TasksCreate"`, 1), ErrInvalidIR, CodeInvalidFormat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir, diags, err := Unmarshal([]byte(tc.input))
			if ir != nil {
				t.Fatalf("no debería devolver IR")
			}
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("err = %v; se esperaba categoría %v", err, KindOf(tc.sentinel))
			}
			if tc.code != "" {
				found := false
				for _, d := range diags {
					found = found || d.Code == tc.code
				}
				if !found {
					t.Fatalf("diagnósticos %v sin código %s", diags, tc.code)
				}
				if !reflect.DeepEqual(DiagnosticsOf(err), diags) {
					t.Fatalf("el error debe transportar los diagnósticos")
				}
			}
		})
	}
}

func TestUnmarshal_PreservesNumbers(t *testing.T) {
	in := string(readFixture(t, "reference-petstore.ir.json"))
	in = strings.Replace(in, `"minimum": 1`, `"minimum": 1, "enum": [9007199254740993]`, 1)
	ir, _, err := Unmarshal([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "9007199254740993") {
		t.Fatalf("el enum entero grande perdió precisión:\n%s", out)
	}
}

// --- reglas de validación -----------------------------------------------------

func TestValidate_ValidIR(t *testing.T) {
	diags, err := validIR().Validate()
	if err != nil || len(diags) != 0 {
		t.Fatalf("Validate() = %v, %v", diags, err)
	}
}

func TestValidate_Rules(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(ir *IR)
		sev    Severity
		code   string
		path   string
	}{
		// cabecera
		{"generatedAt vacío", func(ir *IR) { ir.GeneratedAt = "" }, SeverityError, CodeRequired, "/generatedAt"},
		{"generatedAt no ISO", func(ir *IR) { ir.GeneratedAt = "15/12/2026" }, SeverityError, CodeInvalidFormat, "/generatedAt"},
		// source
		{"source.type desconocido", func(ir *IR) { ir.Source.Type = "ftp" }, SeverityError, CodeInvalidValue, "/source/type"},
		{"source.location vacío", func(ir *IR) { ir.Source.Location = " " }, SeverityError, CodeRequired, "/source/location"},
		{"specFormat desconocido", func(ir *IR) { ir.Source.SpecFormat = "raml" }, SeverityError, CodeInvalidValue, "/source/specFormat"},
		{"framework no slug", func(ir *IR) { ir.Source.Framework = "Nest JS" }, SeverityError, CodeInvalidFormat, "/source/framework"},
		{"openapi con nestjs-ast", func(ir *IR) { ir.Source.SpecFormat = SpecNestJSAST }, SeverityError, CodeInvalidValue, "/source/specFormat"},
		{"openapi con ts-ast", func(ir *IR) { ir.Source.SpecFormat = SpecTSAST }, SeverityError, CodeInvalidValue, "/source/specFormat"},
		{"openapi con go-ast", func(ir *IR) { ir.Source.SpecFormat = SpecGoAST }, SeverityError, CodeInvalidValue, "/source/specFormat"},
		{"local-nestjs sin framework", func(ir *IR) {
			ir.Source = SourceInfo{Type: SourceLocalNestJS, Location: ".", SpecFormat: SpecNestJSAST}
		}, SeverityError, CodeInvalidValue, "/source/framework"},
		{"local-nestjs con openapi", func(ir *IR) {
			ir.Source = SourceInfo{Type: SourceLocalNestJS, Location: ".", SpecFormat: SpecOpenAPI30, Framework: "nestjs"}
		}, SeverityError, CodeInvalidValue, "/source/specFormat"},
		{"local sin framework", func(ir *IR) {
			ir.Source = SourceInfo{Type: SourceLocal, Location: ".", SpecFormat: SpecTSAST}
		}, SeverityError, CodeRequired, "/source/framework"},
		{"local con openapi", func(ir *IR) {
			ir.Source = SourceInfo{Type: SourceLocal, Location: ".", SpecFormat: SpecOpenAPI31, Framework: "express"}
		}, SeverityError, CodeInvalidValue, "/source/specFormat"},
		// api
		{"api.name no kebab", func(ir *IR) { ir.API.Name = "Users_API" }, SeverityError, CodeInvalidFormat, "/api/name"},
		{"api.title vacío", func(ir *IR) { ir.API.Title = "" }, SeverityError, CodeRequired, "/api/title"},
		{"api.version vacío", func(ir *IR) { ir.API.Version = "" }, SeverityError, CodeRequired, "/api/version"},
		{"baseUrl relativa", func(ir *IR) { ir.API.BaseURL = "/api" }, SeverityError, CodeInvalidFormat, "/api/baseUrl"},
		{"baseUrl ftp", func(ir *IR) { ir.API.BaseURL = "ftp://x.org" }, SeverityError, CodeInvalidFormat, "/api/baseUrl"},
		{"websiteUrl inválida", func(ir *IR) { ir.API.WebsiteURL = "docs" }, SeverityError, CodeInvalidFormat, "/api/websiteUrl"},
		{"description vacía (warning)", func(ir *IR) { ir.API.Description = "" }, SeverityWarning, CodeRequired, "/api/description"},
		{"instructions vacías (warning)", func(ir *IR) { ir.API.Instructions = "" }, SeverityWarning, CodeRequired, "/api/instructions"},
		{"instructionsSource inválido", func(ir *IR) { ir.API.InstructionsSource = "llm" }, SeverityError, CodeInvalidValue, "/api/instructionsSource"},
		// auth
		{"auth id vacío", func(ir *IR) { ir.Auth[0].ID = "" }, SeverityError, CodeRequired, "/auth/0/id"},
		{"auth id duplicado", func(ir *IR) { ir.Auth[1].ID = "bearerAuth" }, SeverityError, CodeDuplicate, "/auth/1/id"},
		{"auth tipo desconocido", func(ir *IR) { ir.Auth[0].Type = "oauth2" }, SeverityError, CodeInvalidValue, "/auth/0/type"},
		{"apiKey sin in", func(ir *IR) { ir.Auth[1].In = "" }, SeverityError, CodeInvalidValue, "/auth/1/in"},
		{"apiKey sin paramName", func(ir *IR) { ir.Auth[1].ParamName = "" }, SeverityError, CodeRequired, "/auth/1/paramName"},
		{"customHeader en query", func(ir *IR) { ir.Auth[1].Type = AuthCustomHeader }, SeverityError, CodeInvalidValue, "/auth/1/in"},
		{"header inválido", func(ir *IR) { ir.Auth[1].In = AuthInHeader; ir.Auth[1].ParamName = "X Key" }, SeverityError, CodeInvalidFormat, "/auth/1/paramName"},
		{"bearer en query", func(ir *IR) { ir.Auth[0].In = AuthInQuery }, SeverityError, CodeInvalidValue, "/auth/0/in"},
		{"envVar vacío", func(ir *IR) { ir.Auth[0].EnvVar = "" }, SeverityError, CodeRequired, "/auth/0/envVar"},
		{"envVar minúsculas", func(ir *IR) { ir.Auth[0].EnvVar = "token" }, SeverityError, CodeInvalidFormat, "/auth/0/envVar"},
		// tools: identidad
		{"sin tools (warning)", func(ir *IR) { ir.Tools = nil }, SeverityWarning, CodeNoTools, "/tools"},
		{"tool name vacío", func(ir *IR) { ir.Tools[0].Name = "" }, SeverityError, CodeRequired, "/tools/0/name"},
		{"tool name camelCase", func(ir *IR) { ir.Tools[0].Name = "usersUpdate" }, SeverityError, CodeInvalidFormat, "/tools/0/name"},
		{"tool name > 64", func(ir *IR) { ir.Tools[0].Name = "a" + strings.Repeat("b", 64) }, SeverityError, CodeInvalidFormat, "/tools/0/name"},
		{"tool name duplicado", func(ir *IR) { ir.Tools[1].Name = "users_update" }, SeverityError, CodeDuplicate, "/tools/1/name"},
		{"group inválido", func(ir *IR) { ir.Tools[0].Group = "Users API" }, SeverityError, CodeInvalidFormat, "/tools/0/group"},
		{"description vacía", func(ir *IR) { ir.Tools[0].Description = "" }, SeverityError, CodeRequired, "/tools/0/description"},
		{"descriptionSource inválido", func(ir *IR) { ir.Tools[0].DescriptionSource = "ai" }, SeverityError, CodeInvalidValue, "/tools/0/descriptionSource"},
		// tools: http
		{"método inválido", func(ir *IR) { ir.Tools[1].HTTP.Method = "get" }, SeverityError, CodeInvalidValue, "/tools/1/http/method"},
		{"path sin /", func(ir *IR) { ir.Tools[1].HTTP.Path = "users" }, SeverityError, CodeInvalidFormat, "/tools/1/http/path"},
		{"path llaves desbalanceadas", func(ir *IR) { ir.Tools[1].HTTP.Path = "/users/{id" }, SeverityError, CodeInvalidFormat, "/tools/1/http/path"},
		{"contentType no soportado", func(ir *IR) { ir.Tools[0].HTTP.ContentType = "text/xml" }, SeverityError, CodeInvalidValue, "/tools/0/http/contentType"},
		{"body sin contentType", func(ir *IR) { ir.Tools[0].HTTP.ContentType = "" }, SeverityError, CodeRequired, "/tools/0/http/contentType"},
		{"contentType sin body (warning)", func(ir *IR) { ir.Tools[1].HTTP.ContentType = ContentTypeJSON }, SeverityWarning, CodeInvalidValue, "/tools/1/http/contentType"},
		// tools: bindings
		{"placeholder sin binding", func(ir *IR) { ir.Tools[0].HTTP.Path = "/users/{id}/{sub}" }, SeverityError, CodePathParamMismatch, "/tools/0/http/path"},
		{"binding path sin placeholder", func(ir *IR) { ir.Tools[0].HTTP.Path = "/users" }, SeverityError, CodePathParamMismatch, "/tools/0/paramBindings"},
		{"path param opcional", func(ir *IR) { ir.Tools[0].InputSchema.Required = []string{"body"} }, SeverityError, CodePathParamMismatch, "/tools/0/paramBindings/0/argName"},
		{"argName inexistente", func(ir *IR) { ir.Tools[0].ParamBindings[1].ArgName = "nope" }, SeverityError, CodeUnknownReference, "/tools/0/paramBindings/1/argName"},
		{"argName repetido", func(ir *IR) { ir.Tools[0].ParamBindings[2].ArgName = "page_size" }, SeverityError, CodeDuplicate, "/tools/0/paramBindings/2/argName"},
		{"propiedad sin binding", func(ir *IR) { ir.Tools[0].ParamBindings[1].ArgName = "nope" }, SeverityError, CodeUnboundArgument, "/tools/0/inputSchema/properties/page_size"},
		{"in desconocido", func(ir *IR) { ir.Tools[0].ParamBindings[1].In = "cookie" }, SeverityError, CodeInvalidValue, "/tools/0/paramBindings/1/in"},
		{"wireName vacío en query", func(ir *IR) { ir.Tools[0].ParamBindings[1].WireName = "" }, SeverityError, CodeRequired, "/tools/0/paramBindings/1/wireName"},
		{"header wireName inválido", func(ir *IR) { ir.Tools[0].ParamBindings[2].WireName = "X Tenant" }, SeverityError, CodeInvalidFormat, "/tools/0/paramBindings/2/wireName"},
		{"dos bodies", func(ir *IR) { ir.Tools[0].ParamBindings[1] = ParamBinding{ArgName: "page_size", In: ParamInBody} }, SeverityError, CodeDuplicate, "/tools/0/paramBindings"},
		{"wire duplicado (header case-insensitive)", func(ir *IR) {
			ir.Tools[0].InputSchema.Properties["tenant2"] = &SchemaNode{Type: TypeString}
			ir.Tools[0].ParamBindings = append(ir.Tools[0].ParamBindings, ParamBinding{ArgName: "tenant2", In: ParamInHeader, WireName: "x-tenant-id"})
		}, SeverityError, CodeDuplicate, "/tools/0/paramBindings/4/wireName"},
		// tools: auth & annotations
		{"authId inexistente", func(ir *IR) { ir.Tools[0].AuthIDs = []string{"oauth"} }, SeverityError, CodeUnknownReference, "/tools/0/authIds/0"},
		{"readOnly + destructive (warning)", func(ir *IR) {
			ir.Tools[1].Annotations.DestructiveHint = true
		}, SeverityWarning, CodeInconsistentHints, "/tools/1/annotations"},
		// schema
		{"inputSchema no object", func(ir *IR) { ir.Tools[1].InputSchema.Type = TypeString }, SeverityError, CodeInvalidSchema, "/tools/1/inputSchema/type"},
		{"tipo de schema desconocido", func(ir *IR) { prop(ir, "user_id").Type = "date" }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/user_id/type"},
		{"array sin items", func(ir *IR) { bodyProp(ir, "tags").Items = nil }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/tags"},
		{"items en no-array", func(ir *IR) { prop(ir, "user_id").Items = &SchemaNode{Type: TypeString} }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/user_id/items"},
		{"minLength en integer", func(ir *IR) { prop(ir, "page_size").MinLength = Ptr(1) }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/page_size"},
		{"minLength negativo", func(ir *IR) { bodyProp(ir, "email").MinLength = Ptr(-1) }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/email/minLength"},
		{"minLength > maxLength", func(ir *IR) { bodyProp(ir, "email").MinLength = Ptr(300) }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/email"},
		{"minimum en string", func(ir *IR) { prop(ir, "user_id").Minimum = Ptr(0.0) }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/user_id"},
		{"minimum > maximum", func(ir *IR) { prop(ir, "page_size").Minimum = Ptr(500.0) }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/page_size"},
		{"enum string con número", func(ir *IR) { bodyProp(ir, "role").Enum = []any{"admin", 2} }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/role/enum/1"},
		{"enum integer con decimal", func(ir *IR) { bodyProp(ir, "level").Enum = []any{1, 2.5} }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/level/enum/1"},
		{"properties en string", func(ir *IR) {
			prop(ir, "user_id").Properties = map[string]*SchemaNode{"x": {Type: TypeString}}
		}, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/user_id"},
		{"required inexistente", func(ir *IR) {
			p := ir.Tools[0].InputSchema.Properties["body"]
			p.Required = append(p.Required, "ghost")
		}, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/required/1"},
		{"required duplicado", func(ir *IR) {
			p := ir.Tools[0].InputSchema.Properties["body"]
			p.Required = append(p.Required, "email")
		}, SeverityError, CodeDuplicate, "/tools/0/inputSchema/properties/body/required/1"},
		{"schema nulo", func(ir *IR) { ir.Tools[0].InputSchema.Properties["body"].Properties["meta"] = nil }, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/meta"},
		{"propiedad con / se escapa en el pointer", func(ir *IR) {
			b := ir.Tools[0].InputSchema.Properties["body"]
			b.Properties["a/b~c"] = &SchemaNode{Type: "bad"}
		}, SeverityError, CodeInvalidSchema, "/tools/0/inputSchema/properties/body/properties/a~1b~0c/type"},
		// warnings embebidos
		{"warning con severity inválida", func(ir *IR) {
			ir.Warnings = Diagnostics{{Severity: "fatal", Code: "X", Message: "m"}}
		}, SeverityError, CodeInvalidValue, "/warnings/0/severity"},
		{"warning sin code", func(ir *IR) {
			ir.Warnings = Diagnostics{{Severity: SeverityWarning, Message: "m"}}
		}, SeverityError, CodeRequired, "/warnings/0/code"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir := validIR()
			tc.mutate(ir)
			diags, err := ir.Validate()
			if !hasDiag(diags, tc.sev, tc.code, tc.path) {
				t.Fatalf("falta diagnóstico %s %s en %s; obtenidos:\n%s", tc.sev, tc.code, tc.path, dump(diags))
			}
			if tc.sev == SeverityError {
				if !errors.Is(err, ErrInvalidIR) {
					t.Fatalf("err = %v; se esperaba ErrInvalidIR", err)
				}
			} else if err != nil {
				t.Fatalf("un warning no debe invalidar el IR: %v", err)
			}
		})
	}
}

func prop(ir *IR, name string) *SchemaNode { return ir.Tools[0].InputSchema.Properties[name] }

func bodyProp(ir *IR, name string) *SchemaNode {
	return ir.Tools[0].InputSchema.Properties["body"].Properties[name]
}

func dump(ds Diagnostics) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "  %s\n", d)
	}
	return b.String()
}

func TestValidate_UnsupportedVersion(t *testing.T) {
	ir := validIR()
	ir.IRVersion = "0.9"
	diags, err := ir.Validate()
	if !errors.Is(err, ErrUnsupportedIRVersion) || errors.Is(err, ErrInvalidIR) {
		t.Fatalf("err = %v", err)
	}
	if !hasDiag(diags, SeverityError, CodeUnsupportedIR, "/irVersion") || diags[0].Hint == "" {
		t.Fatalf("diags = %v", diags)
	}
}

func TestValidate_Nil(t *testing.T) {
	var ir *IR
	if _, err := ir.Validate(); !errors.Is(err, ErrInvalidIR) {
		t.Fatalf("err = %v", err)
	}
}

func TestValidate_SchemaCycleIsBounded(t *testing.T) {
	ir := validIR()
	loop := &SchemaNode{Type: TypeObject}
	loop.Properties = map[string]*SchemaNode{"self": loop}
	ir.Tools[0].InputSchema.Properties["body"].Properties["loop"] = loop

	done := make(chan Diagnostics, 1)
	go func() { d, _ := ir.Validate(); done <- d }()
	select {
	case diags := <-done:
		found := false
		for _, d := range diags {
			found = found || (d.Code == CodeInvalidSchema && strings.Contains(d.Message, "profundidad"))
		}
		if !found {
			t.Fatalf("se esperaba diagnóstico de profundidad:\n%s", dump(diags))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Validate no termina ante un schema cíclico")
	}
}

func TestValidate_CollectsAllErrors(t *testing.T) {
	ir := validIR()
	ir.API.Name = "BAD NAME"
	ir.Tools[0].Name = "BAD"
	ir.Tools[1].HTTP.Method = "FETCH"
	diags, err := ir.Validate()
	if got := len(diags.Errors()); got < 3 {
		t.Fatalf("se esperaban ≥3 errores acumulados, hay %d:\n%s", got, dump(diags))
	}
	if !strings.Contains(err.Error(), "error(es)") {
		t.Fatalf("mensaje de error poco informativo: %v", err)
	}
}

func TestEnumValueMatches(t *testing.T) {
	cases := []struct {
		t    SchemaType
		v    any
		want bool
	}{
		{TypeString, "a", true}, {TypeString, 1, false},
		{TypeBoolean, true, true}, {TypeBoolean, "true", false},
		{TypeInteger, json.Number("3"), true}, {TypeInteger, json.Number("3.5"), false},
		{TypeInteger, json.Number("x"), false}, {TypeInteger, float64(2), true},
		{TypeInteger, int64(7), true}, {TypeInteger, int32(7), true}, {TypeInteger, float32(1.5), false},
		{TypeNumber, json.Number("3.5"), true}, {TypeNumber, "3.5", false},
		{TypeAny, nil, true}, {TypeObject, "x", false},
	}
	for _, c := range cases {
		if got := enumValueMatches(c.t, c.v); got != c.want {
			t.Errorf("enumValueMatches(%s, %#v) = %v; want %v", c.t, c.v, got, c.want)
		}
	}
}

func TestEnumsValid(t *testing.T) {
	if !MethodGet.IsSafe() || !MethodHead.IsSafe() || !MethodOptions.IsSafe() || MethodPost.IsSafe() || MethodDelete.IsSafe() {
		t.Error("IsSafe incorrecto")
	}
	if !SourceLocalNestJS.IsLocal() || !SourceLocal.IsLocal() || SourceHTTPOpenAPI.IsLocal() || SourceFileOpenAPI.IsLocal() {
		t.Error("IsLocal incorrecto")
	}
	if !SpecNestJSAST.IsAST() || !SpecTSAST.IsAST() || !SpecGoAST.IsAST() || SpecOpenAPI30.IsAST() {
		t.Error("IsAST incorrecto")
	}
	for _, ok := range []bool{
		SpecSwagger20.Valid(), SpecTSAST.Valid(), SpecGoAST.Valid(), SourceLocal.Valid(),
		AuthBasic.Valid(), AuthInHeader.Valid(), DescriptionCurated.Valid(),
		ParamInHeader.Valid(), TypeAny.Valid(), SeverityInfo.Valid(), InstructionsCurated.Valid(),
	} {
		if !ok {
			t.Error("valor de enum válido rechazado")
		}
	}
	for _, ok := range []bool{
		SpecFormat("x").Valid(), AuthType("x").Valid(), AuthLocation("cookie").Valid(),
		DescriptionSource("x").Valid(), ParamLocation("cookie").Valid(), SchemaType("x").Valid(),
		Severity("x").Valid(), InstructionsSource("x").Valid(), HTTPMethod("TRACE").Valid(), SourceType("x").Valid(),
	} {
		if ok {
			t.Error("valor de enum inválido aceptado")
		}
	}
}

func TestToolNamePattern_DocExamples(t *testing.T) {
	for _, n := range []string{"users_find_one", "get_pet_by_id", "get_users_by_id_orders", "a", "a" + strings.Repeat("_", 63)} {
		if !ToolNamePattern.MatchString(n) {
			t.Errorf("%q debería ser válido", n)
		}
	}
	for _, n := range []string{"", "1abc", "_x", "Get", "get-pet", "a" + strings.Repeat("b", 64)} {
		if ToolNamePattern.MatchString(n) {
			t.Errorf("%q debería ser inválido", n)
		}
	}
}

func TestValidate_MultiFrameworkLocalSources(t *testing.T) {
	cases := []struct {
		sourceType SourceType
		specFormat SpecFormat
		framework  string
	}{
		{SourceLocalNestJS, SpecNestJSAST, "nestjs"},
		{SourceLocal, SpecTSAST, "express"},
		{SourceLocal, SpecTSAST, "fastify"},
		{SourceLocal, SpecTSAST, "hono"},
		{SourceLocal, SpecGoAST, "go-stdlib"},
		{SourceLocal, SpecGoAST, "gin"},
		{SourceLocal, SpecGoAST, "echo"},
		{SourceLocal, SpecGoAST, "fiber"},
		{SourceLocal, SpecGoAST, "chi"},
		{SourceLocal, SpecCSharpAST, "aspnet"},
		{SourceLocal, SpecJavaAST, "spring"},
	}
	for _, tc := range cases {
		t.Run(tc.framework, func(t *testing.T) {
			ir := validIR()
			ir.Source = SourceInfo{
				Type:       tc.sourceType,
				Location:   "./examples/" + tc.framework,
				SpecFormat: tc.specFormat,
				Framework:  tc.framework,
			}
			diags, err := ir.Validate()
			if err != nil {
				t.Fatalf("expected valid IR for %+v, got err=%v diags=%v", tc, err, diags)
			}
			if len(diags) != 0 {
				t.Fatalf("expected 0 diagnostics for %s, got %v", tc.framework, diags)
			}
			raw, _, err := Marshal(ir)
			if err != nil {
				t.Fatalf("Marshal(%s): %v", tc.framework, err)
			}
			rt, _, err := Unmarshal(raw)
			if err != nil {
				t.Fatalf("Unmarshal(%s): %v", tc.framework, err)
			}
			if rt.Source != ir.Source {
				t.Fatalf("round-trip source mismatch: got %+v, want %+v", rt.Source, ir.Source)
			}
		})
	}
}

func TestValidateSchema_AnyOf(t *testing.T) {
	ir := validIR()
	bodyProps := ir.Tools[0].InputSchema.Properties["body"].Properties
	bodyProps["union_field"] = &SchemaNode{
		Type: TypeAny,
		AnyOf: []*SchemaNode{
			{Type: TypeNumber},
			{Type: TypeObject, Properties: map[string]*SchemaNode{"id": {Type: TypeNumber}}},
		},
	}
	if diags, err := ir.Validate(); err != nil || len(diags) != 0 {
		t.Fatalf("expected valid AnyOf on TypeAny, got err=%v diags=%v", err, diags)
	}

	bodyProps["bad_union"] = &SchemaNode{
		Type:  TypeString,
		AnyOf: []*SchemaNode{{Type: TypeString}},
	}
	if diags, err := ir.Validate(); err == nil || len(diags.Errors()) == 0 {
		t.Fatalf("expected validation error for AnyOf on non-any type, got err=%v diags=%v", err, diags)
	}
}
