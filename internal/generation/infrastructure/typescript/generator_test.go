package typescript_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	"github.com/alejandro-technology/mcp-anything/internal/generation/infrastructure/typescript"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var updateGolden = flag.Bool("update", false, "regenera testdata/golden/ a partir del generador")

const referenceIR = "../../../../testdata/reference/petstore-mini-mcp/mcp-anything.ir.json"

var allModes = []domain.TransportMode{domain.TransportBoth, domain.TransportStdio, domain.TransportHTTP}

func loadReferenceIR(t *testing.T) *shared.IR {
	t.Helper()
	data, err := os.ReadFile(referenceIR)
	if err != nil {
		t.Fatalf("leer IR de referencia: %v", err)
	}
	ir, _, err := shared.Unmarshal(data)
	if err != nil {
		t.Fatalf("IR de referencia inválido: %v", err)
	}
	return ir
}

func generate(t *testing.T, ir *shared.IR, mode domain.TransportMode, saveIR bool) map[string]string {
	t.Helper()
	files, err := typescript.NewGenerator().Generate(context.Background(), ir, domain.GenerateOptions{
		OutDir:    "out",
		Transport: mode,
		SaveIR:    saveIR,
	})
	if err != nil {
		t.Fatalf("Generate(%s): %v", mode, err)
	}
	out := make(map[string]string, len(files))
	for _, f := range files {
		if _, dup := out[f.Path]; dup {
			t.Fatalf("ruta duplicada %q", f.Path)
		}
		out[f.Path] = string(f.Content)
	}
	return out
}

func sortedPaths(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func requireContains(t *testing.T, file, got string, frags ...string) {
	t.Helper()
	for _, f := range frags {
		if !strings.Contains(got, f) {
			t.Errorf("%s: falta %q", file, f)
		}
	}
}

func requireNotContains(t *testing.T, file, got string, frags ...string) {
	t.Helper()
	for _, f := range frags {
		if strings.Contains(got, f) {
			t.Errorf("%s: no debería contener %q", file, f)
		}
	}
}

// --- golden -----------------------------------------------------------------

func TestGolden_Petstore(t *testing.T) {
	ir := loadReferenceIR(t)
	for _, mode := range allModes {
		t.Run(string(mode), func(t *testing.T) {
			got := generate(t, ir, mode, true)
			dir := filepath.Join("testdata", "golden", string(mode))

			if *updateGolden {
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				for path, content := range got {
					dst := filepath.Join(dir, filepath.FromSlash(path))
					if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}

			golden := map[string]string{}
			err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(dir, p)
				data, err := os.ReadFile(p)
				golden[filepath.ToSlash(rel)] = string(data)
				return err
			})
			if err != nil {
				t.Fatalf("golden %s no existe (ejecuta con -update): %v", dir, err)
			}

			if strings.Join(sortedPaths(got), "\n") != strings.Join(sortedPaths(golden), "\n") {
				t.Fatalf("lista de ficheros distinta del golden\n got: %v\nwant: %v", sortedPaths(got), sortedPaths(golden))
			}
			for path, content := range got {
				if content != golden[path] {
					t.Errorf("%s differs from golden (ejecuta con -update si el cambio es intencional)", path)
				}
			}
		})
	}
}

// --- structural -------------------------------------------------------------

var commonFiles = []string{
	"package.json",
	"tsconfig.json",
	".env.example",
	"README.md",
	"mcp-anything.ir.json",
	"src/index.ts",
	"src/config/composition.ts",
	"src/config/config.ts",
	"src/mcp/instructions.ts",
	"src/mcp/server.factory.ts",
	"src/mcp/tool-result.mapper.ts",
	"src/shared/application/run-use-case.ts",
	"src/shared/domain/http-client.port.ts",
	"src/shared/domain/tool-module.port.ts",
	"src/shared/infrastructure/fetch-http.client.ts",
	"src/modules/pet/domain/pet.schemas.ts",
	"src/modules/pet/domain/pet.repository.port.ts",
	"src/modules/pet/application/pet.use-cases.ts",
	"src/modules/pet/infrastructure/pet.http.repository.ts",
	"src/modules/pet/infrastructure/pet.mcp.tools.ts",
	"src/modules/store/domain/store.schemas.ts",
	"src/modules/store/domain/store.repository.port.ts",
	"src/modules/store/application/store.use-cases.ts",
	"src/modules/store/infrastructure/store.http.repository.ts",
	"src/modules/store/infrastructure/store.mcp.tools.ts",
}

func TestStructure_FileListPerMode(t *testing.T) {
	ir := loadReferenceIR(t)
	stdioFile := "src/mcp/stdio.transport.ts"
	httpFile := "src/mcp/http.transport.ts"

	cases := map[domain.TransportMode][]string{
		domain.TransportBoth:  {stdioFile, httpFile},
		domain.TransportStdio: {stdioFile},
		domain.TransportHTTP:  {httpFile},
	}
	forbidden := map[domain.TransportMode][]string{
		domain.TransportBoth:  {},
		domain.TransportStdio: {httpFile},
		domain.TransportHTTP:  {stdioFile},
	}

	for _, mode := range allModes {
		t.Run(string(mode), func(t *testing.T) {
			got := generate(t, ir, mode, true)
			for _, f := range append(append([]string{}, commonFiles...), cases[mode]...) {
				if _, ok := got[f]; !ok {
					t.Errorf("falta %s", f)
				}
			}
			for _, f := range forbidden[mode] {
				if _, ok := got[f]; ok {
					t.Errorf("no debería generarse %s en modo %s", f, mode)
				}
			}
			if want := len(commonFiles) + len(cases[mode]); len(got) != want {
				t.Errorf("file count = %d, want %d: %v", len(got), want, sortedPaths(got))
			}
		})
	}
}

func TestStructure_SaveIRFlag(t *testing.T) {
	ir := loadReferenceIR(t)
	if _, ok := generate(t, ir, domain.TransportBoth, false)["mcp-anything.ir.json"]; ok {
		t.Errorf("IR copiado aunque SaveIR=false")
	}
	if _, ok := generate(t, ir, domain.TransportBoth, true)["mcp-anything.ir.json"]; !ok {
		t.Errorf("IR no copiado con SaveIR=true")
	}
}

func TestStructure_PackageJSON(t *testing.T) {
	ir := loadReferenceIR(t)
	for _, mode := range allModes {
		t.Run(string(mode), func(t *testing.T) {
			raw := generate(t, ir, mode, false)["package.json"]
			var pkg struct {
				Name    string            `json:"name"`
				Type    string            `json:"type"`
				Engines map[string]string `json:"engines"`
				Scripts map[string]string `json:"scripts"`
				Deps    map[string]string `json:"dependencies"`
				Dev     map[string]string `json:"devDependencies"`
			}
			if err := json.Unmarshal([]byte(raw), &pkg); err != nil {
				t.Fatalf("package.json inválido: %v", err)
			}
			if pkg.Name != "petstore-mini-mcp" || pkg.Type != "module" || pkg.Engines["node"] != ">=20" {
				t.Errorf("metadata incorrecta: %+v", pkg)
			}
			wantScripts := map[string]string{
				"build":       "tsc -p tsconfig.json && tsc-alias -p tsconfig.json",
				"typecheck":   "tsc -p tsconfig.json --noEmit",
				"start":       "node dist/index.js",
				"dev":         "tsx src/index.ts",
				"dev:inspect": "npx -y @modelcontextprotocol/inspector npx tsx src/index.ts",
			}
			for k, v := range wantScripts {
				if pkg.Scripts[k] != v {
					t.Errorf("script %s = %q, want %q", k, pkg.Scripts[k], v)
				}
			}
			_, hasHTTPScript := pkg.Scripts["start:http"]
			if mode == domain.TransportStdio && hasHTTPScript {
				t.Errorf("start:http no debe existir en modo stdio")
			}
			if mode != domain.TransportStdio && pkg.Scripts["start:http"] != "MCP_TRANSPORT=http node dist/index.js" {
				t.Errorf("start:http = %q", pkg.Scripts["start:http"])
			}
			if pkg.Deps["zod"] != "^4.6.7" || pkg.Deps["@modelcontextprotocol/sdk"] == "" {
				t.Errorf("dependencies = %v", pkg.Deps)
			}
			if pkg.Dev["typescript"] == "" || pkg.Dev["tsc-alias"] == "" || pkg.Dev["tsx"] == "" || pkg.Dev["@types/node"] == "" {
				t.Errorf("devDependencies = %v", pkg.Dev)
			}
		})
	}
}

func TestStructure_TSConfigStrictNoDOM(t *testing.T) {
	got := generate(t, loadReferenceIR(t), domain.TransportBoth, false)["tsconfig.json"]
	var cfg struct {
		CompilerOptions struct {
			Lib    []string            `json:"lib"`
			Types  []string            `json:"types"`
			Paths  map[string][]string `json:"paths"`
			Strict bool                `json:"strict"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal([]byte(got), &cfg); err != nil {
		t.Fatalf("tsconfig inválido: %v", err)
	}
	if !cfg.CompilerOptions.Strict {
		t.Errorf("strict debe ser true")
	}
	if len(cfg.CompilerOptions.Lib) != 1 || cfg.CompilerOptions.Lib[0] != "ES2023" {
		t.Errorf("lib = %v, want [ES2023] (sin DOM)", cfg.CompilerOptions.Lib)
	}
	if len(cfg.CompilerOptions.Types) != 1 || cfg.CompilerOptions.Types[0] != "node" {
		t.Errorf("types = %v, want [node]", cfg.CompilerOptions.Types)
	}
	if alias := cfg.CompilerOptions.Paths["@/*"]; len(alias) != 1 || alias[0] != "./src/*" {
		t.Errorf("paths[@/*] = %v, want [./src/*]", alias)
	}
	if alias := cfg.CompilerOptions.Paths["@config/*"]; len(alias) != 1 || alias[0] != "./src/config/*" {
		t.Errorf("paths[@config/*] = %v, want [./src/config/*]", alias)
	}
	if alias := cfg.CompilerOptions.Paths["@mcp/*"]; len(alias) != 1 || alias[0] != "./src/mcp/*" {
		t.Errorf("paths[@mcp/*] = %v, want [./src/mcp/*]", alias)
	}
	if alias := cfg.CompilerOptions.Paths["@shared/*"]; len(alias) != 1 || alias[0] != "./src/shared/*" {
		t.Errorf("paths[@shared/*] = %v, want [./src/shared/*]", alias)
	}
}

func TestStructure_NoBodyInitAnywhere(t *testing.T) {
	for _, mode := range allModes {
		for path, content := range generate(t, loadReferenceIR(t), mode, true) {
			if strings.Contains(content, "BodyInit") {
				t.Errorf("%s (%s) contiene BodyInit", path, mode)
			}
		}
	}
}

var importLine = regexp.MustCompile(`(?m)^import .*$|^} from .*$`)

// Clean Architecture: application/ no depende de fetch ni del SDK MCP.
func TestStructure_ApplicationBoundary(t *testing.T) {
	for _, mode := range allModes {
		for path, content := range generate(t, loadReferenceIR(t), mode, false) {
			if !strings.Contains(path, "/application/") {
				continue
			}
			for _, line := range importLine.FindAllString(content, -1) {
				if strings.Contains(line, "@modelcontextprotocol") || strings.Contains(line, "fetch") {
					t.Errorf("%s importa infraestructura: %s", path, line)
				}
			}
			if regexp.MustCompile(`\bfetch\(`).MatchString(content) {
				t.Errorf("%s llama a fetch()", path)
			}
		}
	}
}

// El SDK MCP solo se importa desde adaptadores de infraestructura (no desde dominio ni aplicación).
func TestStructure_InfrastructureSDKOnlyInMCPAdapters(t *testing.T) {
	for path, content := range generate(t, loadReferenceIR(t), domain.TransportBoth, false) {
		if !strings.HasSuffix(path, ".ts") {
			continue
		}
		for _, line := range importLine.FindAllString(content, -1) {
			if !strings.Contains(line, "@modelcontextprotocol/sdk") {
				continue
			}
			if !strings.HasPrefix(path, "src/mcp/") && !strings.Contains(path, "/infrastructure/") {
				t.Errorf("%s importa el SDK MCP fuera de src/mcp o la infraestructura: %s", path, line)
			}
		}
	}
}

func TestStructure_InstructionsAndServerFactory(t *testing.T) {
	files := generate(t, loadReferenceIR(t), domain.TransportBoth, false)
	requireContains(t, "instructions.ts", files["src/mcp/instructions.ts"],
		"export const SERVER_INSTRUCTIONS", "find_pets_by_status", "delete_pet", "].join('\\n');")
	requireContains(t, "server.factory.ts", files["src/mcp/server.factory.ts"],
		"export function createMcpServer", "name: 'petstore-mini-mcp'",
		"title: 'Petstore Mini MCP'", "websiteUrl: 'https://swagger.io'",
		"instructions: SERVER_INSTRUCTIONS", "mod.register(server)")
}

func TestStructure_IndexWiring(t *testing.T) {
	ir := loadReferenceIR(t)

	bothFiles := generate(t, ir, domain.TransportBoth, false)
	both := bothFiles["src/index.ts"]
	requireContains(t, "index.ts(both)", both,
		"import { createApp } from '@config/composition.js';",
		"import { loadConfig } from '@config/config.js';",
		"import { startHttpServer } from '@mcp/http.transport.js';",
		"import { startStdioServer } from '@mcp/stdio.transport.js';",
		"const { buildServer } = createApp(config);",
		"if (config.mcpTransport === 'http')", "await startStdioServer(buildServer);")
	requireNotContains(t, "index.ts(both)", both, "PetMcpTools", "FetchHttpClient", "AUTH_SCHEMES")

	composition := bothFiles["src/config/composition.ts"]
	requireContains(t, "composition.ts(both)", composition,
		"export function createApp(config: AppConfig)",
		"const modules = [petModule, storeModule] as const;",
		"PetMcpTools(new PetUseCases(new PetHttpRepository(httpClient)))",
		"id: 'api_key',", "type: 'apiKey',", "in: 'header',", "paramName: 'api_key',", "envVar: 'PETSTORE_API_KEY',")

	stdio := generate(t, ir, domain.TransportStdio, false)["src/index.ts"]
	requireContains(t, "index.ts(stdio)", stdio, "import { startStdioServer }", "await startStdioServer(buildServer);")
	requireNotContains(t, "index.ts(stdio)", stdio, "startHttpServer", "mcpTransport")

	httpOnly := generate(t, ir, domain.TransportHTTP, false)["src/index.ts"]
	requireContains(t, "index.ts(http)", httpOnly, "await startHttpServer(buildServer, {", "process.once('SIGTERM', shutdown);")
	requireNotContains(t, "index.ts(http)", httpOnly, "startStdioServer", "config.mcpTransport")
}

func TestStructure_ConfigPerMode(t *testing.T) {
	ir := loadReferenceIR(t)
	both := generate(t, ir, domain.TransportBoth, false)["src/config/config.ts"]
	requireContains(t, "config(both)", both, "MCP_TRANSPORT: z.enum(['stdio', 'http'])", "MCP_PORT", "PETSTORE_API_KEY: z.string().optional()")

	stdio := generate(t, ir, domain.TransportStdio, false)["src/config/config.ts"]
	requireNotContains(t, "config(stdio)", stdio, "MCP_TRANSPORT", "MCP_PORT", "mcpHost")
	requireContains(t, "config(stdio)", stdio, "PETSTORE_API_KEY: z.string().optional()")

	httpOnly := generate(t, ir, domain.TransportHTTP, false)["src/config/config.ts"]
	requireNotContains(t, "config(http)", httpOnly, "MCP_TRANSPORT")
	requireContains(t, "config(http)", httpOnly, "MCP_PORT", "mcpPort: parsed.MCP_PORT")
}

func TestStructure_ModuleContent(t *testing.T) {
	files := generate(t, loadReferenceIR(t), domain.TransportBoth, false)

	requireContains(t, "pet.schemas.ts", files["src/modules/pet/domain/pet.schemas.ts"],
		"export const findPetsByStatusSchema = z.object({",
		"z.enum(['available', 'pending', 'sold']).default('available').optional()",
		"pet_id: z.number().int().min(1).describe('ID of pet to return')",
		"export type AddPetInput = z.infer<typeof addPetSchema>;")

	requireContains(t, "store.schemas.ts", files["src/modules/store/domain/store.schemas.ts"],
		"export const getInventorySchema = z.object({});")

	requireContains(t, "store.http.repository.ts", files["src/modules/store/infrastructure/store.http.repository.ts"],
		"async getInventory(_input: GetInventoryInput)", "auth: ['api_key'],")

	requireContains(t, "pet.http.repository.ts", files["src/modules/pet/infrastructure/pet.http.repository.ts"],
		"path: `/pet/${encodeURIComponent(String(input.pet_id))}`,",
		"query: { status: input.status },",
		"headers: { api_key: input.api_key },",
		"body: input.body,")

	requireContains(t, "pet.mcp.tools.ts", files["src/modules/pet/infrastructure/pet.mcp.tools.ts"],
		"import { toCallToolResult } from '@mcp/tool-result.mapper.js';",
		"readonly group = 'pet';",
		"server.registerTool(\n      'delete_pet',",
		"destructiveHint: true,",
		"await this.useCases.deletePet(args)")
	requireNotContains(t, "pet.mcp.tools.ts", files["src/modules/pet/infrastructure/pet.mcp.tools.ts"],
		"function toCallToolResult")
	requireContains(t, "tool-result.mapper.ts", files["src/mcp/tool-result.mapper.ts"],
		"export function toCallToolResult(output: ToolOutput): CallToolResult")
}

func TestStructure_EnvExampleListsAuth(t *testing.T) {
	env := generate(t, loadReferenceIR(t), domain.TransportBoth, false)[".env.example"]
	requireContains(t, ".env.example", env,
		"API_BASE_URL=https://petstore3.swagger.io/api/v3",
		"MCP_TRANSPORT=stdio",
		"# api_key (apiKey en header \"api_key\") — usado por: get_inventory",
		"PETSTORE_API_KEY=")
}

func TestDeterminism_ByteForByte(t *testing.T) {
	ir := loadReferenceIR(t)
	for _, mode := range allModes {
		a := generate(t, ir, mode, true)
		b := generate(t, ir, mode, true)
		if len(a) != len(b) {
			t.Fatalf("%s: distinto número de ficheros", mode)
		}
		for path, content := range a {
			if b[path] != content {
				t.Errorf("%s: %s no es determinista", mode, path)
			}
		}
	}
}

func TestEveryFileEndsWithSingleNewline(t *testing.T) {
	for _, mode := range allModes {
		for path, content := range generate(t, loadReferenceIR(t), mode, true) {
			if !strings.HasSuffix(content, "\n") || strings.HasSuffix(content, "\n\n") || strings.HasPrefix(content, "\n") {
				t.Errorf("%s (%s): final de línea incorrecto", path, mode)
			}
		}
	}
}

func TestGenerate_RejectsInvalidInputs(t *testing.T) {
	gen := typescript.NewGenerator()
	ir := loadReferenceIR(t)

	if _, err := gen.Generate(context.Background(), ir, domain.GenerateOptions{Transport: domain.TransportBoth}); shared.KindOf(err) != shared.KindInvalidInput {
		t.Errorf("empty OutDir: kind = %q", shared.KindOf(err))
	}
	if _, err := gen.Generate(context.Background(), ir, domain.GenerateOptions{OutDir: "o", Transport: "bogus"}); shared.KindOf(err) != shared.KindInvalidInput {
		t.Errorf("bad transport: kind = %q", shared.KindOf(err))
	}
	if _, err := gen.Generate(context.Background(), nil, domain.GenerateOptions{OutDir: "o", Transport: domain.TransportBoth}); shared.KindOf(err) != shared.KindInvalidIR {
		t.Errorf("nil IR: kind = %q", shared.KindOf(err))
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := gen.Generate(ctx, ir, domain.GenerateOptions{OutDir: "o", Transport: domain.TransportBoth}); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("cancelled: kind = %q", shared.KindOf(err))
	}
}

// --- edge cases with synthetic IR -------------------------------------------

func timeRef() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

func synthIR(tools []shared.ToolSpec, auth []shared.AuthScheme) *shared.IR {
	ir := shared.New(
		shared.SourceInfo{Type: shared.SourceHTTPOpenAPI, Location: "https://example.com/openapi.json", SpecFormat: shared.SpecOpenAPI31},
		shared.APIInfo{
			Name: "edge-mcp", Title: "Edge MCP", Version: "2.0.0", BaseURL: "https://example.com/api",
			Description: "edge", Instructions: "line one\nline two", InstructionsSource: shared.InstructionsCurated,
		},
		timeRef(),
	)
	ir.Auth = auth
	ir.Tools = tools
	return ir
}

func baseTool(name, group, method, path string) shared.ToolSpec {
	return shared.ToolSpec{
		Name:              name,
		Group:             group,
		Summary:           "Summary of " + name,
		Description:       "Desc of " + name,
		DescriptionSource: shared.DescriptionCurated,
		HTTP:              shared.HTTPBinding{Method: shared.HTTPMethod(method), Path: path, Accept: "application/json"},
		InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
		ParamBindings:     []shared.ParamBinding{},
		AuthIDs:           []string{},
		Annotations:       shared.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: true},
	}
}

func edgeIR(t *testing.T) *shared.IR {
	t.Helper()

	// "delete" es palabra reservada en JS: válida como método de clase y sufijada en schemas/tipos.
	del := baseTool("delete", "class", "DELETE", "/ctor")

	profile := baseTool("get_user_profile", "user-profile", "GET", "/users\\x/{user-id}/profile/{ref}")
	profile.InputSchema = shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"user_id": {Type: shared.TypeInteger, Minimum: shared.Ptr(1.0)},
			"ref":     {Type: shared.TypeString, Description: "it's a ref"},
			"x-key":   {Type: shared.TypeString},
		},
		Required: []string{"user_id", "ref"},
	}
	profile.ParamBindings = []shared.ParamBinding{
		{ArgName: "user_id", In: shared.ParamInPath, WireName: "user-id"},
		{ArgName: "ref", In: shared.ParamInPath, WireName: "ref"},
		{ArgName: "x-key", In: shared.ParamInQuery, WireName: "filter[name]"},
	}

	upload := baseTool("upload_payload", "user-profile", "POST", "/upload")
	upload.HTTP.ContentType = shared.ContentTypeJSON
	upload.InputSchema = shared.SchemaNode{
		Type: shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{
			"payload-data": {Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{"id": {Type: shared.TypeInteger}}, Required: []string{"id"}},
		},
		Required: []string{"payload-data"},
	}
	upload.ParamBindings = []shared.ParamBinding{{ArgName: "payload-data", In: shared.ParamInBody}}
	upload.AuthIDs = []string{"api_key"}

	ping := baseTool("ping", "health", "GET", "/ping")

	auth := []shared.AuthScheme{
		{ID: "api_key", Type: shared.AuthAPIKey, In: shared.AuthInHeader, ParamName: "X-Api-Key", EnvVar: "API_KEY_ONE"},
		{ID: "token", Type: shared.AuthBearer, EnvVar: "MY_TOKEN"},
		{ID: "basic", Type: shared.AuthBasic, EnvVar: "MY_TOKEN"},
	}
	return synthIR([]shared.ToolSpec{del, profile, upload, ping}, auth)
}

func TestEdgeCases_SyntheticIR(t *testing.T) {
	ir := edgeIR(t)
	files := generate(t, ir, domain.TransportBoth, false)

	// Grupos con palabra reservada y con guion: nombres de carpeta y de clase seguros.
	requireContains(t, "composition.ts", files["src/config/composition.ts"],
		"import { ClassUseCases } from '@/modules/class/application/class.use-cases.js';",
		"const classModule = new ClassMcpTools(",
		"const userProfileModule = new UserProfileMcpTools(",
		"const healthModule = new HealthMcpTools(",
		"const modules = [classModule, userProfileModule, healthModule] as const;")

	requireContains(t, "class.use-cases.ts", files["src/modules/class/application/class.use-cases.ts"],
		"delete(input: DeleteInput): Promise<ToolOutput>",
		"this.repository.delete(input)")
	requireContains(t, "class.schemas.ts", files["src/modules/class/domain/class.schemas.ts"],
		"export const deleteSchema = z.object({});")

	profileRepo := files["src/modules/user-profile/infrastructure/user-profile.http.repository.ts"]
	requireContains(t, "user-profile.http.repository.ts", profileRepo,
		"path: `/users\\\\x/${encodeURIComponent(String(input.user_id))}/profile/${encodeURIComponent(String(input.ref))}`,",
		"query: { 'filter[name]': input['x-key'] },",
		"body: input['payload-data'],",
		"auth: ['api_key'],",
		"contentType: 'application/json',")

	schemas := files["src/modules/user-profile/domain/user-profile.schemas.ts"]
	requireContains(t, "user-profile.schemas.ts", schemas,
		"'x-key': z.string().optional(),",
		"ref: z.string().describe('it\\'s a ref'),",
		"user_id: z.number().int().min(1),",
		"'payload-data': z.object({",
		"id: z.number().int(),")

	// Tool sin argumentos: input no usado -> _input, schema z.object({}).
	requireContains(t, "health.http.repository.ts", files["src/modules/health/infrastructure/health.http.repository.ts"],
		"async ping(_input: PingInput): Promise<unknown>")
	requireContains(t, "health.schemas.ts", files["src/modules/health/domain/health.schemas.ts"],
		"export const pingSchema = z.object({});")

	// Auth: dos entradas, MY_TOKEN deduplicada en config y en .env.
	composition := files["src/config/composition.ts"]
	requireContains(t, "composition.ts(auth)", composition, "id: 'token',", "envVar: 'MY_TOKEN',", "id: 'basic',")
	cfg := files["src/config/config.ts"]
	if n := strings.Count(cfg, "MY_TOKEN: z.string().optional()"); n != 1 {
		t.Errorf("MY_TOKEN declarada %d veces, want 1", n)
	}
	requireContains(t, "config.ts(auth)", cfg, "API_KEY_ONE: z.string().optional(),", "API_KEY_ONE: parsed.API_KEY_ONE || undefined,")
	requireContains(t, ".env.example(auth)", files[".env.example"], "# token (bearer) — usado por: ninguna tool", "# basic (basic) — usado por: ninguna tool")
	if n := strings.Count(files[".env.example"], "\nMY_TOKEN=\n"); n != 1 {
		t.Errorf("MY_TOKEN= emitida %d veces en .env.example, want 1", n)
	}

	// Instructions multilínea y metadata desde el IR.
	requireContains(t, "instructions.ts", files["src/mcp/instructions.ts"],
		"  'line one',", "  'line two',", "source: curated")
	requireContains(t, "server.factory.ts", files["src/mcp/server.factory.ts"],
		"name: 'edge-mcp',", "version: '2.0.0',", "title: 'Edge MCP',")
}

func TestEdgeCases_NoWebsiteURLOmitsProperty(t *testing.T) {
	ir := edgeIR(t)
	files := generate(t, ir, domain.TransportStdio, false)
	requireNotContains(t, "server.factory.ts", files["src/mcp/server.factory.ts"], "websiteUrl: '")
}

func TestEdgeCases_EmptyToolsAndAuth(t *testing.T) {
	ir := synthIR(nil, nil)
	ir.Tools = []shared.ToolSpec{}
	for _, mode := range allModes {
		files := generate(t, ir, mode, false)
		for path := range files {
			if strings.HasPrefix(path, "src/modules/") {
				t.Errorf("sin tools no debe generarse %s", path)
			}
		}
		requireContains(t, "composition.ts(empty)", files["src/config/composition.ts"], "const modules = [] as const;", "const AUTH_SCHEMES: readonly AuthSchemeConfig[] = [\n];")
		requireContains(t, "config.ts(empty)", files["src/config/config.ts"], "authEnv: {\n    },")
		requireContains(t, ".env.example(empty)", files[".env.example"], "# Autenticación")
		requireNotContains(t, ".env.example(empty)", files[".env.example"], "usado por")
	}
}

func TestEdgeCases_NoSummaryOmitsTitle(t *testing.T) {
	tool := baseTool("no_title", "misc", "GET", "/x")
	tool.Summary = ""
	files := generate(t, synthIR([]shared.ToolSpec{tool}, nil), domain.TransportBoth, false)
	requireNotContains(t, "misc.mcp.tools.ts", files["src/modules/misc/infrastructure/misc.mcp.tools.ts"], "title:")
	requireContains(t, "misc.mcp.tools.ts", files["src/modules/misc/infrastructure/misc.mcp.tools.ts"], "description: 'Desc of no_title'")
}

func TestEdgeCases_CollisionsAreErrors(t *testing.T) {
	gen := typescript.NewGenerator()
	opts := domain.GenerateOptions{OutDir: "o", Transport: domain.TransportBoth}

	// "constructor" no es registrable en el SDK MCP (colisiona con Object.prototype).
	ir := synthIR([]shared.ToolSpec{baseTool("constructor", "class", "GET", "/c")}, nil)
	if _, err := gen.Generate(context.Background(), ir, opts); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("reserved SDK tool name: kind = %q (err=%v)", shared.KindOf(err), err)
	}

	// Dos grupos que producen la misma clase PascalCase.
	ir = synthIR([]shared.ToolSpec{
		baseTool("a_tool", "user-profile", "GET", "/a"),
		baseTool("b_tool", "user_profile", "GET", "/b"),
	}, nil)
	if _, err := gen.Generate(context.Background(), ir, opts); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("group class collision: kind = %q (err=%v)", shared.KindOf(err), err)
	}

	// Dos tools distintas con el mismo método camelCase.
	ir = synthIR([]shared.ToolSpec{
		baseTool("find__pet", "pets", "GET", "/a"),
		baseTool("find_pet", "pets", "GET", "/b"),
	}, nil)
	if _, err := gen.Generate(context.Background(), ir, opts); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("method collision: kind = %q (err=%v)", shared.KindOf(err), err)
	}

	// Auth que reutiliza una variable de configuración del proyecto.
	ir = synthIR([]shared.ToolSpec{baseTool("ping", "health", "GET", "/ping")},
		[]shared.AuthScheme{{ID: "x", Type: shared.AuthBearer, EnvVar: "MCP_PORT"}})
	if _, err := gen.Generate(context.Background(), ir, opts); shared.KindOf(err) != shared.KindGeneration {
		t.Errorf("reserved env: kind = %q (err=%v)", shared.KindOf(err), err)
	}
}

func TestEdgeCases_ZeroArgToolAndPathOnlyParams(t *testing.T) {
	tool := baseTool("get_item", "items", "GET", "/items/{item_id}")
	tool.InputSchema = shared.SchemaNode{
		Type:       shared.TypeObject,
		Properties: map[string]*shared.SchemaNode{"item_id": {Type: shared.TypeString}},
		Required:   []string{"item_id"},
	}
	tool.ParamBindings = []shared.ParamBinding{{ArgName: "item_id", In: shared.ParamInPath, WireName: "item_id"}}
	files := generate(t, synthIR([]shared.ToolSpec{tool}, nil), domain.TransportStdio, false)
	requireContains(t, "items.http.repository.ts", files["src/modules/items/infrastructure/items.http.repository.ts"],
		"async getItem(input: GetItemInput)",
		"path: `/items/${encodeURIComponent(String(input.item_id))}`,")
	requireNotContains(t, "items.http.repository.ts", files["src/modules/items/infrastructure/items.http.repository.ts"], "headers:", "query:")
}

func TestOutputPaths_AreRelativeAndSlashSeparated(t *testing.T) {
	ir := loadReferenceIR(t)
	files, err := typescript.NewGenerator().Generate(context.Background(), ir, domain.GenerateOptions{OutDir: "o", Transport: domain.TransportBoth})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if filepath.IsAbs(f.Path) || strings.Contains(f.Path, "\\") || strings.Contains(f.Path, "..") {
			t.Errorf("ruta no normalizada: %q", f.Path)
		}
		if f.Mode != 0o644 {
			t.Errorf("%s mode = %v", f.Path, f.Mode)
		}
	}
	// Sanity: el generador no debe producir bytes vacíos.
	for _, f := range files {
		if bytes.Equal(f.Content, nil) || len(f.Content) == 0 {
			t.Errorf("%s vacío", f.Path)
		}
	}
}
