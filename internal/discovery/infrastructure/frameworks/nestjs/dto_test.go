package nestjs

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func fixtureDir(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "..", "testdata", "nestjs", name)
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("abs fixture path: %v", err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("fixture %s not found at %s: %v", name, abs, err)
	}
	return abs
}

func resolveDTO(t *testing.T, root, relFile, typeName string, line int) (*shared.SchemaNode, shared.Diagnostics) {
	t.Helper()
	r, err := NewDTOResolver(root)
	if err != nil {
		t.Fatalf("NewDTOResolver: %v", err)
	}
	node, diags := r.ResolveType(filepath.Join(root, filepath.FromSlash(relFile)), typeName, line)
	if node == nil {
		t.Fatal("ResolveType returned nil schema")
	}
	return node, diags
}

func prop(t *testing.T, node *shared.SchemaNode, name string) *shared.SchemaNode {
	t.Helper()
	if node.Type != shared.TypeObject {
		t.Fatalf("expected object schema, got %q", node.Type)
	}
	p, ok := node.Properties[name]
	if !ok || p == nil {
		t.Fatalf("property %q missing (have %v)", name, sortedProps(node))
	}
	return p
}

func sortedProps(node *shared.SchemaNode) []string {
	out := make([]string, 0, len(node.Properties))
	for k := range node.Properties {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func enumStrings(node *shared.SchemaNode) []string {
	out := make([]string, 0, len(node.Enum))
	for _, v := range node.Enum {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func hasDiagnostic(diags shared.Diagnostics, code string) (shared.Diagnostic, bool) {
	for _, d := range diags {
		if d.Code == code {
			return d, true
		}
	}
	return shared.Diagnostic{}, false
}

func assertLocatedWarnings(t *testing.T, diags shared.Diagnostics) {
	t.Helper()
	for i, d := range diags {
		if d.File == "" {
			t.Errorf("diagnostic %d (%s) missing File", i, d.Code)
		}
		if d.Line <= 0 {
			t.Errorf("diagnostic %d (%s) missing Line", i, d.Code)
		}
	}
}

func validateSchemaInIR(t *testing.T, schema *shared.SchemaNode, diags shared.Diagnostics) {
	t.Helper()
	if schema == nil {
		t.Fatal("cannot validate nil schema")
	}
	root := &shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"value": schema,
		},
		Required: []string{"value"},
	}
	ir := shared.New(
		shared.SourceInfo{
			Type:       shared.SourceLocalNestJS,
			Location:   "testdata/nestjs",
			SpecFormat: shared.SpecNestJSAST,
			Framework:  "nestjs",
		},
		shared.APIInfo{
			Name:               "test-api",
			Title:              "Test API",
			Version:            "1.0.0",
			BaseURL:            "https://api.example.com",
			Description:        "Fixture API",
			Instructions:       "Use the tools wisely.",
			InstructionsSource: shared.InstructionsSynthesized,
		},
		time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	)
	ir.Tools = []shared.ToolSpec{{
		Name:              "test_tool",
		Group:             "test",
		Summary:           "Test tool",
		Description:       "Test tool description",
		DescriptionSource: shared.DescriptionSpec,
		HTTP: shared.HTTPBinding{
			Method:      shared.MethodGet,
			Path:        "/test",
			ContentType: shared.ContentTypeNone,
			Accept:      "application/json",
		},
		InputSchema: *root,
		ParamBindings: []shared.ParamBinding{
			{ArgName: "value", In: shared.ParamInQuery, WireName: "value"},
		},
		AuthIDs: []string{},
	}}
	ir.Warnings = append(shared.Diagnostics{}, diags...)
	if _, err := ir.Validate(); err != nil {
		t.Fatalf("IR validation failed: %v (diagnostics: %v)", err, ir.Warnings)
	}
}

func TestDTOResolverBasicCRUD(t *testing.T) {
	root := fixtureDir(t, "01-basic-crud")
	create, diags := resolveDTO(t, root, "src/users/create-user.dto.ts", "CreateUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if create.Type != shared.TypeObject {
		t.Fatalf("CreateUserDto type = %q, want object", create.Type)
	}
	if got, want := strings.Join(create.Required, ","), "email,name"; got != want {
		t.Fatalf("CreateUserDto required = %q, want %q", got, want)
	}
	name := prop(t, create, "name")
	if name.Type != shared.TypeString {
		t.Fatalf("name type = %q", name.Type)
	}
	email := prop(t, create, "email")
	if email.Type != shared.TypeString {
		t.Fatalf("email type = %q", email.Type)
	}
	age := prop(t, create, "age")
	if age.Type != shared.TypeNumber {
		t.Fatalf("age type = %q", age.Type)
	}
	if create.IsRequired("age") {
		t.Fatal("age should be optional")
	}
	active := prop(t, create, "active")
	if active.Type != shared.TypeBoolean {
		t.Fatalf("active type = %q", active.Type)
	}
	if create.IsRequired("active") {
		t.Fatal("active should be optional")
	}
	validateSchemaInIR(t, create, diags)

	update, diags := resolveDTO(t, root, "src/users/update-user.dto.ts", "UpdateUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if len(update.Required) != 0 {
		t.Fatalf("UpdateUserDto required = %v, want all optional", update.Required)
	}
	if len(update.Properties) != 4 {
		t.Fatalf("UpdateUserDto props = %v", sortedProps(update))
	}
	validateSchemaInIR(t, update, diags)
}

func TestDTOResolverDTOsAndValidation(t *testing.T) {
	root := fixtureDir(t, "02-dtos-and-validation")

	create, diags := resolveDTO(t, root, "src/users/create-user.dto.ts", "CreateUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if got, want := strings.Join(create.Required, ","), "address,age,email,name,role"; got != want {
		t.Fatalf("CreateUserDto required = %q, want %q", got, want)
	}

	name := prop(t, create, "name")
	if name.Type != shared.TypeString {
		t.Fatalf("name type = %q", name.Type)
	}
	if name.MinLength == nil || *name.MinLength != 2 {
		t.Fatalf("name minLength = %v, want 2", name.MinLength)
	}
	if name.MaxLength == nil || *name.MaxLength != 80 {
		t.Fatalf("name maxLength = %v, want 80", name.MaxLength)
	}
	if name.Description != "Display name shown across the API." {
		t.Fatalf("name description = %q", name.Description)
	}

	email := prop(t, create, "email")
	if email.Type != shared.TypeString || email.Format != "email" {
		t.Fatalf("email = %+v", email)
	}
	if email.Description != "Primary contact email address." {
		t.Fatalf("email description = %q", email.Description)
	}

	age := prop(t, create, "age")
	if age.Type != shared.TypeInteger {
		t.Fatalf("age type = %q, want integer", age.Type)
	}
	if age.Minimum == nil || *age.Minimum != 18 {
		t.Fatalf("age minimum = %v, want 18", age.Minimum)
	}
	if age.Maximum == nil || *age.Maximum != 120 {
		t.Fatalf("age maximum = %v, want 120", age.Maximum)
	}

	role := prop(t, create, "role")
	if role.Type != shared.TypeString {
		t.Fatalf("role type = %q", role.Type)
	}
	if got := strings.Join(enumStrings(role), ","); got != "admin,editor,viewer" {
		t.Fatalf("role enum = %q", got)
	}

	active := prop(t, create, "active")
	if active.Type != shared.TypeBoolean {
		t.Fatalf("active type = %q", active.Type)
	}
	if create.IsRequired("active") {
		t.Fatal("active should be optional")
	}

	address := prop(t, create, "address")
	if address.Type != shared.TypeObject {
		t.Fatalf("address type = %q", address.Type)
	}
	if got, want := strings.Join(address.Required, ","), "city,street"; got != want {
		t.Fatalf("address required = %q, want %q", got, want)
	}
	if prop(t, address, "street").Type != shared.TypeString {
		t.Fatal("address.street should be string")
	}
	if prop(t, address, "city").Type != shared.TypeString {
		t.Fatal("address.city should be string")
	}
	if prop(t, address, "zipCode").Type != shared.TypeString || address.IsRequired("zipCode") {
		t.Fatal("address.zipCode should be optional string")
	}

	tags := prop(t, create, "tags")
	if tags.Type != shared.TypeArray || tags.Items == nil || tags.Items.Type != shared.TypeString {
		t.Fatalf("tags = %+v", tags)
	}
	if create.IsRequired("tags") {
		t.Fatal("tags should be optional")
	}

	website := prop(t, create, "website")
	if website.Type != shared.TypeString || website.Format != "uri" || create.IsRequired("website") {
		t.Fatalf("website = %+v", website)
	}
	externalID := prop(t, create, "externalId")
	if externalID.Type != shared.TypeString || externalID.Format != "uuid" || create.IsRequired("externalId") {
		t.Fatalf("externalId = %+v", externalID)
	}
	validateSchemaInIR(t, create, diags)

	update, diags := resolveDTO(t, root, "src/users/update-user.dto.ts", "UpdateUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if len(update.Required) != 0 {
		t.Fatalf("UpdateUserDto required = %v, want none", update.Required)
	}
	if len(update.Properties) != len(create.Properties) {
		t.Fatalf("UpdateUserDto props = %d, want %d", len(update.Properties), len(create.Properties))
	}
	uname := prop(t, update, "name")
	if uname.MinLength == nil || *uname.MinLength != 2 || uname.MaxLength == nil || *uname.MaxLength != 80 {
		t.Fatalf("UpdateUserDto.name lost constraints: %+v", uname)
	}
	if prop(t, update, "role").Type != shared.TypeString {
		t.Fatal("UpdateUserDto.role should remain enum string")
	}
	validateSchemaInIR(t, update, diags)

	public, diags := resolveDTO(t, root, "src/users/update-user.dto.ts", "PublicUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if got, want := strings.Join(sortedProps(public), ","), "email,name,role"; got != want {
		t.Fatalf("PublicUserDto props = %q, want %q", got, want)
	}
	if got, want := strings.Join(public.Required, ","), "email,name,role"; got != want {
		t.Fatalf("PublicUserDto required = %q, want %q", got, want)
	}
	validateSchemaInIR(t, public, diags)

	register, diags := resolveDTO(t, root, "src/users/update-user.dto.ts", "RegisterUserDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if _, ok := register.Properties["role"]; ok {
		t.Fatal("RegisterUserDto should omit role")
	}
	if len(register.Properties) != 8 {
		t.Fatalf("RegisterUserDto props = %v", sortedProps(register))
	}
	if got, want := strings.Join(register.Required, ","), "address,age,email,name"; got != want {
		t.Fatalf("RegisterUserDto required = %q, want %q", got, want)
	}
	validateSchemaInIR(t, register, diags)
}

func TestDTOResolverSwaggerAndPrefix(t *testing.T) {
	root := fixtureDir(t, "03-swagger-and-prefix")
	order, diags := resolveDTO(t, root, "src/orders/create-order.dto.ts", "CreateOrderDto", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if got, want := strings.Join(order.Required, ","), "productId,quantity,reference"; got != want {
		t.Fatalf("CreateOrderDto required = %q, want %q", got, want)
	}

	reference := prop(t, order, "reference")
	if reference.Type != shared.TypeString || reference.Description != "Customer-facing order reference" {
		t.Fatalf("reference = %+v", reference)
	}
	if reference.MinLength == nil || *reference.MinLength != 3 {
		t.Fatalf("reference minLength = %v", reference.MinLength)
	}
	productID := prop(t, order, "productId")
	if productID.Format != "" || productID.Description != "Product identifier" {
		t.Fatalf("productId = %+v", productID)
	}
	quantity := prop(t, order, "quantity")
	if quantity.Type != shared.TypeInteger || quantity.Minimum == nil || *quantity.Minimum != 1 {
		t.Fatalf("quantity = %+v", quantity)
	}
	if quantity.Description != "Number of units ordered" {
		t.Fatalf("quantity description = %q", quantity.Description)
	}
	status := prop(t, order, "status")
	if status.Type != shared.TypeString || order.IsRequired("status") {
		t.Fatalf("status = %+v", status)
	}
	if got := strings.Join(enumStrings(status), ","); got != "pending,paid,shipped,cancelled" {
		t.Fatalf("status enum = %q", got)
	}
	if status.Description != "Initial status of the order" {
		t.Fatalf("status description = %q", status.Description)
	}
	note := prop(t, order, "note")
	if note.Type != shared.TypeString || order.IsRequired("note") {
		t.Fatalf("note = %+v", note)
	}
	if note.Description != "Free-form note attached to the order" {
		t.Fatalf("note description = %q", note.Description)
	}
	validateSchemaInIR(t, order, diags)
}

func TestDTOResolverEdgeCases(t *testing.T) {
	root := fixtureDir(t, "04-edge-cases")
	search, diags := resolveDTO(t, root, "src/common/dto/search-project.dto.ts", "SearchProjectDto", 1)

	query := prop(t, search, "query")
	if query.Type != shared.TypeString || !search.IsRequired("query") {
		t.Fatalf("query = %+v", query)
	}

	priority := prop(t, search, "priority")
	if priority.Type != shared.TypeString || search.IsRequired("priority") {
		t.Fatalf("priority = %+v", priority)
	}
	if got := strings.Join(enumStrings(priority), ","); got != "low,medium,high" {
		t.Fatalf("priority enum = %q", got)
	}

	filters := prop(t, search, "filters")
	if filters.Type != shared.TypeAny {
		t.Fatalf("filters type = %q, want any", filters.Type)
	}
	if search.IsRequired("filters") {
		t.Fatal("filters should be optional")
	}
	if _, ok := hasDiagnostic(diags, shared.CodeUnsupportedType); !ok {
		t.Fatalf("expected UNSUPPORTED_TYPE warning for DynamicFilter, got %v", diags)
	}

	tree := prop(t, search, "tree")
	if tree.Type != shared.TypeAny {
		t.Fatalf("tree type = %q, want any (cyclic degradation)", tree.Type)
	}
	if search.IsRequired("tree") {
		t.Fatal("tree should be optional")
	}
	if d, ok := hasDiagnostic(diags, shared.CodePartialDTO); !ok {
		t.Fatalf("expected PARTIAL_DTO warning for cyclic TreeNodeDto, got %v", diags)
	} else if !strings.Contains(d.Message, "TreeNodeDto") {
		t.Fatalf("PARTIAL_DTO message = %q", d.Message)
	}

	rawPayload := prop(t, search, "rawPayload")
	if rawPayload.Type != shared.TypeObject || rawPayload.AdditionalProperties == nil || !*rawPayload.AdditionalProperties || search.IsRequired("rawPayload") {
		t.Fatalf("rawPayload = %+v", rawPayload)
	}
	assertLocatedWarnings(t, diags)
	validateSchemaInIR(t, search, diags)

	inlineRaw := "{ title: string; done?: boolean }"
	inline, inlineDiags := resolveDTO(t, root, "src/common/dto/search-project.dto.ts", inlineRaw, 10)
	if len(inlineDiags) != 0 {
		t.Fatalf("unexpected inline diagnostics: %v", inlineDiags)
	}
	if inline.Type != shared.TypeObject {
		t.Fatalf("inline type = %q", inline.Type)
	}
	if got, want := strings.Join(sortedProps(inline), ","), "done,title"; got != want {
		t.Fatalf("inline props = %q, want %q", got, want)
	}
	if got, want := strings.Join(inline.Required, ","), "title"; got != want {
		t.Fatalf("inline required = %q, want %q", got, want)
	}
	if prop(t, inline, "title").Type != shared.TypeString {
		t.Fatal("inline title should be string")
	}
	if done := prop(t, inline, "done"); done.Type != shared.TypeBoolean || inline.IsRequired("done") {
		t.Fatalf("inline done = %+v", done)
	}
	validateSchemaInIR(t, inline, inlineDiags)
}

func TestDTOResolverTypeConstructs(t *testing.T) {
	root := fixtureDir(t, "01-basic-crud")
	file := filepath.Join(root, "src/users/create-user.dto.ts")
	r, err := NewDTOResolver(root)
	if err != nil {
		t.Fatalf("NewDTOResolver: %v", err)
	}

	cases := []struct {
		expr   string
		check  func(t *testing.T, n *shared.SchemaNode)
		warn   bool
		code   string
		object bool
	}{
		{expr: "string", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeString {
				t.Fatalf("type = %q", n.Type)
			}
		}},
		{expr: "number", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeNumber {
				t.Fatalf("type = %q", n.Type)
			}
		}},
		{expr: "boolean", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeBoolean {
				t.Fatalf("type = %q", n.Type)
			}
		}},
		{expr: "Date", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeString || n.Format != "date-time" {
				t.Fatalf("Date = %+v", n)
			}
		}},
		{expr: "string[]", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeArray || n.Items == nil || n.Items.Type != shared.TypeString {
				t.Fatalf("string[] = %+v", n)
			}
		}},
		{expr: "readonly number[]", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeArray || n.Items == nil || n.Items.Type != shared.TypeNumber {
				t.Fatalf("readonly number[] = %+v", n)
			}
		}},
		{expr: "Array<boolean>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeArray || n.Items == nil || n.Items.Type != shared.TypeBoolean {
				t.Fatalf("Array<boolean> = %+v", n)
			}
		}},
		{expr: "ReadonlyArray<string>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeArray || n.Items == nil || n.Items.Type != shared.TypeString {
				t.Fatalf("ReadonlyArray<string> = %+v", n)
			}
		}},
		{expr: "'low' | 'medium' | 'high'", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeString || strings.Join(enumStrings(n), ",") != "low,medium,high" {
				t.Fatalf("string union = %+v", n)
			}
		}},
		{expr: "1 | 2 | 3", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeInteger || len(n.Enum) != 3 {
				t.Fatalf("int union = %+v", n)
			}
		}},
		{expr: "1 | 2.5", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeNumber || len(n.Enum) != 2 {
				t.Fatalf("float union = %+v", n)
			}
		}},
		{expr: "string | null", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeString || !n.Nullable {
				t.Fatalf("nullable string = %+v", n)
			}
		}},
		{expr: "string | undefined", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeString || n.Nullable {
				t.Fatalf("undefined union = %+v", n)
			}
		}},
		{expr: "string | number", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeAny || len(n.AnyOf) != 2 || n.AnyOf[0].Type != shared.TypeString || n.AnyOf[1].Type != shared.TypeNumber {
				t.Fatalf("mixed union = %+v", n)
			}
		}},
		{expr: "unknown", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeAny {
				t.Fatalf("unknown = %+v", n)
			}
		}},
		{expr: "Record<string, any>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || n.AdditionalProperties == nil || !*n.AdditionalProperties {
				t.Fatalf("Record<string, any> = %+v", n)
			}
		}},
		{expr: "Record<string, string>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || n.AdditionalProperties == nil || !*n.AdditionalProperties {
				t.Fatalf("Record<string, string> = %+v", n)
			}
		}},
		{expr: "Record<'a' | 'b', number>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || len(n.Properties) != 2 || n.Properties["a"].Type != shared.TypeNumber || n.Properties["b"].Type != shared.TypeNumber || len(n.Required) != 2 {
				t.Fatalf("Record<'a' | 'b', number> = %+v", n)
			}
		}},
		{expr: "Partial<CreateUserDto>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || len(n.Required) != 0 || len(n.Properties) != 4 {
				t.Fatalf("Partial = %+v", n)
			}
		}},
		{expr: "Required<Partial<CreateUserDto>>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || len(n.Required) != 4 {
				t.Fatalf("Required = %+v", n)
			}
		}},
		{expr: "Readonly<CreateUserDto>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject || len(n.Properties) != 4 {
				t.Fatalf("Readonly = %+v", n)
			}
		}},
		{expr: "Pick<CreateUserDto, 'name' | 'email'>", check: func(t *testing.T, n *shared.SchemaNode) {
			if got, want := strings.Join(sortedProps(n), ","), "email,name"; got != want {
				t.Fatalf("Pick props = %q, want %q", got, want)
			}
		}},
		{expr: "Omit<CreateUserDto, 'age' | 'active'>", check: func(t *testing.T, n *shared.SchemaNode) {
			if got, want := strings.Join(sortedProps(n), ","), "email,name"; got != want {
				t.Fatalf("Omit props = %q, want %q", got, want)
			}
		}},
		{expr: "Promise<CreateUserDto>", check: func(t *testing.T, n *shared.SchemaNode) {
			if n.Type != shared.TypeObject {
				t.Fatalf("Promise = %+v", n)
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.expr, func(t *testing.T) {
			node, diags := r.ResolveType(file, tc.expr, 7)
			if node == nil {
				t.Fatal("nil node")
			}
			tc.check(t, node)
			if tc.warn {
				if _, ok := hasDiagnostic(diags, tc.code); !ok {
					t.Fatalf("expected warning %s, got %v", tc.code, diags)
				}
				assertLocatedWarnings(t, diags)
			} else if len(diags) != 0 {
				t.Fatalf("unexpected diagnostics: %v", diags)
			}
			validateSchemaInIR(t, node, diags)
		})
	}
}

func TestDTOResolverMissingTsconfig(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "dto.ts")
	if err := os.WriteFile(file, []byte("export class Foo { bar: string; }\n"), 0o600); err != nil {
		t.Fatalf("write dto: %v", err)
	}
	r, err := NewDTOResolver(root)
	if err != nil {
		t.Fatalf("NewDTOResolver without tsconfig: %v", err)
	}
	node, diags := r.ResolveType(file, "Foo", 1)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if node.Type != shared.TypeObject || prop(t, node, "bar").Type != shared.TypeString {
		t.Fatalf("Foo = %+v", node)
	}
	validateSchemaInIR(t, node, diags)
}

func TestDTOResolverIntersectionAndGuardInheritance(t *testing.T) {
	root := t.TempDir()
	dtoFile := filepath.Join(root, "order.dto.ts")
	if err := os.WriteFile(dtoFile, []byte(`
import { IsNumber, IsOptional, IsString } from 'class-validator';
export class CreateOrderDto {
  @IsNumber()
  userId: number;

  @IsString()
  @IsOptional()
  notes?: string;
}
`), 0o600); err != nil {
		t.Fatalf("write dto: %v", err)
	}
	ctrlFile := filepath.Join(root, "orders.controller.ts")
	if err := os.WriteFile(ctrlFile, []byte(`
import { CreateOrderDto } from './order.dto';
export class OrdersController {}
`), 0o600); err != nil {
		t.Fatalf("write controller: %v", err)
	}
	jwtFile := filepath.Join(root, "jwt-auth.guard.ts")
	if err := os.WriteFile(jwtFile, []byte(`export class JwtAuthGuard {}`), 0o600); err != nil {
		t.Fatalf("write jwt guard: %v", err)
	}
	adminFile := filepath.Join(root, "admin.guard.ts")
	if err := os.WriteFile(adminFile, []byte(`
import { JwtAuthGuard } from './jwt-auth.guard';
export class AdminGuard extends JwtAuthGuard {}
`), 0o600); err != nil {
		t.Fatalf("write admin guard: %v", err)
	}
	r, err := NewDTOResolver(root)
	if err != nil {
		t.Fatalf("NewDTOResolver: %v", err)
	}
	node, diags := r.ResolveType(ctrlFile, "CreateOrderDto & { user?: number | { id?: number }; address?: number | { id?: number } }", 10)
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if node.Type != shared.TypeObject {
		t.Fatalf("expected object, got %+v", node)
	}
	if !node.IsRequired("userId") || node.IsRequired("notes") || node.IsRequired("user") {
		t.Fatalf("unexpected required fields: %v", node.Required)
	}
	userProp := prop(t, node, "user")
	if userProp.Type != shared.TypeAny || len(userProp.AnyOf) != 2 {
		t.Fatalf("expected AnyOf union on user, got %+v", userProp)
	}
	validateSchemaInIR(t, node, diags)

	if !r.GuardRequiresBearerAuth(adminFile, "AdminGuard") {
		t.Fatal("expected AdminGuard extending JwtAuthGuard to require bearer auth")
	}
	if r.GuardRequiresBearerAuth(adminFile, "PublicGuard") {
		t.Fatal("expected unknown PublicGuard not to require bearer auth")
	}
}
