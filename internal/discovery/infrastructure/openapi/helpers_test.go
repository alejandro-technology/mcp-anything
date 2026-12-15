package openapi

import (
	"strings"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDecode(t *testing.T) {
	t.Parallel()

	t.Run("json y yaml al mismo mapa", func(t *testing.T) {
		t.Parallel()
		fromJSON, err := Decode([]byte(`{"openapi":"3.0.0","nested":{"a":[1,2]}}`))
		if err != nil {
			t.Fatal(err)
		}
		fromYAML, err := Decode([]byte("openapi: 3.0.0\nnested:\n  a:\n    - 1\n    - 2\n"))
		if err != nil {
			t.Fatal(err)
		}
		if stringAt(fromJSON, "openapi") != "3.0.0" || stringAt(fromYAML, "openapi") != "3.0.0" {
			t.Errorf("openapi = %q / %q", stringAt(fromJSON, "openapi"), stringAt(fromYAML, "openapi"))
		}
		if len(sliceAt(mapAt(fromYAML, "nested"), "a")) != 2 {
			t.Errorf("yaml anidado = %+v", fromYAML["nested"])
		}
	})

	t.Run("errores", func(t *testing.T) {
		t.Parallel()
		cases := map[string]string{
			"vacío":           "   ",
			"binario":         "\x00\x01binario",
			"arreglo":         `[1,2,3]`,
			"escalar":         `hola`,
			"mal formado":     `{"a": [1, `,
			"yaml sin cerrar": "openapi: [3.0.0",
			"yaml inválido":   "a: b\n c: d\n",
		}
		for name, data := range cases {
			if _, err := Decode([]byte(data)); shared.KindOf(err) != shared.KindSpecInvalid {
				t.Errorf("%s: kind = %q (err = %v)", name, shared.KindOf(err), err)
			}
		}
	})

	t.Run("BOM tolerado", func(t *testing.T) {
		t.Parallel()
		if _, err := Decode([]byte("\ufeff{\"openapi\":\"3.0.0\"}")); err != nil {
			t.Errorf("BOM: %v", err)
		}
	})
}

func TestResolvePointer(t *testing.T) {
	t.Parallel()
	doc, err := Decode([]byte(`{
		"components": {"schemas": {"Pet": {"type": "object"}}},
		"paths": {"/pets": {"get": {"responses": {"200": {"description": "ok"}}}}},
		"list": [{"name": "first"}, {"name": "second"}],
		"weird~name": {"a/b": 1}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRefResolver(doc)

	if v, ok := r.lookup("#/components/schemas/Pet"); !ok || v == nil {
		t.Errorf("schema no encontrado")
	}
	if v, ok := r.lookup("#/paths/~1pets/get/responses/200"); !ok {
		t.Errorf("path escapado no encontrado: %v", v)
	}
	if v, ok := r.lookup("#/list/1/name"); !ok || scalarString(v) != "second" {
		t.Errorf("índice de arreglo: %v %v", v, ok)
	}
	if v, ok := r.lookup("#/weird~0name/a~1b"); !ok || scalarString(v) != "1" {
		t.Errorf("escape RFC6901 (~0/~1): %v %v", v, ok)
	}
	if _, ok := r.lookup("#/components/schemas/Absent"); ok {
		t.Errorf("se esperaba fallo en puntero inexistente")
	}
	if _, ok := r.lookup("#/list/9"); ok {
		t.Errorf("se esperaba fallo en índice fuera de rango")
	}
	if _, ok := r.lookup("#/components/schemas/Pet/type/nope"); ok {
		t.Errorf("travesar un escalar debe fallar")
	}
	if v, ok := r.lookup("#"); !ok {
		t.Errorf("puntero raíz")
	} else if _, isMap := asMap(v); !isMap {
		t.Errorf("puntero raíz no es el documento")
	}
}

func TestRefResolverCycleStack(t *testing.T) {
	t.Parallel()
	r := newRefResolver(map[string]any{})

	if !r.push("#/a") {
		t.Fatal("primer push debe tener éxito")
	}
	if r.push("#/a") {
		t.Error("push repetido debe detectar ciclo")
	}
	if got := r.path(); got != "#/a" {
		t.Errorf("path = %q", got)
	}
	r.pop("#/a")
	if !r.push("#/a") {
		t.Error("tras pop debe poder volverse a entrar")
	}
	r.pop("#/b") // pop sin push no debe romper la pila
	if got := r.path(); got != "#/a" {
		t.Errorf("path tras pop ajeno = %q", got)
	}
}

func TestIsLocalRef(t *testing.T) {
	t.Parallel()
	for _, local := range []string{"#", "#/a/b", " #/a ", "#%2Fcomponents"} {
		if !isLocalRef(local) {
			t.Errorf("%q debería ser local", local)
		}
	}
	for _, external := range []string{"other.yaml#/a", "https://x/y#/a", "./common.json", ""} {
		if isLocalRef(external) {
			t.Errorf("%q debería ser externo", external)
		}
	}
}

func TestNamingHelpers(t *testing.T) {
	t.Parallel()

	cases := []struct{ in, snake, kebab string }{
		{"findPetsByStatus", "find_pets_by_status", "find-pets-by-status"},
		{"PetId", "pet_id", "pet-id"},
		{"$filter", "filter", "filter"},
		{"/user/{username}", "user_username", "user-username"},
		{"APIKey", "api_key", "api-key"},
		{"already_snake", "already_snake", "already-snake"},
		{"  ", "", ""},
		{"HTTPServer", "http_server", "http-server"},
		{"v3/api-docs", "v3_api_docs", "v3-api-docs"},
	}
	for _, tc := range cases {
		if got := snakeCase(tc.in); got != tc.snake {
			t.Errorf("snakeCase(%q) = %q, esperado %q", tc.in, got, tc.snake)
		}
		if got := kebabCase(tc.in); got != tc.kebab {
			t.Errorf("kebabCase(%q) = %q, esperado %q", tc.in, got, tc.kebab)
		}
	}

	if got := screamingSnake("get user by name"); got != "GET_USER_BY_NAME" {
		t.Errorf("screamingSnake = %q", got)
	}
	if got := ensureLeadingLetter("2fa", "api"); got != "api_2fa" {
		t.Errorf("ensureLeadingLetter = %q", got)
	}
	if got := truncate("pet_store_endpoint_name", 12); got != "pet_store" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncateRunes("áéicon", 3); got != "áé…" && got != "áe\u0301…" {
		t.Logf("truncateRunes = %q", got)
	}
}

func TestFirstSentence(t *testing.T) {
	t.Parallel()

	if got := firstSentence("Find pet by ID", 120); got != "Find pet by ID." {
		t.Errorf("= %q", got)
	}
	if got := firstSentence("First one. Second one.", 120); got != "First one." {
		t.Errorf("= %q", got)
	}
	if got := firstSentence("Line one\nLine two", 120); got != "Line one." {
		t.Errorf("= %q", got)
	}
	long := strings.Repeat("word ", 60)
	if got := firstSentence(long, 40); len(got) > 42 {
		t.Errorf("no recorta a max: len=%d q=%q", len(got), got)
	}
	if got := firstSentence("   ", 40); got != "" {
		t.Errorf("= %q", got)
	}
}

func TestNormalizeVersionAndDetect(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ in, want string }{
		{"3.0.3", "3.0.3"}, {"3.1", "3.1"}, {"2.0", "2.0"}, {"2", "2.0"}, {"", ""},
	} {
		if got := normalizeVersion(tc.in); got != tc.want {
			t.Errorf("normalizeVersion(%q) = %q, esperado %q", tc.in, got, tc.want)
		}
	}

	doc, err := Decode([]byte(`{"swagger": 2.0, "paths": {}}`))
	if err != nil {
		t.Fatal(err)
	}
	if format, err := detectFormat(doc); err != nil || format != shared.SpecSwagger20 {
		t.Errorf("swagger numérico: %q %v", format, err)
	}
}

func TestAPINameAndGroup(t *testing.T) {
	t.Parallel()

	if got := apiName("Swagger Petstore", "x.io"); got != "swagger-petstore" {
		t.Errorf("apiName = %q", got)
	}
	if got := apiName("!!!", "api.example.com"); !shared.APINamePattern.MatchString(got) {
		t.Errorf("apiName con título basura = %q", got)
	}
	if got := apiName("", ""); got != "generated-api" {
		t.Errorf("apiName vacío = %q", got)
	}

	op := map[string]any{"tags": []any{"Pets"}}
	if got := groupName(op, "/pets/{id}"); got != "pets" {
		t.Errorf("groupName tag = %q", got)
	}
	if got := groupName(map[string]any{}, "/2fa/tokens"); got != "g-2fa" {
		t.Errorf("groupName path digit = %q", got)
	}
	if got := groupName(map[string]any{}, "/"); got != "default" {
		t.Errorf("groupName raíz = %q", got)
	}
	if got := groupName(map[string]any{"tags": []any{"User Management"}}, "/x"); got != "user-management" {
		t.Errorf("groupName multi-tag = %q", got)
	}
}

func TestContentTypeSelection(t *testing.T) {
	t.Parallel()

	content := map[string]any{
		"application/xml":                   map[string]any{"schema": map[string]any{"type": "string"}},
		"application/problem+json":          map[string]any{"schema": map[string]any{"type": "object"}},
		"application/x-www-form-urlencoded": map[string]any{},
	}
	c := &specCtx{format: shared.SpecOpenAPI30, resolver: newRefResolver(nil)}
	mt, media := pickBodyMediaType(content, "/x", c)
	if mt != "application/problem+json" {
		t.Errorf("media type = %q (una variante +json debe ganar a urlencoded)", mt)
	}
	if got := contentTypeFor(&bodyInfo{contentType: mt}); got != shared.ContentTypeJSON {
		t.Errorf("contentTypeFor(%q) = %q", mt, got)
	}
	if len(media) == 0 {
		t.Errorf("media vacía")
	}

	// Solo XML: no hay forma de representarlo en el IR => body ignorado con warning.
	c2 := &specCtx{format: shared.SpecOpenAPI30, resolver: newRefResolver(nil)}
	if mt, _ := pickBodyMediaType(map[string]any{"application/xml": map[string]any{}}, "/y", c2); mt != "" {
		t.Errorf("xml no debe elegirse, obtenido %q", mt)
	}
	if len(c2.warnings) != 1 || c2.warnings[0].Code != shared.CodeUnsupportedType {
		t.Errorf("warnings = %+v", c2.warnings)
	}

	if got := contentTypeFor(&bodyInfo{contentType: "application/merge-patch+json"}); got != shared.ContentTypeJSON {
		t.Errorf("contentTypeFor(+json) = %q", got)
	}
	if got := contentTypeFor(nil); got != shared.ContentTypeNone {
		t.Errorf("contentTypeFor(nil) = %q", got)
	}
}

func TestUniqueArgAndToolName(t *testing.T) {
	t.Parallel()

	used := map[string]bool{}
	if got := uniqueArg("body", used, "query"); got != "body" {
		t.Errorf("= %q", got)
	}
	if got := uniqueArg("body", used, "query"); got != "body_2" {
		t.Errorf("colisión = %q", got)
	}
	if got := uniqueArg("", used, "path"); got == "" {
		t.Errorf("nombre vacío no permitido")
	}

	names := map[string]bool{}
	op := map[string]any{"operationId": "getPet"}
	if got := toolName(op, shared.MethodGet, "/pet/{petId}", names); got != "get_pet" {
		t.Errorf("toolName = %q", got)
	}
	if got := toolName(op, shared.MethodGet, "/pet/{petId}", names); got != "get_pet_2" {
		t.Errorf("toolName duplicado = %q", got)
	}
	long := map[string]any{"operationId": strings.Repeat("a", 200)}
	if got := toolName(long, shared.MethodPost, "/x", names); len(got) > 64 || !shared.ToolNamePattern.MatchString(got) {
		t.Errorf("toolName largo = %q", got)
	}
	num := map[string]any{"operationId": "123abc"}
	if got := toolName(num, shared.MethodGet, "/y", names); !shared.ToolNamePattern.MatchString(got) {
		t.Errorf("toolName numérico = %q", got)
	}
}

func TestSchemaValidityInvariants(t *testing.T) {
	t.Parallel()

	c := &specCtx{format: shared.SpecOpenAPI30, resolver: newRefResolver(nil)}

	// minLength sobre integer debe desaparecer (Validate lo rechazaría).
	node := c.schema(map[string]any{"type": "integer", "minLength": 3, "maxLength": 1, "enum": []any{1, 2}}, 1, "/x")
	if node.MinLength != nil || node.MaxLength != nil {
		t.Errorf("restricciones de string sobre integer: %+v", node)
	}
	if len(node.Enum) != 2 {
		t.Errorf("enum integer = %v", node.Enum)
	}

	// minimum > maximum se resuelve, no se propaga.
	bad := c.schema(map[string]any{"type": "number", "minimum": 10, "maximum": 5}, 1, "/y")
	if bad.Minimum == nil || bad.Maximum != nil {
		t.Errorf("rango invertido = %+v", bad)
	}

	// array sin items => items any.
	noItems := c.schema(map[string]any{"type": "array"}, 1, "/z")
	if noItems.Items == nil || noItems.Items.Type != shared.TypeAny {
		t.Errorf("array sin items = %+v", noItems)
	}

	// objeto con required inexistente: se filtra.
	weird := c.schema(map[string]any{
		"type":       "object",
		"properties": map[string]any{"a": map[string]any{"type": "string"}},
		"required":   []any{"a", "ghost", "a"},
	}, 1, "/w")
	if len(weird.Required) != 1 || weird.Required[0] != "a" {
		t.Errorf("required = %v", weird.Required)
	}

	// enum heterogéneo sobre string: se conservan solo los strings.
	mixed := c.schema(map[string]any{"type": "string", "enum": []any{"a", 1, nil, "b"}}, 1, "/e")
	if len(mixed.Enum) != 2 {
		t.Errorf("enum mixto = %v", mixed.Enum)
	}
}
