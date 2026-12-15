package nestjs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func nestFixturePath(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "..", "..", "testdata", "nestjs", name)
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("fixture path %s: %v", name, err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return abs
}

func scanNestFixture(t *testing.T, name string) (*ProjectInfo, []ExtractedEndpoint) {
	t.Helper()
	root := nestFixturePath(t, name)
	info, err := InspectProject(context.Background(), root)
	if err != nil {
		t.Fatalf("InspectProject(%s): %v", name, err)
	}
	endpoints, diags, err := ScanControllers(context.Background(), root, info)
	if err != nil {
		t.Fatalf("ScanControllers(%s): %v", name, err)
	}
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics for %s: %v", name, diags)
	}
	return info, endpoints
}

func endpointByMethod(t *testing.T, endpoints []ExtractedEndpoint, method string) ExtractedEndpoint {
	t.Helper()
	for _, ep := range endpoints {
		if ep.MethodName == method {
			return ep
		}
	}
	t.Fatalf("endpoint with method %q not found", method)
	return ExtractedEndpoint{}
}

func paramByName(t *testing.T, ep ExtractedEndpoint, name string) ExtractedParam {
	t.Helper()
	for _, p := range ep.Params {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("param %q not found in %s", name, ep.MethodName)
	return ExtractedParam{}
}

func TestScanControllersBasicCRUD(t *testing.T) {
	root := nestFixturePath(t, "01-basic-crud")
	info, eps := scanNestFixture(t, "01-basic-crud")
	if info.GlobalPrefix != "" || info.Versioning.Enabled {
		t.Fatalf("unexpected project config: %#v", info)
	}
	if len(eps) != 5 {
		t.Fatalf("endpoint count = %d, want 5: %#v", len(eps), eps)
	}
	want := []struct {
		method, name, path string
		paramCount         int
	}{
		{"GET", "findAll", "/users", 3},
		{"GET", "findOne", "/users/{id}", 1},
		{"POST", "create", "/users", 1},
		{"PATCH", "update", "/users/{id}", 2},
		{"DELETE", "remove", "/users/{id}", 1},
	}
	for i, w := range want {
		ep := eps[i]
		if string(ep.HTTPMethod) != w.method || ep.MethodName != w.name || ep.Path != w.path {
			t.Fatalf("endpoint[%d] = %s %s (%s), want %s %s (%s)", i, ep.HTTPMethod, ep.Path, ep.MethodName, w.method, w.path, w.name)
		}
		if len(ep.Params) != w.paramCount {
			t.Fatalf("%s param count = %d, want %d", ep.MethodName, len(ep.Params), w.paramCount)
		}
		if ep.ControllerName != "UsersController" || ep.Group != "users" {
			t.Fatalf("%s controller/group = %q/%q", ep.MethodName, ep.ControllerName, ep.Group)
		}
		if ep.DescriptionSource != shared.DescriptionSynthesized {
			t.Fatalf("%s description source = %q", ep.MethodName, ep.DescriptionSource)
		}
		if ep.RequiresBearerAuth || ep.Deprecated {
			t.Fatalf("%s auth/deprecated = %v/%v", ep.MethodName, ep.RequiresBearerAuth, ep.Deprecated)
		}
		if ep.Summary != w.method+" "+w.path {
			t.Fatalf("%s summary = %q", ep.MethodName, ep.Summary)
		}
		if !strings.Contains(ep.Description, ep.ControllerName+"."+ep.MethodName) {
			t.Fatalf("%s description = %q", ep.MethodName, ep.Description)
		}
		if ep.File != filepath.Join(root, "src", "users", "users.controller.ts") {
			t.Fatalf("%s file = %q", ep.MethodName, ep.File)
		}
		if ep.RelFile != "src/users/users.controller.ts" {
			t.Fatalf("%s relFile = %q", ep.MethodName, ep.RelFile)
		}
		if ep.ParsedFile == nil || ep.Line <= 0 {
			t.Fatalf("%s parsedFile=%v line=%d", ep.MethodName, ep.ParsedFile, ep.Line)
		}
	}

	findAll := endpointByMethod(t, eps, "findAll")
	page := paramByName(t, findAll, "page")
	if page.In != shared.ParamInQuery || page.WireName != "page" || page.TypeExpr != "number" || !page.Optional || page.Line <= 0 {
		t.Fatalf("page param = %#v", page)
	}
	limit := paramByName(t, findAll, "limit")
	if limit.In != shared.ParamInQuery || limit.WireName != "limit" || limit.TypeExpr != "number" || !limit.Optional {
		t.Fatalf("limit param = %#v", limit)
	}
	search := paramByName(t, findAll, "search")
	if search.In != shared.ParamInQuery || search.WireName != "search" || search.TypeExpr != "string" || !search.Optional {
		t.Fatalf("search param = %#v", search)
	}

	findOne := endpointByMethod(t, eps, "findOne")
	id := paramByName(t, findOne, "id")
	if id.In != shared.ParamInPath || id.WireName != "id" || id.TypeExpr != "string" || id.Optional {
		t.Fatalf("findOne id param = %#v", id)
	}

	create := endpointByMethod(t, eps, "create")
	body := paramByName(t, create, "createUserDto")
	if body.In != shared.ParamInBody || body.WireName != "" || body.TypeExpr != "CreateUserDto" || body.Optional {
		t.Fatalf("create body param = %#v", body)
	}

	update := endpointByMethod(t, eps, "update")
	if update.Params[0].Name != "id" || update.Params[0].In != shared.ParamInPath {
		t.Fatalf("update param[0] = %#v", update.Params[0])
	}
	updateBody := paramByName(t, update, "updateUserDto")
	if updateBody.In != shared.ParamInBody || updateBody.WireName != "" || updateBody.TypeExpr != "UpdateUserDto" {
		t.Fatalf("update body param = %#v", updateBody)
	}
}

func TestScanControllersDTOsAndValidation(t *testing.T) {
	_, eps := scanNestFixture(t, "02-dtos-and-validation")
	if len(eps) != 6 {
		t.Fatalf("endpoint count = %d, want 6", len(eps))
	}
	routes := map[string]string{
		"findAll":  "GET /users",
		"findOne":  "GET /users/{id}",
		"create":   "POST /users",
		"register": "POST /users/register",
		"update":   "PATCH /users/{id}",
		"remove":   "DELETE /users/{id}",
	}
	for method, want := range routes {
		ep := endpointByMethod(t, eps, method)
		got := string(ep.HTTPMethod) + " " + ep.Path
		if got != want {
			t.Fatalf("%s route = %q, want %q", method, got, want)
		}
		if ep.Group != "users" || ep.DescriptionSource != shared.DescriptionSynthesized || ep.RequiresBearerAuth {
			t.Fatalf("%s metadata = group %q source %q auth %v", method, ep.Group, ep.DescriptionSource, ep.RequiresBearerAuth)
		}
	}
	findAll := endpointByMethod(t, eps, "findAll")
	role := paramByName(t, findAll, "role")
	if role.In != shared.ParamInQuery || role.WireName != "role" || role.TypeExpr != "UserRole" || !role.Optional {
		t.Fatalf("role param = %#v", role)
	}
	register := endpointByMethod(t, eps, "register")
	if len(register.Params) != 2 {
		t.Fatalf("register params = %#v", register.Params)
	}
	if register.Params[0].Name != "dto" || register.Params[0].In != shared.ParamInBody || register.Params[0].TypeExpr != "RegisterUserDto" {
		t.Fatalf("register body param = %#v", register.Params[0])
	}
	requestID := paramByName(t, register, "requestId")
	if requestID.In != shared.ParamInHeader || requestID.WireName != "x-request-id" || requestID.TypeExpr != "string" || !requestID.Optional {
		t.Fatalf("x-request-id param = %#v", requestID)
	}
	create := endpointByMethod(t, eps, "create")
	createBody := paramByName(t, create, "dto")
	if createBody.In != shared.ParamInBody || createBody.WireName != "" || createBody.TypeExpr != "CreateUserDto" || createBody.Optional {
		t.Fatalf("create body param = %#v", createBody)
	}
	update := endpointByMethod(t, eps, "update")
	updateBody := paramByName(t, update, "dto")
	if updateBody.In != shared.ParamInBody || updateBody.TypeExpr != "UpdateUserDto" {
		t.Fatalf("update body param = %#v", updateBody)
	}
}

func TestScanControllersSwaggerPrefixAndVersions(t *testing.T) {
	root := nestFixturePath(t, "03-swagger-and-prefix")
	info, eps := scanNestFixture(t, "03-swagger-and-prefix")
	if info.GlobalPrefix != "api/v1" || !info.Versioning.Enabled || info.Versioning.Type != "URI" || info.Versioning.Prefix != "v" {
		t.Fatalf("project config = %#v", info)
	}
	if len(eps) != 5 {
		t.Fatalf("endpoint count = %d, want 5", len(eps))
	}
	findAll := endpointByMethod(t, eps, "findAll")
	findAllV2 := endpointByMethod(t, eps, "findAllV2")
	findOne := endpointByMethod(t, eps, "findOne")
	create := endpointByMethod(t, eps, "create")
	remove := endpointByMethod(t, eps, "remove")

	wantPaths := map[string]string{
		"findAll":   "/api/v1/orders",
		"findAllV2": "/api/v1/v2/orders",
		"findOne":   "/api/v1/orders/{orderId}",
		"create":    "/api/v1/orders",
		"remove":    "/api/v1/orders/{orderId}",
	}
	for _, ep := range eps {
		if ep.Path != wantPaths[ep.MethodName] {
			t.Fatalf("%s path = %q, want %q", ep.MethodName, ep.Path, wantPaths[ep.MethodName])
		}
		if !ep.RequiresBearerAuth {
			t.Fatalf("%s should require bearer auth", ep.MethodName)
		}
		if ep.Group != "orders" || ep.ControllerName != "OrdersController" {
			t.Fatalf("%s group/controller = %q/%q", ep.MethodName, ep.Group, ep.ControllerName)
		}
		if ep.RelFile != "src/orders/orders.controller.ts" || ep.File != filepath.Join(root, "src", "orders", "orders.controller.ts") {
			t.Fatalf("%s files = %q / %q", ep.MethodName, ep.RelFile, ep.File)
		}
		if ep.Deprecated {
			t.Fatalf("%s unexpectedly deprecated", ep.MethodName)
		}
	}

	if findAll.DescriptionSource != shared.DescriptionSpec || findAll.Summary != "List all orders" || findAll.Description != "Returns a paginated list of customer orders." {
		t.Fatalf("findAll description = %#v", findAll)
	}
	status := paramByName(t, findAll, "status")
	if status.In != shared.ParamInQuery || status.WireName != "status" || status.TypeExpr != "OrderStatus" || !status.Optional || status.EnumRef != "OrderStatus" {
		t.Fatalf("status param = %#v", status)
	}
	limit := paramByName(t, findAll, "limit")
	if limit.In != shared.ParamInQuery || limit.TypeExpr != "number" || !limit.Optional || limit.EnumRef != "" {
		t.Fatalf("findAll limit param = %#v", limit)
	}

	if findAllV2.DescriptionSource != shared.DescriptionJSDoc || findAllV2.Summary != "List orders using the v2 response shape." || findAllV2.Description != "List orders using the v2 response shape." {
		t.Fatalf("findAllV2 description = %#v", findAllV2)
	}
	if len(findAllV2.Params) != 1 || findAllV2.Params[0].Name != "limit" || findAllV2.Params[0].TypeExpr != "number" || !findAllV2.Params[0].Optional {
		t.Fatalf("findAllV2 params = %#v", findAllV2.Params)
	}

	if findOne.DescriptionSource != shared.DescriptionJSDoc || findOne.Description != "Fetch a single order by its identifier." || findOne.Summary != "Fetch a single order by its identifier." {
		t.Fatalf("findOne description = %#v", findOne)
	}
	orderID := paramByName(t, findOne, "orderId")
	if orderID.In != shared.ParamInPath || orderID.WireName != "orderId" || orderID.TypeExpr != "string" || orderID.Optional {
		t.Fatalf("orderId param = %#v", orderID)
	}

	if create.DescriptionSource != shared.DescriptionSpec || create.Summary != "Create order" || create.Description != "Creates a new order for the authenticated user." {
		t.Fatalf("create description = %#v", create)
	}
	createBody := paramByName(t, create, "dto")
	if createBody.In != shared.ParamInBody || createBody.WireName != "" || createBody.TypeExpr != "CreateOrderDto" {
		t.Fatalf("create body param = %#v", createBody)
	}

	if remove.DescriptionSource != shared.DescriptionSynthesized || remove.Summary != "DELETE /api/v1/orders/{orderId}" || !strings.Contains(remove.Description, "OrdersController.remove") {
		t.Fatalf("remove description = %#v", remove)
	}
}

func TestScanControllersEdgeCases(t *testing.T) {
	info, eps := scanNestFixture(t, "04-edge-cases")
	if info.GlobalPrefix != "" {
		t.Fatalf("comment-based global prefix must be ignored: %q", info.GlobalPrefix)
	}
	if len(eps) != 5 {
		t.Fatalf("endpoint count = %d, want 5: %#v", len(eps), eps)
	}
	groups := map[string]int{}
	for _, ep := range eps {
		groups[ep.Group]++
		if strings.Contains(ep.RelFile, ".spec.") {
			t.Fatalf("spec file endpoint leaked: %s", ep.RelFile)
		}
		if strings.Contains(ep.Path, "fake") || strings.Contains(ep.Path, "ignored-spec") || strings.Contains(ep.Path, "should-not-appear") {
			t.Fatalf("comment/string endpoint leaked: %s %s", ep.MethodName, ep.Path)
		}
	}
	if groups["projects"] != 3 || groups["tasks"] != 2 || len(groups) != 2 {
		t.Fatalf("groups = %#v", groups)
	}

	projects := map[string]string{
		"listProjects":   "GET /projects",
		"searchProjects": "POST /projects/search",
		"getProject":     "GET /projects/{id}",
	}
	for method, want := range projects {
		ep := endpointByMethod(t, eps, method)
		if string(ep.HTTPMethod)+" "+ep.Path != want {
			t.Fatalf("%s route = %q, want %q", method, string(ep.HTTPMethod)+" "+ep.Path, want)
		}
		if ep.ControllerName != "ProjectsController" || ep.Group != "projects" || ep.RelFile != "src/projects/projects.controller.ts" {
			t.Fatalf("%s metadata = %#v", method, ep)
		}
	}
	search := endpointByMethod(t, eps, "searchProjects")
	searchBody := paramByName(t, search, "body")
	if searchBody.In != shared.ParamInBody || searchBody.TypeExpr != "SearchProjectDto" || searchBody.WireName != "" {
		t.Fatalf("search body param = %#v", searchBody)
	}

	tasks := map[string]string{
		"listTasks":  "GET /tasks",
		"createTask": "POST /tasks",
	}
	for method, want := range tasks {
		ep := endpointByMethod(t, eps, method)
		if string(ep.HTTPMethod)+" "+ep.Path != want {
			t.Fatalf("%s route = %q, want %q", method, string(ep.HTTPMethod)+" "+ep.Path, want)
		}
		if ep.ControllerName != "TasksController" || ep.Group != "tasks" || ep.RelFile != "src/tasks/tasks.controller.ts" {
			t.Fatalf("%s metadata = %#v", method, ep)
		}
	}
	priority := paramByName(t, endpointByMethod(t, eps, "listTasks"), "priority")
	if priority.In != shared.ParamInQuery || priority.WireName != "priority" || priority.TypeExpr != "Priority" || !priority.Optional {
		t.Fatalf("priority param = %#v", priority)
	}
	createTask := endpointByMethod(t, eps, "createTask")
	inline := paramByName(t, createTask, "body")
	if inline.In != shared.ParamInBody || inline.WireName != "" || inline.Optional || inline.TypeExpr != "{ title: string; done?: boolean }" {
		t.Fatalf("inline body param = %#v", inline)
	}
}

func TestScanControllersControllerObjectVersionAndPrefixFalse(t *testing.T) {
	root := t.TempDir()
	writeControllerFixture(t, root, "src/users/users.controller.ts", `
import { Controller, Get, Param, Version } from '@nestjs/common';

@Controller({ path: 'users', version: '1' })
export class UsersController {
  @Get()
  list() {}

  @Version('2')
  @Get(':id')
  getById(@Param('id') id: string) {}
}
`)
	info := &ProjectInfo{
		RootDir:      root,
		GlobalPrefix: "api",
		Versioning: VersioningConfig{
			Enabled:        true,
			Type:           "URI",
			Prefix:         "",
			DefaultVersion: "9",
		},
	}
	eps, _, err := ScanControllers(context.Background(), root, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 2 {
		t.Fatalf("endpoints = %#v", eps)
	}
	if eps[0].Path != "/api/1/users" || eps[0].Group != "users" {
		t.Fatalf("controller version path = %q group=%q", eps[0].Path, eps[0].Group)
	}
	if eps[1].Path != "/api/2/users/{id}" {
		t.Fatalf("method version path = %q", eps[1].Path)
	}
}

func TestScanControllersDefaultVersionAndMethodVersionOverride(t *testing.T) {
	root := t.TempDir()
	writeControllerFixture(t, root, "src/items/items.controller.ts", `
import { Controller, Get, Version } from '@nestjs/common';

@Controller('items')
export class ItemsController {
  @Get()
  list() {}

  @Version('4')
  @Get('new')
  latest() {}
}
`)
	info := &ProjectInfo{
		GlobalPrefix: "api",
		Versioning: VersioningConfig{
			Enabled:        true,
			Type:           "URI",
			Prefix:         "v",
			DefaultVersion: "3",
		},
	}
	eps, _, err := ScanControllers(context.Background(), root, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 2 {
		t.Fatalf("endpoints = %#v", eps)
	}
	if eps[0].Path != "/api/v3/items" {
		t.Fatalf("default version path = %q", eps[0].Path)
	}
	if eps[1].Path != "/api/v4/items/new" {
		t.Fatalf("method version override path = %q", eps[1].Path)
	}
}

func TestScanControllersArrayControllerRegexParamAndGuardAuth(t *testing.T) {
	root := t.TempDir()
	writeControllerFixture(t, root, "src/users/users.controller.ts", `
import { Controller, Get, Param, UseGuards } from '@nestjs/common';
import { AuthGuard } from '@nestjs/passport';

@Controller(['users', 'alt'])
export class UsersController {
  @Get(':id(\d+)')
  @UseGuards(AuthGuard('jwt'))
  getById(@Param('id') id: string) {}
}
`)
	info := &ProjectInfo{
		Versioning: VersioningConfig{
			Enabled:        true,
			Type:           "URI",
			Prefix:         "v",
			DefaultVersion: "1",
		},
	}
	eps, _, err := ScanControllers(context.Background(), root, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 {
		t.Fatalf("endpoints = %#v", eps)
	}
	ep := eps[0]
	if ep.Path != "/v1/users/{id}" || ep.Group != "users" {
		t.Fatalf("path/group = %q/%q", ep.Path, ep.Group)
	}
	if !ep.RequiresBearerAuth {
		t.Fatal("method-level UseGuards(AuthGuard('jwt')) should require bearer auth")
	}
	id := paramByName(t, ep, "id")
	if id.In != shared.ParamInPath || id.WireName != "id" || id.Optional {
		t.Fatalf("id param = %#v", id)
	}
}

func TestScanControllersHeaderVersioningAndNilInfo(t *testing.T) {
	root := t.TempDir()
	writeControllerFixture(t, root, "src/things/things.controller.ts", `
import { Controller, Get } from '@nestjs/common';

@Controller('things')
export class ThingsController {
  @Get()
  list() {}
}
`)
	info := &ProjectInfo{
		GlobalPrefix: "api",
		Versioning: VersioningConfig{
			Enabled:        true,
			Type:           "HEADER",
			Prefix:         "v",
			DefaultVersion: "1",
		},
	}
	eps, _, err := ScanControllers(context.Background(), root, info)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].Path != "/api/things" {
		t.Fatalf("HEADER versioning should not add a path segment: %#v", eps)
	}
	eps, _, err = ScanControllers(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].Path != "/things" {
		t.Fatalf("nil info path = %#v", eps)
	}
}

func TestScanControllersSkipsDependenciesAndTestFiles(t *testing.T) {
	root := t.TempDir()
	ctrl := `
import { Controller, Get } from '@nestjs/common';

@Controller('real')
export class RealController {
  @Get()
  list() {}
}
`
	writeControllerFixture(t, root, "src/real/real.controller.ts", ctrl)
	writeControllerFixture(t, root, "src/real/real.controller.spec.ts", ctrl)
	writeControllerFixture(t, root, "src/real/real.controller.test.ts", ctrl)
	writeControllerFixture(t, root, "src/real/real.controller.d.ts", ctrl)
	writeControllerFixture(t, root, "node_modules/pkg/x.controller.ts", ctrl)
	writeControllerFixture(t, root, "dist/x.controller.ts", ctrl)
	writeControllerFixture(t, root, "build/x.controller.ts", ctrl)
	writeControllerFixture(t, root, "coverage/x.controller.ts", ctrl)
	eps, _, err := ScanControllers(context.Background(), root, &ProjectInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if len(eps) != 1 || eps[0].RelFile != "src/real/real.controller.ts" {
		t.Fatalf("endpoints = %#v", eps)
	}
}

func TestScanControllersContextCancellation(t *testing.T) {
	root := t.TempDir()
	writeControllerFixture(t, root, "src/x/x.controller.ts", `
import { Controller, Get } from '@nestjs/common';
@Controller('x')
export class XController { @Get() list() {} }
`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := ScanControllers(ctx, root, nil)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func writeControllerFixture(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
