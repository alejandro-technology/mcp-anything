package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	curationapp "github.com/alejandro-technology/mcp-anything/internal/curation/application"
	curationinfra "github.com/alejandro-technology/mcp-anything/internal/curation/infrastructure"
	discoveryapp "github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	discoveryframeworks "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks"
	discoveryhttp "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/http"
	discoveryopenapi "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/openapi"
	gendomain "github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	geninfra "github.com/alejandro-technology/mcp-anything/internal/generation/infrastructure"
	gents "github.com/alejandro-technology/mcp-anything/internal/generation/infrastructure/typescript"
	"github.com/alejandro-technology/mcp-anything/internal/mcpserver"
	verifyapp "github.com/alejandro-technology/mcp-anything/internal/verification/application"
	verifyinfra "github.com/alejandro-technology/mcp-anything/internal/verification/infrastructure"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestServer(t *testing.T) *mcp.Server {
	t.Helper()
	fetcher := discoveryhttp.NewHTTPFetcher(nil)
	parser := discoveryopenapi.NewParser()
	registry := discoveryframeworks.NewRegistry()
	irRepo := curationinfra.NewFSIRRepository()
	curateUC := curationapp.NewCurateIRUseCase()

	return mcpserver.NewServer(mcpserver.Dependencies{
		Version:      "0.2.0-test",
		DiscoverHTTP: discoveryapp.NewDiscoverHTTPUseCase(fetcher, parser),
		ParseSpec:    discoveryapp.NewParseSpecUseCase(fetcher, parser),
		AnalyzeLocal: discoveryapp.NewAnalyzeLocalUseCase(registry),
		CurateIR:     curateUC,
		SyncIR:       curationapp.NewSyncIRUseCase(curateUC),
		LoadIR:       curationapp.NewLoadIRUseCase(irRepo),
		SaveIR:       curationapp.NewSaveIRUseCase(irRepo),
		Generator:    gents.NewGenerator(),
		NewWriter: func(overwrite bool) gendomain.FileWriter {
			return geninfra.NewFSWriter(overwrite)
		},
		VerifyProject: verifyapp.NewVerifyProjectUseCase(
			verifyinfra.NewNodeBuildChecker(),
			verifyinfra.NewStdioHandshakeChecker(),
			verifyinfra.NewHTTPHandshakeChecker(),
		),
	})
}

func connectInMemory(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server.Connect: %v", err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func decodeToolResult(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	if res == nil {
		t.Fatal("nil CallToolResult")
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %+v", res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty Content in CallToolResult")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected *mcp.TextContent, got %T", res.Content[0])
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("unmarshal tool JSON: %v\nraw: %s", err, tc.Text)
	}
	return out
}

func TestMCPServer_InitializeAndListTools(t *testing.T) {
	server := newTestServer(t)
	session := connectInMemory(t, server)

	initRes := session.InitializeResult()
	if initRes == nil {
		t.Fatal("expected non-nil InitializeResult")
	}
	if initRes.ServerInfo.Name != "mcp-anything" {
		t.Errorf("serverInfo.name = %q, want %q", initRes.ServerInfo.Name, "mcp-anything")
	}
	if initRes.ServerInfo.Version != "0.2.0-test" {
		t.Errorf("serverInfo.version = %q, want %q", initRes.ServerInfo.Version, "0.2.0-test")
	}
	if !strings.Contains(initRes.Instructions, "scan_api") || !strings.Contains(initRes.Instructions, "curate_ir") {
		t.Errorf("instructions missing expected workflow guidance: %q", initRes.Instructions)
	}

	toolsRes, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	wantTools := map[string]bool{
		"version":      false,
		"scan_api":     false,
		"inspect_ir":   false,
		"curate_ir":    false,
		"generate_mcp": false,
		"sync_api":     false,
		"verify_mcp":   false,
	}
	for _, tool := range toolsRes.Tools {
		if _, ok := wantTools[tool.Name]; ok {
			wantTools[tool.Name] = true
		}
		if tool.Description == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
		if tool.Annotations == nil {
			t.Errorf("tool %q has nil annotations", tool.Name)
		}
		assertNoNullUnionTypes(t, tool.Name+".inputSchema", tool.InputSchema)
		if tool.OutputSchema != nil {
			assertNoNullUnionTypes(t, tool.Name+".outputSchema", tool.OutputSchema)
		}
	}
	for name, seen := range wantTools {
		if !seen {
			t.Errorf("expected tool %q to be registered", name)
		}
	}
}

func assertNoNullUnionTypes(t *testing.T, label string, schema any) {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("%s: marshal schema: %v", label, err)
	}
	if strings.Contains(string(raw), `"null"`) {
		t.Errorf("%s contains nullable union type in JSON schema: %s", label, string(raw))
	}
}

func TestMCPServer_EndToEndWorkflow(t *testing.T) {
	ctx := context.Background()
	server := newTestServer(t)
	session := connectInMemory(t, server)

	// 1. version
	verRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "version"})
	if err != nil {
		t.Fatalf("call version: %v", err)
	}
	verOut := decodeToolResult(t, verRes)
	if verOut["version"] != "0.2.0-test" || verOut["irVersion"] != "1.0" {
		t.Fatalf("unexpected version output: %+v", verOut)
	}

	// 2. scan_api with missing source -> tool error
	badScan, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "scan_api",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("call scan_api (bad): %v", err)
	}
	if !badScan.IsError {
		t.Fatalf("expected IsError=true when no source is provided")
	}

	// 3. scan_api against frozen Petstore v3 fixture
	tmpDir := t.TempDir()
	specPath := filepath.Join("..", "..", "testdata", "openapi", "petstore-v3.json")
	irPath := filepath.Join(tmpDir, "mcp-anything.ir.json")

	scanRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "scan_api",
		Arguments: map[string]any{
			"spec": specPath,
			"out":  irPath,
		},
	})
	if err != nil {
		t.Fatalf("call scan_api: %v", err)
	}
	scanOut := decodeToolResult(t, scanRes)
	toolCount, _ := scanOut["toolCount"].(float64)
	if toolCount < 1 {
		t.Fatalf("expected toolCount >= 1, got %v", scanOut["toolCount"])
	}

	// 4. inspect_ir
	inspectRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "inspect_ir",
		Arguments: map[string]any{
			"ir_path": irPath,
		},
	})
	if err != nil {
		t.Fatalf("call inspect_ir: %v", err)
	}
	inspectOut := decodeToolResult(t, inspectRes)
	toolsSlice, ok := inspectOut["tools"].([]any)
	if !ok || len(toolsSlice) == 0 {
		t.Fatalf("expected non-empty tools in inspect_ir output: %+v", inspectOut)
	}
	firstTool := toolsSlice[0].(map[string]any)
	firstToolName := firstTool["name"].(string)

	// 5. curate_ir
	curateRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "curate_ir",
		Arguments: map[string]any{
			"ir_path": irPath,
			"api": map[string]any{
				"title":        "Petstore Curated MCP",
				"instructions": "Always inspect pet status before deleting.",
			},
			"tools": []map[string]any{
				{
					"name":        firstToolName,
					"description": "Curated description for " + firstToolName,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("call curate_ir: %v", err)
	}
	curateOut := decodeToolResult(t, curateRes)
	if curateOut["instructionsCurated"] != true {
		t.Fatalf("expected instructionsCurated=true, got %+v", curateOut)
	}

	// 6. sync_api (dry_run) preserves curated descriptions & instructions
	syncRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "sync_api",
		Arguments: map[string]any{
			"ir_path": irPath,
			"spec":    specPath,
			"dry_run": true,
		},
	})
	if err != nil {
		t.Fatalf("call sync_api: %v", err)
	}
	syncOut := decodeToolResult(t, syncRes)
	if syncOut["dryRun"] != true {
		t.Fatalf("expected dryRun=true, got %+v", syncOut)
	}
	diff := syncOut["diff"].(map[string]any)
	if diff["preservedInstructions"] != true {
		t.Fatalf("expected preservedInstructions=true, got %+v", diff)
	}

	// 7. generate_mcp from curated IR
	outDir := filepath.Join(tmpDir, "petstore-mcp")
	genRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "generate_mcp",
		Arguments: map[string]any{
			"from_ir":   irPath,
			"out":       outDir,
			"transport": "both",
		},
	})
	if err != nil {
		t.Fatalf("call generate_mcp: %v", err)
	}
	genOut := decodeToolResult(t, genRes)
	if genOut["outDir"] != outDir {
		t.Fatalf("outDir = %v, want %q", genOut["outDir"], outDir)
	}
	if _, err := os.Stat(filepath.Join(outDir, "package.json")); err != nil {
		t.Fatalf("expected package.json in generated project: %v", err)
	}
	instrBytes, err := os.ReadFile(filepath.Join(outDir, "src", "mcp", "instructions.ts"))
	if err != nil {
		t.Fatalf("expected src/mcp/instructions.ts in generated project: %v", err)
	}
	if !strings.Contains(string(instrBytes), "Always inspect pet status before deleting.") {
		t.Fatalf("expected curated instructions in src/mcp/instructions.ts, got:\n%s", string(instrBytes))
	}
}

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	return rec.Result(), nil
}

func TestMCPServer_StreamableHTTPAndHealth(t *testing.T) {
	ctx := context.Background()
	server := newTestServer(t)

	mux := mcpserver.NewHTTPMux(server, "/mcp", "0.2.0-test")
	httpClient := &http.Client{Transport: handlerRoundTripper{handler: mux}}

	// Check /health endpoint
	resp, err := httpClient.Get("http://localhost/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}
	var health map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatalf("decode /health: %v", err)
	}
	if health["status"] != "ok" || health["transport"] != "streamable-http" || health["version"] != "0.2.0-test" {
		t.Fatalf("unexpected /health payload: %+v", health)
	}

	// Connect official Streamable HTTP MCP client
	client := mcp.NewClient(&mcp.Implementation{Name: "http-test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             "http://localhost/mcp",
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("StreamableClientTransport Connect: %v", err)
	}
	defer session.Close()

	verRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "version"})
	if err != nil {
		t.Fatalf("HTTP call version: %v", err)
	}
	verOut := decodeToolResult(t, verRes)
	if verOut["version"] != "0.2.0-test" {
		t.Fatalf("HTTP version = %v, want 0.2.0-test", verOut["version"])
	}
}
