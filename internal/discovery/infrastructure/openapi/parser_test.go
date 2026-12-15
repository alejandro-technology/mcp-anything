package openapi_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/openapi"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var fixedClock = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

func readSnapshot(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "testdata", "openapi", name))
	if err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return raw
}

// el adaptador debe satisfacer el puerto de dominio
var _ domain.SpecParser = openapi.NewParser()

func parseSnapshot(t *testing.T, name string) *shared.IR {
	t.Helper()
	p := openapi.NewParser(openapi.WithClock(fixedClock))
	ir, err := p.Parse(context.Background(), readSnapshot(t, name), "https://api.example.com/openapi.json",
		shared.SourceHTTPOpenAPI, "")
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	diags, err := ir.Validate()
	if err != nil {
		var detail []string
		for _, d := range diags.Errors() {
			detail = append(detail, d.String())
		}
		t.Fatalf("Validate(%s) falló:\n%s", name, strings.Join(detail, "\n"))
	}
	return ir
}

func findTool(ir *shared.IR, name string) (shared.ToolSpec, bool) {
	for _, t := range ir.Tools {
		if t.Name == name {
			return t, true
		}
	}
	return shared.ToolSpec{}, false
}

func TestParseSnapshot_AllFixturesAreValid(t *testing.T) {
	t.Parallel()

	fixtures := []struct {
		file   string
		format shared.SpecFormat
		tools  int
		groups []string
		auth   int
	}{
		{"petstore-v3.json", shared.SpecOpenAPI30, 19, []string{"pet", "store", "user"}, 2},
		{"petstore-v2.json", shared.SpecSwagger20, 18, []string{"pet", "store", "user"}, 2},
		{"fakerestapi-v1.json", shared.SpecOpenAPI30, 16, []string{"activities", "authors", "books", "users"}, 1},
		{"spaceflight-v4.yaml", shared.SpecOpenAPI30, 9, []string{"articles", "blogs", "reports"}, 2},
		{"jsonplaceholder.openapi.yaml", shared.SpecOpenAPI30, 5, []string{"posts", "comments", "users"}, 0},
	}

	for _, fx := range fixtures {
		fx := fx
		t.Run(fx.file, func(t *testing.T) {
			t.Parallel()
			ir := parseSnapshot(t, fx.file)

			if ir.Source.SpecFormat != fx.format {
				t.Errorf("specFormat = %q, esperado %q", ir.Source.SpecFormat, fx.format)
			}
			if ir.IRVersion != shared.IRVersion {
				t.Errorf("irVersion = %q", ir.IRVersion)
			}
			if len(ir.Tools) != fx.tools {
				t.Errorf("tools = %d, esperado %d (%s)", len(ir.Tools), fx.tools, toolNames(ir))
			}
			if got := ir.Groups(); !equalStrings(got, fx.groups) {
				t.Errorf("groups = %v, esperado %v", got, fx.groups)
			}
			if len(ir.Auth) != fx.auth {
				t.Errorf("auth = %d, esperado %d (%+v)", len(ir.Auth), fx.auth, ir.Auth)
			}
			if !shared.APINamePattern.MatchString(ir.API.Name) {
				t.Errorf("api.name = %q no es kebab-case", ir.API.Name)
			}
			for _, a := range ir.Auth {
				if !shared.EnvVarPattern.MatchString(a.EnvVar) {
					t.Errorf("auth %q envVar = %q", a.ID, a.EnvVar)
				}
				if a.Type == shared.AuthAPIKey && a.ParamName == "" {
					t.Errorf("auth %q sin paramName", a.ID)
				}
			}
			if ir.API.Instructions == "" || ir.API.InstructionsSource != shared.InstructionsSynthesized {
				t.Errorf("instructions no sintetizadas: %q/%q", ir.API.Instructions, ir.API.InstructionsSource)
			}
			assertToolsWellFormed(t, ir)
		})
	}
}

// assertToolsWellFormed revisa invariantes que Validate() no cubre pero que
// generation necesita (bindings coherentes, nombres estables, body único).
func assertToolsWellFormed(t *testing.T, ir *shared.IR) {
	t.Helper()
	seen := map[string]bool{}
	for i := range ir.Tools {
		tool := ir.Tools[i]
		if seen[tool.Name] {
			t.Errorf("tool %q duplicada", tool.Name)
		}
		seen[tool.Name] = true
		if !shared.ToolNamePattern.MatchString(tool.Name) {
			t.Errorf("tool[%d].name = %q inválida", i, tool.Name)
		}
		if !shared.GroupPattern.MatchString(tool.Group) {
			t.Errorf("tool[%d].group = %q inválida", i, tool.Group)
		}
		if tool.DescriptionSource != shared.DescriptionSpec && tool.DescriptionSource != shared.DescriptionSynthesized {
			t.Errorf("tool[%d].descriptionSource = %q", i, tool.DescriptionSource)
		}
		if !strings.HasPrefix(tool.HTTP.Path, "/") {
			t.Errorf("tool[%d].http.path = %q", i, tool.HTTP.Path)
		}
		if tool.InputSchema.Type != shared.TypeObject {
			t.Errorf("tool[%d].inputSchema.type = %q", i, tool.InputSchema.Type)
		}
		if len(tool.ParamBindings) == 0 && len(tool.InputSchema.Properties) > 0 {
			t.Errorf("tool[%d] tiene propiedades sin bindings", i)
		}
		bodies := 0
		for _, b := range tool.ParamBindings {
			if b.In == shared.ParamInBody {
				bodies++
			}
			if b.In == shared.ParamInPath && !tool.InputSchema.IsRequired(b.ArgName) {
				t.Errorf("tool[%d] path binding %q no es requerido", i, b.ArgName)
			}
		}
		if bodies > 1 {
			t.Errorf("tool[%d] tiene %d bodies", i, bodies)
		}
		if bodies == 1 && tool.HTTP.ContentType == "" {
			t.Errorf("tool[%d] con body y contentType vacío", i)
		}
	}
}

func TestParseSnapshot_PetstoreV3Details(t *testing.T) {
	t.Parallel()
	ir := parseSnapshot(t, "petstore-v3.json")

	if ir.API.Name != "swagger-petstore" {
		t.Errorf("api.name = %q", ir.API.Name)
	}
	if ir.API.BaseURL != "https://petstore3.swagger.io/api/v3" {
		t.Errorf("api.baseUrl = %q", ir.API.BaseURL)
	}
	if ir.API.WebsiteURL != "https://swagger.io" {
		t.Errorf("api.websiteUrl = %q", ir.API.WebsiteURL)
	}

	find, ok := findTool(ir, "find_pets_by_status")
	if !ok {
		t.Fatalf("falta find_pets_by_status: %v", toolNames(ir))
	}
	status, ok := find.InputSchema.Properties["status"]
	if !ok {
		t.Fatalf("find_pets_by_status sin propiedad status: %+v", find.InputSchema.Properties)
	}
	if status.Type != shared.TypeArray || status.Items == nil || status.Items.Type != shared.TypeString {
		t.Errorf("status = %+v", status)
	}
	if len(status.Items.Enum) != 3 {
		t.Errorf("status.items.enum = %v", status.Items.Enum)
	}
	if find.HTTP.Method != shared.MethodGet || find.HTTP.ContentType != "" {
		t.Errorf("http = %+v", find.HTTP)
	}
	if len(find.ParamBindings) != 1 || find.ParamBindings[0].In != shared.ParamInQuery {
		t.Errorf("bindings = %+v", find.ParamBindings)
	}
	if !find.Annotations.ReadOnlyHint || find.Annotations.DestructiveHint {
		t.Errorf("annotations = %+v", find.Annotations)
	}
	if find.DescriptionSource != shared.DescriptionSpec {
		t.Errorf("descriptionSource = %q", find.DescriptionSource)
	}

	getByID, ok := findTool(ir, "get_pet_by_id")
	if !ok {
		t.Fatalf("falta get_pet_by_id")
	}
	petID, ok := getByID.InputSchema.Properties["pet_id"]
	if !ok {
		t.Fatalf("get_pet_by_id sin pet_id (refs no resueltos): %+v", getByID.InputSchema.Properties)
	}
	if petID.Type != shared.TypeInteger {
		t.Errorf("pet_id.type = %q (el $ref de components/parameters/PetId debe resolverse)", petID.Type)
	}
	if len(getByID.AuthIDs) != 1 || getByID.AuthIDs[0] != "api_key" {
		t.Errorf("authIds = %v", getByID.AuthIDs)
	}

	addPet, ok := findTool(ir, "add_pet")
	if !ok {
		t.Fatalf("falta add_pet")
	}
	body, ok := addPet.BodyBinding()
	if !ok {
		t.Fatalf("add_pet sin binding de body")
	}
	if body.WireName != "" {
		t.Errorf("body.wireName = %q, esperaba vacío", body.WireName)
	}
	if addPet.HTTP.ContentType != shared.ContentTypeJSON {
		t.Errorf("contentType = %q", addPet.HTTP.ContentType)
	}
	petBody := addPet.InputSchema.Properties["body"]
	if petBody == nil || petBody.Type != shared.TypeObject {
		t.Fatalf("propiedad body = %+v", petBody)
	}
	if !addPet.InputSchema.IsRequired("body") {
		t.Errorf("body debería ser requerido")
	}
	if photo := petBody.Properties["photo_urls"]; photo == nil {
		// El schema del Pet usa photoUrls: la normalización de propiedades internas
		// conserva el nombre del cable, no lo snake_casa.
		if petBody.Properties["photoUrls"] == nil {
			t.Errorf("body sin photoUrls: %v", keys(petBody.Properties))
		}
	}
	if status := petBody.Properties["status"]; status == nil || len(status.Enum) != 3 {
		t.Errorf("body.status sin enum: %+v", status)
	}

	upload, ok := findTool(ir, "upload_file")
	if !ok {
		t.Fatalf("falta upload_file")
	}
	if _, hasBody := upload.BodyBinding(); hasBody {
		t.Errorf("application/octet-stream no debe producir body: %+v", upload.ParamBindings)
	}
	if upload.HTTP.ContentType != "" {
		t.Errorf("contentType = %q, esperaba vacío", upload.HTTP.ContentType)
	}
	if warningCount(ir, shared.CodeUnsupportedType) == 0 {
		t.Errorf("se esperaba un warning de media type no soportado")
	}

	byTags, _ := findTool(ir, "find_pets_by_tags")
	if !byTags.Deprecated {
		t.Errorf("find_pets_by_tags debería estar deprecated")
	}

	// oauth2 se degrada a bearer y api_key queda como apiKey en header.
	var bearer, api bool
	for _, a := range ir.Auth {
		switch a.ID {
		case "petstore_auth":
			bearer = a.Type == shared.AuthBearer
		case "api_key":
			api = a.Type == shared.AuthAPIKey && a.In == shared.AuthInHeader && a.ParamName == "api_key"
		}
	}
	if !bearer || !api {
		t.Errorf("auth = %+v", ir.Auth)
	}
	if warningCount(ir, shared.CodeUnsupportedType) == 0 {
		t.Errorf("se esperaba warning por oauth2 degradado")
	}
}

func TestParseSnapshot_PetstoreV2Details(t *testing.T) {
	t.Parallel()
	ir := parseSnapshot(t, "petstore-v2.json")

	if ir.Source.SpecFormat != shared.SpecSwagger20 {
		t.Errorf("format = %q", ir.Source.SpecFormat)
	}
	if ir.API.BaseURL != "https://petstore.swagger.io/v2" {
		t.Errorf("baseUrl = %q (schemes[0]+host+basePath)", ir.API.BaseURL)
	}
	getByID, ok := findTool(ir, "get_pet_by_id")
	if !ok {
		t.Fatalf("falta get_pet_by_id: %v", toolNames(ir))
	}
	petID := getByID.InputSchema.Properties["pet_id"]
	if petID == nil || petID.Type != shared.TypeInteger {
		t.Errorf("pet_id = %+v (el $ref de #/parameters/petId debe resolverse)", petID)
	}
	if !getByID.InputSchema.IsRequired("pet_id") {
		t.Errorf("pet_id debe ser requerido")
	}

	addPet, _ := findTool(ir, "add_pet")
	body, hasBody := addPet.BodyBinding()
	if !hasBody || body.In != shared.ParamInBody {
		t.Fatalf("add_pet sin body: %+v", addPet.ParamBindings)
	}
	if addPet.HTTP.ContentType != shared.ContentTypeJSON {
		t.Errorf("contentType = %q (consumes incluye application/json)", addPet.HTTP.ContentType)
	}
	if addPet.HTTP.Accept != shared.ContentTypeJSON {
		t.Errorf("accept = %q", addPet.HTTP.Accept)
	}

	upload, _ := findTool(ir, "upload_file")
	uploadBody, ok := upload.BodyBinding()
	if !ok {
		t.Fatalf("upload_file debería tener body desde formData: %+v", upload.ParamBindings)
	}
	if upload.HTTP.ContentType != shared.ContentTypeMultipart {
		t.Errorf("contentType = %q, esperaba multipart", upload.HTTP.ContentType)
	}
	node := upload.InputSchema.Properties[uploadBody.ArgName]
	if node == nil || node.Type != shared.TypeObject {
		t.Fatalf("body de formData = %+v", node)
	}
	if _, has := node.Properties["file"]; !has {
		t.Errorf("body de formData sin el campo file: %v", keys(node.Properties))
	}

	byStatus, _ := findTool(ir, "find_pets_by_status")
	status := byStatus.InputSchema.Properties["status"]
	if status == nil || status.Type != shared.TypeArray || status.Items == nil || len(status.Items.Enum) != 3 {
		t.Errorf("status array con enum = %+v", status)
	}
	if !byStatus.InputSchema.IsRequired("status") {
		t.Errorf("status requerido en la spec debería requerirse")
	}
	inventory, _ := findTool(ir, "get_inventory")
	if len(inventory.InputSchema.Properties) != 0 || len(inventory.ParamBindings) != 0 {
		t.Errorf("get_inventory no debe tener parámetros: %+v", inventory.ParamBindings)
	}
	if len(inventory.AuthIDs) != 1 {
		t.Errorf("authIds = %v", inventory.AuthIDs)
	}
}

func TestParseSnapshot_FakeRestApiDetails(t *testing.T) {
	t.Parallel()
	ir := parseSnapshot(t, "fakerestapi-v1.json")

	if ir.API.Name != "fake-rest-api" {
		t.Errorf("api.name = %q", ir.API.Name)
	}
	if ir.API.BaseURL != "https://fakerestapi.azurewebsites.net" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if len(ir.Auth) != 1 || ir.Auth[0].Type != shared.AuthBearer || ir.Auth[0].EnvVar != "FAKE_REST_API_BEARER" {
		t.Errorf("auth = %+v (solo bearer: apiKey in:cookie debe descartarse)", ir.Auth)
	}
	if warningCount(ir, shared.CodeUnsupportedType) == 0 {
		t.Errorf("se esperaba warning por el esquema cookie")
	}

	activitiesGet, _ := findTool(ir, "activities_get")
	if _, ok := activitiesGet.InputSchema.Properties["filter"]; !ok {
		t.Errorf("$filter debería normalizarse a filter: %v", keys(activitiesGet.InputSchema.Properties))
	}
	if b := activitiesGet.InputSchema.Properties["top"]; b == nil || b.Minimum == nil || *b.Minimum != 1 {
		t.Errorf("$top sin minimum: %+v", b)
	}

	activitiesPost, _ := findTool(ir, "activities_post")
	body := activitiesPost.InputSchema.Properties["body"]
	if body == nil || body.Type != shared.TypeObject {
		t.Fatalf("body = %+v", body)
	}
	if _, ok := body.Properties["title"]; !ok {
		t.Errorf("allOf no fusionó properties de ActivityForCreation: %v", keys(body.Properties))
	}
	if !body.IsRequired("title") {
		t.Errorf("title debía quedar requerido tras el merge de allOf: %v", body.Required)
	}
	if len(activitiesPost.AuthIDs) != 0 {
		t.Errorf("activities_post no declara security: %v", activitiesPost.AuthIDs)
	}

	booksPut, _ := findTool(ir, "books_id_put")
	if _, ok := booksPut.BodyBinding(); !ok {
		t.Errorf("application/merge-patch+json debe mapearse a body JSON")
	}
	if booksPut.HTTP.ContentType != shared.ContentTypeJSON {
		t.Errorf("contentType = %q", booksPut.HTTP.ContentType)
	}

	authorsPost, _ := findTool(ir, "authors_post")
	if len(authorsPost.AuthIDs) != 1 || authorsPost.AuthIDs[0] != ir.Auth[0].ID {
		t.Errorf("authIds = %v", authorsPost.AuthIDs)
	}

	if _, ok := findTool(ir, "users_get"); !ok || findToolMust(t, ir, "users_get").Deprecated {
		t.Errorf("users_get no debe estar deprecated")
	}
	usersIDGet := findToolMust(t, ir, "users_id_get")
	if !usersIDGet.Deprecated {
		t.Errorf("users_id_get debería estar deprecated (x-deprecated en el fixture)")
	}
}

func TestParseSnapshot_SpaceflightYAML(t *testing.T) {
	t.Parallel()
	ir := parseSnapshot(t, "spaceflight-v4.yaml")

	if ir.API.Name != "spaceflight-news-api" {
		t.Errorf("api.name = %q", ir.API.Name)
	}
	if ir.API.BaseURL != "https://api.spaceflightnewsapi.net/v4" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	articlesList, ok := findTool(ir, "articles_list")
	if !ok {
		t.Fatalf("falta articles_list: %v", toolNames(ir))
	}
	if len(articlesList.ParamBindings) != 5 {
		t.Errorf("bindings = %+v", articlesList.ParamBindings)
	}
	category := articlesList.InputSchema.Properties["category"]
	if category == nil || category.Type != shared.TypeArray || category.Items == nil || len(category.Items.Enum) != 4 {
		t.Errorf("category = %+v", category)
	}
	if len(articlesList.AuthIDs) != 1 {
		t.Errorf("debe heredar la seguridad global: %v", articlesList.AuthIDs)
	}

	reportsList, _ := findTool(ir, "reports_list")
	if len(reportsList.AuthIDs) != 0 {
		t.Errorf("security: [] debe marcar la tool como pública, obtenido %v", reportsList.AuthIDs)
	}

	// account_number no está declarado: discovery sintetiza binding + warning.
	reportRead, ok := findTool(ir, "reports_read")
	if !ok {
		t.Fatalf("falta reports_read")
	}
	var synthesized bool
	for _, b := range reportRead.ParamBindings {
		if b.In == shared.ParamInPath && b.WireName == "account_number" {
			synthesized = true
			if !reportRead.InputSchema.IsRequired(b.ArgName) {
				t.Errorf("el placeholder sintetizado debe ser requerido")
			}
		}
	}
	if !synthesized {
		t.Errorf("no se sintetizó el binding de {account_number}: %+v", reportRead.ParamBindings)
	}
	if warningCount(ir, shared.CodePartialDTO) == 0 {
		t.Errorf("se esperaba warning CodePartialDTO por el placeholder no declarado")
	}

	articleCreate, _ := findTool(ir, "articles_create")
	body := articleCreate.InputSchema.Properties["body"]
	if body == nil {
		t.Fatalf("articles_create sin body")
	}
	if _, ok := body.Properties["url"]; !ok {
		t.Errorf("allOf/props de ArticleWrite ausentes: %v", keys(body.Properties))
	}
	if cat := body.Properties["category"]; cat == nil || cat.Type != shared.TypeString || !cat.Nullable {
		t.Errorf("oneOf[string,null] debía dar string nullable, obtenido %+v", cat)
	}
	if !strings.Contains(articlesList.Description, "GET /articles/") {
		t.Errorf("description = %q", articlesList.Description)
	}
}

func TestParseSnapshot_JSONPlaceholder(t *testing.T) {
	t.Parallel()
	ir := parseSnapshot(t, "jsonplaceholder.openapi.yaml")

	want := []string{"get_posts", "create_post", "get_post_by_id", "get_comments", "get_users"}
	for _, name := range want {
		if _, ok := findTool(ir, name); !ok {
			t.Errorf("falta la tool %q: %v", name, toolNames(ir))
		}
	}
	if ir.API.BaseURL != "https://jsonplaceholder.typicode.com" {
		t.Errorf("baseUrl = %q", ir.API.BaseURL)
	}
	if len(ir.Auth) != 0 {
		t.Errorf("auth debe estar vacío: %+v", ir.Auth)
	}

	getPosts, _ := findTool(ir, "get_posts")
	if _, ok := getPosts.InputSchema.Properties["user_id"]; !ok {
		t.Errorf("userId debía normalizarse a user_id: %v", keys(getPosts.InputSchema.Properties))
	}
	binding := getPosts.ParamBindings
	if len(binding) != 3 {
		t.Errorf("bindings = %+v", binding)
	}
	for _, b := range binding {
		if b.In != shared.ParamInQuery {
			t.Errorf("binding inesperado %+v", b)
		}
	}

	createPost, _ := findTool(ir, "create_post")
	body, ok := createPost.BodyBinding()
	if !ok {
		t.Fatalf("create_post sin body")
	}
	node := createPost.InputSchema.Properties[body.ArgName]
	if node == nil || node.Type != shared.TypeObject || !node.IsRequired("title") {
		t.Errorf("body = %+v", node)
	}

	users, _ := findTool(ir, "get_users")
	if len(users.InputSchema.Properties) != 0 {
		t.Errorf("get_users no tiene parámetros: %v", keys(users.InputSchema.Properties))
	}
	if !users.Annotations.ReadOnlyHint || users.Annotations.OpenWorldHint != true {
		t.Errorf("annotations = %+v", users.Annotations)
	}
}

func TestParseSnapshot_Deterministic(t *testing.T) {
	t.Parallel()

	for _, file := range []string{
		"petstore-v3.json", "petstore-v2.json", "fakerestapi-v1.json",
		"spaceflight-v4.yaml", "jsonplaceholder.openapi.yaml",
	} {
		file := file
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			data := readSnapshot(t, file)
			p := openapi.NewParser(openapi.WithClock(fixedClock))

			first, err := p.Parse(context.Background(), data, "https://api.example.com/spec", shared.SourceFileOpenAPI, "")
			if err != nil {
				t.Fatal(err)
			}
			second, err := p.Parse(context.Background(), data, "https://api.example.com/spec", shared.SourceFileOpenAPI, "")
			if err != nil {
				t.Fatal(err)
			}
			a, _, err := shared.Marshal(first)
			if err != nil {
				t.Fatal(err)
			}
			b, _, err := shared.Marshal(second)
			if err != nil {
				t.Fatal(err)
			}
			if string(a) != string(b) {
				t.Errorf("dos pasadas de %s produjeron IR distintos", file)
			}
			if !json.Valid(a) {
				t.Errorf("Marshal no produjo JSON válido")
			}
		})
	}
}

func TestParseSnapshot_SourceAndOverride(t *testing.T) {
	t.Parallel()
	data := readSnapshot(t, "petstore-v3.json")
	p := openapi.NewParser(openapi.WithClock(fixedClock))

	ir, err := p.Parse(context.Background(), data, "/tmp/petstore.json", shared.SourceFileOpenAPI, "https://prod.example.com/api")
	if err != nil {
		t.Fatal(err)
	}
	if ir.Source.Type != shared.SourceFileOpenAPI || ir.Source.Location != "/tmp/petstore.json" {
		t.Errorf("source = %+v", ir.Source)
	}
	if ir.API.BaseURL != "https://prod.example.com/api" {
		t.Errorf("override ignorado: baseUrl = %q", ir.API.BaseURL)
	}
	if diags, err := ir.Validate(); err != nil {
		t.Errorf("validate: %v", diags.Errors())
	}

	// override inválido: se descarta con warning y se conserva el server de la spec.
	ir2, err := p.Parse(context.Background(), data, "/tmp/petstore.json", shared.SourceFileOpenAPI, "not-a-url")
	if err != nil {
		t.Fatal(err)
	}
	if ir2.API.BaseURL != "https://petstore3.swagger.io/api/v3" {
		t.Errorf("baseUrl = %q", ir2.API.BaseURL)
	}
	if warningCount(ir2, shared.CodeInvalidFormat) == 0 {
		t.Errorf("se esperaba warning por override inválido")
	}
}

// ---------------------------------------------------------------------------
// helpers de aserción
// ---------------------------------------------------------------------------

func toolNames(ir *shared.IR) []string {
	out := make([]string, 0, len(ir.Tools))
	for _, t := range ir.Tools {
		out = append(out, t.Name)
	}
	return out
}

func keys(m map[string]*shared.SchemaNode) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func warningCount(ir *shared.IR, code string) int {
	n := 0
	for _, d := range ir.Warnings {
		if d.Code == code && d.Severity == shared.SeverityWarning {
			n++
		}
	}
	return n
}

func findToolMust(t *testing.T, ir *shared.IR, name string) shared.ToolSpec {
	t.Helper()
	tool, ok := findTool(ir, name)
	if !ok {
		t.Fatalf("falta la tool %q: %v", name, toolNames(ir))
	}
	return tool
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
