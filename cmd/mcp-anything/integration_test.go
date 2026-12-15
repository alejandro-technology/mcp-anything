package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TestIntegration_Offline_GenerateVerifyAndToolsCall ejecuta el pipeline E2E
// completo en modo offline:
//  1. Auto-discovery `--http` contra un httptest.Server (Petstore v3)
//  2. Generación del servidor MCP TypeScript Clean Architecture (--transport both)
//  3. Verificación con `mcp-anything verify` (tsc --noEmit, build, handshakes stdio y Streamable HTTP)
//  4. Llamadas reales `tools/call` por stdio y Streamable HTTP (GET query, GET path,
//     POST body, auth header vía env var, y manejo de 404 como isError: true).
func TestIntegration_Offline_GenerateVerifyAndToolsCall(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	petstoreSpec, err := os.ReadFile(filepath.Join("..", "..", "testdata", "openapi", "petstore-v3.json"))
	if err != nil {
		t.Fatalf("read petstore-v3.json: %v", err)
	}

	var (
		mu          sync.Mutex
		lastAuthKey string
		lastPost    map[string]any
	)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/openapi.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(petstoreSpec)

		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/pet/findByStatus":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 42, "name": "Doggie", "status": r.URL.Query().Get("status")},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/pet/42":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 42, "name": "Doggie", "status": "available"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/pet/404":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Pet not found"}`))

		case r.Method == http.MethodPost && r.URL.Path == "/api/v3/pet":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastPost = body
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(body)

		case r.Method == http.MethodGet && r.URL.Path == "/api/v3/store/inventory":
			mu.Lock()
			lastAuthKey = r.Header.Get("api_key")
			mu.Unlock()
			if r.Header.Get("api_key") != "secret-test-key" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"missing api_key"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":7,"sold":2}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	app := newDefaultApp()
	outDir := filepath.Join(t.TempDir(), "petstore-generated-mcp")

	// 1. generate --http <mock>/api/v3 --base-url <mock>/api/v3 --json
	var genOut, genErr bytes.Buffer
	code := run(context.Background(), app, []string{
		"generate",
		"--http", apiSrv.URL + "/api/v3",
		"--base-url", apiSrv.URL + "/api/v3",
		"--out", outDir,
		"--transport", "both",
		"--json",
	}, &genOut, &genErr)
	if code != exitOK {
		t.Fatalf("generate failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
	}

	var genRes generateJSON
	if err := json.Unmarshal(genOut.Bytes(), &genRes); err != nil {
		t.Fatalf("decode generate json: %v (%s)", err, genOut.String())
	}
	if !genRes.OK || genRes.ToolCount < 5 || len(genRes.Groups) < 3 {
		t.Fatalf("unexpected generate result: %+v", genRes)
	}

	// Reutilizar node_modules de la plantilla de referencia para mantener el test 100% offline y rápido.
	linkOrInstallNodeModules(t, outDir)

	// 2. verify <outDir> --skip-install --json (ejecuta tsc --noEmit, build y handshakes stdio + Streamable HTTP)
	var verOut, verErr bytes.Buffer
	code = run(context.Background(), app, []string{
		"verify", outDir, "--skip-install", "--base-url", apiSrv.URL + "/api/v3", "--json",
	}, &verOut, &verErr)
	if code != exitOK {
		t.Fatalf("verify failed (code=%d): stdout=%s stderr=%s", code, verOut.String(), verErr.String())
	}

	var verRes verifyJSON
	if err := json.Unmarshal(verOut.Bytes(), &verRes); err != nil {
		t.Fatalf("decode verify json: %v (%s)", err, verOut.String())
	}
	if !verRes.OK || !verRes.Report.Passed || len(verRes.Report.Handshakes) != 2 {
		t.Fatalf("expected build + 2 handshakes to pass, got %+v", verRes)
	}
	for _, h := range verRes.Report.Handshakes {
		if h.ServerInfo.Name == "" || h.Instructions == "" || len(h.Tools) != genRes.ToolCount {
			t.Fatalf("invalid handshake %s: %+v", h.Transport, h)
		}
	}

	// Extraer el envVar exacto generado para api_key desde el IR persistido.
	irBytes, err := os.ReadFile(filepath.Join(outDir, "mcp-anything.ir.json"))
	if err != nil {
		t.Fatalf("read saved ir: %v", err)
	}
	savedIR, _, err := shared.Unmarshal(irBytes)
	if err != nil {
		t.Fatalf("unmarshal saved ir: %v", err)
	}
	apiKeyEnvVar := ""
	for _, a := range savedIR.Auth {
		if a.ID == "api_key" {
			apiKeyEnvVar = a.EnvVar
		}
	}
	if apiKeyEnvVar == "" {
		t.Fatalf("expected api_key auth scheme in IR, got %+v", savedIR.Auth)
	}
	extraEnv := []string{
		"API_BASE_URL=" + apiSrv.URL + "/api/v3",
		apiKeyEnvVar + "=secret-test-key",
	}

	// 3. Real tools/call sobre stdio
	t.Run("stdio tools/call", func(t *testing.T) {
		runToolsCallStdio(t, outDir, extraEnv)
	})

	// 4. Real tools/call sobre Streamable HTTP
	t.Run("streamable http tools/call", func(t *testing.T) {
		runToolsCallHTTP(t, outDir, extraEnv)
	})

	mu.Lock()
	defer mu.Unlock()
	if lastAuthKey != "secret-test-key" {
		t.Fatalf("expected api_key header secret-test-key, got %q", lastAuthKey)
	}
	if lastPost == nil || lastPost["name"] != "Rex" {
		t.Fatalf("expected POST /pet body with name=Rex, got %+v", lastPost)
	}
}

// TestIntegration_Offline_AllSnapshots valida generación + typecheck + verify
// sobre los demás snapshots offline (Swagger 2.0, FakeRESTApi Swagger UI HTML,
// Spaceflight News v4 YAML en /schema/ y JSONPlaceholder --spec YAML).
func TestIntegration_Offline_AllSnapshots(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	openapiDir := filepath.Join("..", "..", "testdata", "openapi")
	readFixture := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(openapiDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return b
	}

	petstoreV2 := readFixture("petstore-v2.json")
	fakerest := readFixture("fakerestapi-v1.json")
	spaceflight := readFixture("spaceflight-v4.yaml")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/swagger.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(petstoreV2)
		case "/fakerest/index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><script>SwaggerUIBundle({ url: "/swagger/v1/swagger.json" })</script></html>`))
		case "/swagger/v1/swagger.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(fakerest)
		case "/v4/schema/":
			w.Header().Set("Content-Type", "application/yaml")
			_, _ = w.Write(spaceflight)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cases := []struct {
		name string
		args []string
	}{
		{
			name: "petstore-v2-swagger20",
			args: []string{"generate", "--http", srv.URL + "/v2", "--transport", "stdio"},
		},
		{
			name: "fakerestapi-swagger-ui-html",
			args: []string{"generate", "--http", srv.URL + "/fakerest/index.html", "--transport", "http"},
		},
		{
			name: "spaceflight-v4-yaml-schema",
			args: []string{"generate", "--http", srv.URL + "/v4", "--transport", "both"},
		},
		{
			name: "jsonplaceholder-spec-yaml",
			args: []string{"generate", "--spec", filepath.Join(openapiDir, "jsonplaceholder.openapi.yaml"), "--transport", "both"},
		},
	}

	app := newDefaultApp()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), tc.name)
			args := append(append([]string{}, tc.args...), "--out", outDir, "--json")

			var genOut, genErr bytes.Buffer
			if code := run(context.Background(), app, args, &genOut, &genErr); code != exitOK {
				t.Fatalf("generate failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
			}

			linkOrInstallNodeModules(t, outDir)

			var verOut, verErr bytes.Buffer
			if code := run(context.Background(), app, []string{"verify", outDir, "--skip-install", "--json"}, &verOut, &verErr); code != exitOK {
				t.Fatalf("verify failed (code=%d): stdout=%s stderr=%s", code, verOut.String(), verErr.String())
			}
		})
	}
}

// TestIntegration_Offline_NegativeNoOpenAPI verifica fallo rápido y limpio en
// APIs REST sin OpenAPI (equivalentes a JSONPlaceholder y Rick & Morty).
func TestIntegration_Offline_NegativeNoOpenAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"characters":"https://rickandmortyapi.com/api/character"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	app := newDefaultApp()
	for _, target := range []string{srv.URL, srv.URL + "/api"} {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--http", target, "--out", filepath.Join(t.TempDir(), "never"), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("target=%s: code=%d want=%d stdout=%s", target, code, exitDiscovery, out.String())
		}
		var env errorEnvelopeJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("invalid json: %v", err)
		}
		if env.Error == nil || env.Error.Kind != shared.KindSpecNotFound {
			t.Fatalf("expected spec_not_found, got %+v", env)
		}
		if len(env.Error.Diagnostics) == 0 || env.Error.Diagnostics[0].Code != shared.CodeSpecNotDiscovered {
			t.Fatalf("expected SPEC_NOT_DISCOVERED diagnostic, got %+v", env.Error.Diagnostics)
		}
	}
}

func linkOrInstallNodeModules(t *testing.T, outDir string) {
	t.Helper()
	refNodeModules, err := filepath.Abs(filepath.Join("..", "..", "testdata", "reference", "petstore-mini-mcp", "node_modules"))
	if err == nil {
		if st, statErr := os.Stat(refNodeModules); statErr == nil && st.IsDir() {
			if err := os.Symlink(refNodeModules, filepath.Join(outDir, "node_modules")); err == nil {
				return
			}
		}
	}
	cmd := exec.Command("npm", "install", "--no-audit", "--no-fund")
	cmd.Dir = outDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("npm install failed: %v\n%s", err, out)
	}
}

type callToolResp struct {
	Result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func runToolsCallStdio(t *testing.T, projectDir string, extraEnv []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "node", filepath.Join(projectDir, "dist", "index.js"))
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), append([]string{"MCP_TRANSPORT=stdio"}, extraEnv...)...)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start stdio server: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	send := func(v any) {
		b, _ := json.Marshal(v)
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			t.Fatalf("write stdin: %v (stderr=%s)", err, stderr.String())
		}
	}
	readLine := func() []byte {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read stdout: %v (stderr=%s)", err, stderr.String())
		}
		return bytes.TrimSpace(line)
	}

	send(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0.0"},
		},
	})
	_ = readLine()
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	call := func(id int, name string, args map[string]any) callToolResp {
		send(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": args},
		})
		raw := readLine()
		var resp callToolResp
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode tools/call %s: %v (%s)", name, err, raw)
		}
		if resp.Error != nil {
			t.Fatalf("rpc error on %s: %+v", name, resp.Error)
		}
		return resp
	}

	r1 := call(2, "get_pet_by_id", map[string]any{"pet_id": 42})
	if r1.Result.IsError || !strings.Contains(r1.Result.Content[0].Text, "Doggie") {
		t.Fatalf("unexpected get_pet_by_id result: %+v", r1.Result)
	}

	r2 := call(3, "get_pet_by_id", map[string]any{"pet_id": 404})
	if !r2.Result.IsError || !strings.Contains(r2.Result.Content[0].Text, "404") {
		t.Fatalf("expected isError=true for 404, got: %+v", r2.Result)
	}

	r3 := call(4, "get_inventory", map[string]any{})
	if r3.Result.IsError || !strings.Contains(r3.Result.Content[0].Text, "available") {
		t.Fatalf("unexpected get_inventory result: %+v", r3.Result)
	}
}

func runToolsCallHTTP(t *testing.T, projectDir string, extraEnv []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "node", filepath.Join(projectDir, "dist", "index.js"))
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), append([]string{
		"MCP_TRANSPORT=http",
		"MCP_HOST=127.0.0.1",
		"MCP_PORT=0",
	}, extraEnv...)...)

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start http server: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	urlCh := make(chan string, 1)
	urlRe := regexp.MustCompile(`http://[^\s]+/mcp`)
	go func() {
		sc := bufio.NewScanner(stderrPipe)
		for sc.Scan() {
			if m := urlRe.FindString(sc.Text()); m != "" {
				urlCh <- m
				return
			}
		}
	}()

	var mcpURL string
	select {
	case mcpURL = <-urlCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for Streamable HTTP server URL")
	}

	client := &http.Client{Timeout: 10 * time.Second}
	post := func(sessionID string, body any) (*http.Response, []byte) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, mcpURL, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("HTTP POST %s: %v", mcpURL, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, raw
	}

	initResp, _ := post("", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "test", "version": "1.0.0"},
		},
	})
	sessionID := initResp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatalf("missing Mcp-Session-Id header")
	}

	post(sessionID, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	_, rawCall := post(sessionID, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{
			"name": "add_pet",
			"arguments": map[string]any{
				"body": map[string]any{
					"name":      "Rex",
					"photoUrls": []string{"https://example.com/rex.png"},
				},
			},
		},
	})

	payload := extractJSONFromHTTPOrSSE(t, rawCall)
	var callResp callToolResp
	if err := json.Unmarshal(payload, &callResp); err != nil {
		t.Fatalf("decode http tools/call: %v (%s)", err, payload)
	}
	if callResp.Error != nil || callResp.Result.IsError || !strings.Contains(callResp.Result.Content[0].Text, "Rex") {
		t.Fatalf("unexpected HTTP tools/call result: %+v", callResp)
	}
}

func extractJSONFromHTTPOrSSE(t *testing.T, raw []byte) []byte {
	t.Helper()
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		return trimmed
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if strings.HasPrefix(data, "{") {
				return []byte(data)
			}
		}
	}
	t.Fatalf("could not extract JSON-RPC payload from response: %s", fmt.Sprintf("%q", string(raw)))
	return nil
}
