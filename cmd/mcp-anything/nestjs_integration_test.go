package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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

// TestIntegration_Offline_NestJS_AllFixtures recorre los 4 fixtures de
// testdata/nestjs/ validando scan --local, generate --local, estructura modular
// Clean Architecture y verify (tsc --noEmit, build y handshakes stdio + HTTP).
func TestIntegration_Offline_NestJS_AllFixtures(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	fixtures := []struct {
		name           string
		wantMinTools   int
		wantGroups     []string
		wantWarnings   bool
		wantBearerAuth bool
	}{
		{
			name:         "01-basic-crud",
			wantMinTools: 5,
			wantGroups:   []string{"users"},
		},
		{
			name:         "02-dtos-and-validation",
			wantMinTools: 4,
			wantGroups:   []string{"users"},
		},
		{
			name:           "03-swagger-and-prefix",
			wantMinTools:   5,
			wantGroups:     []string{"orders"},
			wantBearerAuth: true,
		},
		{
			name:         "04-edge-cases",
			wantMinTools: 5,
			wantGroups:   []string{"projects", "tasks"},
			wantWarnings: true,
		},
	}

	app := newDefaultApp()
	nestjsRoot := filepath.Join("..", "..", "testdata", "nestjs")

	for _, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			fixtureDir := filepath.Join(nestjsRoot, tc.name)
			irPath := filepath.Join(t.TempDir(), "mcp-anything.ir.json")

			// 1. scan --local <fixture> --out <irPath> --json
			var scanOut, scanErr bytes.Buffer
			code := run(context.Background(), app, []string{
				"scan", "--local", fixtureDir, "--out", irPath, "--json",
			}, &scanOut, &scanErr)
			if code != exitOK {
				t.Fatalf("scan failed (code=%d): stdout=%s stderr=%s", code, scanOut.String(), scanErr.String())
			}

			var scanRes scanJSON
			if err := json.Unmarshal(scanOut.Bytes(), &scanRes); err != nil {
				t.Fatalf("decode scan json: %v (%s)", err, scanOut.String())
			}
			if !scanRes.OK {
				t.Fatalf("scan ok=false: %+v", scanRes)
			}
			if scanRes.Source.Type != shared.SourceLocalNestJS ||
				scanRes.Source.SpecFormat != shared.SpecNestJSAST ||
				scanRes.Source.Framework != "nestjs" {
				t.Fatalf("unexpected source: %+v", scanRes.Source)
			}
			if scanRes.ToolCount < tc.wantMinTools {
				t.Fatalf("toolCount = %d, want >= %d", scanRes.ToolCount, tc.wantMinTools)
			}
			if tc.wantWarnings && len(scanRes.Warnings) == 0 {
				t.Fatalf("expected warnings for %s, got none", tc.name)
			}

			irBytes, err := os.ReadFile(irPath)
			if err != nil {
				t.Fatalf("read saved ir: %v", err)
			}
			savedIR, _, err := shared.Unmarshal(irBytes)
			if err != nil {
				t.Fatalf("unmarshal saved ir: %v", err)
			}
			if tc.wantBearerAuth && len(savedIR.Auth) == 0 {
				t.Fatalf("expected bearer auth scheme in %s IR", tc.name)
			}

			// 2. generate --local <fixture> --out <outDir> --transport both --json
			outDir := filepath.Join(t.TempDir(), tc.name+"-mcp")
			var genOut, genErr bytes.Buffer
			code = run(context.Background(), app, []string{
				"generate", "--local", fixtureDir, "--out", outDir, "--transport", "both", "--json",
			}, &genOut, &genErr)
			if code != exitOK {
				t.Fatalf("generate failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
			}

			var genRes generateJSON
			if err := json.Unmarshal(genOut.Bytes(), &genRes); err != nil {
				t.Fatalf("decode generate json: %v (%s)", err, genOut.String())
			}
			if !genRes.OK || genRes.ToolCount != scanRes.ToolCount {
				t.Fatalf("unexpected generate result: %+v (scan=%d)", genRes, scanRes.ToolCount)
			}

			// Verificar estructura Clean Architecture modular para cada grupo esperado.
			for _, grp := range tc.wantGroups {
				for _, layer := range []string{"domain", "application", "infrastructure"} {
					layerDir := filepath.Join(outDir, "src", "modules", grp, layer)
					if st, err := os.Stat(layerDir); err != nil || !st.IsDir() {
						t.Fatalf("missing Clean Architecture module layer %s: %v", layerDir, err)
					}
				}
			}

			// 3. verify <outDir> --skip-install --json (tsc --noEmit + tsc + handshakes stdio & HTTP)
			linkOrInstallNodeModules(t, outDir)

			var verOut, verErr bytes.Buffer
			code = run(context.Background(), app, []string{
				"verify", outDir, "--skip-install", "--json",
			}, &verOut, &verErr)
			if code != exitOK {
				t.Fatalf("verify failed (code=%d): stdout=%s stderr=%s", code, verOut.String(), verErr.String())
			}

			var verRes verifyJSON
			if err := json.Unmarshal(verOut.Bytes(), &verRes); err != nil {
				t.Fatalf("decode verify json: %v (%s)", err, verOut.String())
			}
			if !verRes.OK || !verRes.Report.Passed || !verRes.Report.Build.Passed || len(verRes.Report.Handshakes) != 2 {
				t.Fatalf("expected build + 2 handshakes to pass, got %+v", verRes)
			}
			for _, h := range verRes.Report.Handshakes {
				if !h.Passed || h.ServerInfo.Name == "" || h.Instructions == "" || len(h.Tools) != genRes.ToolCount {
					t.Fatalf("invalid handshake %s: %+v", h.Transport, h)
				}
			}
		})
	}
}

// TestIntegration_Offline_NestJS_ToolsCall verifica llamadas reales tools/call
// contra httptest.Server validando params de ruta, query, body JSON,
// globalPrefix, versionado @Version('2') y header Authorization: Bearer.
func TestIntegration_Offline_NestJS_ToolsCall(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	var (
		mu             sync.Mutex
		lastUserCreate map[string]any
		lastAuthHeader string
		lastOrderBody  map[string]any
		hitV2Orders    bool
	)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/users":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"page":   r.URL.Query().Get("page"),
				"limit":  r.URL.Query().Get("limit"),
				"search": r.URL.Query().Get("search"),
			})

		case r.Method == http.MethodGet && r.URL.Path == "/users/usr-42":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "usr-42", "name": "Ada"})

		case r.Method == http.MethodPost && r.URL.Path == "/users":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastUserCreate = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders":
			auth := r.Header.Get("Authorization")
			mu.Lock()
			lastAuthHeader = auth
			mu.Unlock()
			if auth != "Bearer nestjs-secret-jwt" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "v1",
				"status":  r.URL.Query().Get("status"),
				"limit":   r.URL.Query().Get("limit"),
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/v2/orders":
			if r.Header.Get("Authorization") != "Bearer nestjs-secret-jwt" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
				return
			}
			mu.Lock()
			hitV2Orders = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"version": "v2",
				"limit":   r.URL.Query().Get("limit"),
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orders":
			if r.Header.Get("Authorization") != "Bearer nestjs-secret-jwt" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Unauthorized"}`))
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			lastOrderBody = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	app := newDefaultApp()
	nestjsRoot := filepath.Join("..", "..", "testdata", "nestjs")

	// 1. 01-basic-crud -> tools/call vía stdio
	t.Run("basic-crud stdio tools/call", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "basic-crud-mcp")
		var genOut, genErr bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--local", filepath.Join(nestjsRoot, "01-basic-crud"),
			"--base-url", apiSrv.URL, "--out", outDir, "--transport", "both", "--json",
		}, &genOut, &genErr)
		if code != exitOK {
			t.Fatalf("generate failed: stdout=%s stderr=%s", genOut.String(), genErr.String())
		}
		linkOrInstallNodeModules(t, outDir)

		var verOut, verErr bytes.Buffer
		if code := run(context.Background(), app, []string{
			"verify", outDir, "--skip-install", "--base-url", apiSrv.URL, "--json",
		}, &verOut, &verErr); code != exitOK {
			t.Fatalf("verify failed: stdout=%s stderr=%s", verOut.String(), verErr.String())
		}

		resps := runNestJSStdioCalls(t, outDir, []string{"API_BASE_URL=" + apiSrv.URL}, []toolCallSpec{
			{Name: "users_find_all", Args: map[string]any{"page": 2, "limit": 10, "search": "ada"}},
			{Name: "users_find_one", Args: map[string]any{"id": "usr-42"}},
			{Name: "users_create", Args: map[string]any{"body": map[string]any{"name": "Ada", "email": "ada@example.com", "age": 30}}},
		})

		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"ada"`) || !strings.Contains(resps[0].Result.Content[0].Text, `"10"`) {
			t.Fatalf("unexpected users_find_all resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"usr-42"`) {
			t.Fatalf("unexpected users_find_one resp: %+v", resps[1].Result)
		}
		if resps[2].Result.IsError || !strings.Contains(resps[2].Result.Content[0].Text, `"ada@example.com"`) {
			t.Fatalf("unexpected users_create resp: %+v", resps[2].Result)
		}
	})

	// 2. 03-swagger-and-prefix -> tools/call vía Streamable HTTP (globalPrefix + @Version('2') + Bearer auth)
	t.Run("swagger-and-prefix streamable http tools/call", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "orders-swagger-mcp")
		var genOut, genErr bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--local", filepath.Join(nestjsRoot, "03-swagger-and-prefix"),
			"--base-url", apiSrv.URL, "--out", outDir, "--transport", "both", "--json",
		}, &genOut, &genErr)
		if code != exitOK {
			t.Fatalf("generate failed: stdout=%s stderr=%s", genOut.String(), genErr.String())
		}
		linkOrInstallNodeModules(t, outDir)

		var verOut, verErr bytes.Buffer
		if code := run(context.Background(), app, []string{
			"verify", outDir, "--skip-install", "--base-url", apiSrv.URL, "--json",
		}, &verOut, &verErr); code != exitOK {
			t.Fatalf("verify failed: stdout=%s stderr=%s", verOut.String(), verErr.String())
		}

		irBytes, err := os.ReadFile(filepath.Join(outDir, "mcp-anything.ir.json"))
		if err != nil {
			t.Fatalf("read saved ir: %v", err)
		}
		savedIR, _, err := shared.Unmarshal(irBytes)
		if err != nil {
			t.Fatalf("unmarshal saved ir: %v", err)
		}
		if len(savedIR.Auth) != 1 || savedIR.Auth[0].EnvVar == "" {
			t.Fatalf("expected 1 bearer auth scheme with envVar, got %+v", savedIR.Auth)
		}

		extraEnv := []string{
			"API_BASE_URL=" + apiSrv.URL,
			savedIR.Auth[0].EnvVar + "=nestjs-secret-jwt",
		}
		resps := runNestJSHTTPCalls(t, outDir, extraEnv, []toolCallSpec{
			{Name: "orders_find_all", Args: map[string]any{"status": "paid", "limit": 5}},
			{Name: "orders_find_all_v2", Args: map[string]any{"limit": 3}},
			{Name: "orders_create", Args: map[string]any{
				"body": map[string]any{
					"reference": "ORD-2026-0042",
					"productId": "prod_99",
					"quantity":  2,
					"status":    "pending",
				},
			}},
		})

		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"paid"`) {
			t.Fatalf("unexpected orders_find_all resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"v2"`) {
			t.Fatalf("unexpected orders_find_all_v2 resp: %+v", resps[1].Result)
		}
		if resps[2].Result.IsError || !strings.Contains(resps[2].Result.Content[0].Text, `"ORD-2026-0042"`) {
			t.Fatalf("unexpected orders_create resp: %+v", resps[2].Result)
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if lastUserCreate == nil || lastUserCreate["name"] != "Ada" {
		t.Fatalf("expected POST /users body with name=Ada, got %+v", lastUserCreate)
	}
	if lastAuthHeader != "Bearer nestjs-secret-jwt" {
		t.Fatalf("expected Authorization Bearer header, got %q", lastAuthHeader)
	}
	if !hitV2Orders {
		t.Fatalf("expected GET /api/v1/v2/orders to be invoked")
	}
	if lastOrderBody == nil || lastOrderBody["productId"] != "prod_99" {
		t.Fatalf("expected POST /api/v1/orders body with productId=prod_99, got %+v", lastOrderBody)
	}
}

// TestIntegration_Offline_NestJS_NegativeNonNestJSDir verifica exit code 3 y
// kind framework_not_detected cuando --local apunta a un directorio sin NestJS.
func TestIntegration_Offline_NestJS_NegativeNonNestJSDir(t *testing.T) {
	emptyDir := t.TempDir()
	expressDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(expressDir, "package.json"),
		[]byte(`{"name":"plain-express","dependencies":{"express":"^4.19.0"}}`),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	app := newDefaultApp()
	for _, tc := range []struct {
		name string
		args []string
	}{
		{
			name: "scan empty dir",
			args: []string{"scan", "--local", emptyDir, "--out", filepath.Join(t.TempDir(), "ir.json"), "--json"},
		},
		{
			name: "generate plain express dir",
			args: []string{"generate", "--local", expressDir, "--out", filepath.Join(t.TempDir(), "out"), "--json"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := run(context.Background(), app, tc.args, &out, &errBuf)
			if code != exitDiscovery {
				t.Fatalf("exit code = %d, want %d (stdout=%s stderr=%s)", code, exitDiscovery, out.String(), errBuf.String())
			}
			var env errorEnvelopeJSON
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("decode error json: %v (%s)", err, out.String())
			}
			if env.OK || env.ExitCode != exitDiscovery || env.Error == nil || env.Error.Kind != shared.KindFrameworkNotDetected {
				t.Fatalf("expected framework_not_detected envelope, got %+v", env)
			}
		})
	}
}

type toolCallSpec struct {
	Name string
	Args map[string]any
}

func runNestJSStdioCalls(t *testing.T, projectDir string, extraEnv []string, calls []toolCallSpec) []callToolResp {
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
			"clientInfo":      map[string]any{"name": "nestjs-e2e-test", "version": "1.0.0"},
		},
	})
	_ = readLine()
	send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	out := make([]callToolResp, 0, len(calls))
	for i, c := range calls {
		send(map[string]any{
			"jsonrpc": "2.0", "id": i + 2, "method": "tools/call",
			"params": map[string]any{"name": c.Name, "arguments": c.Args},
		})
		raw := readLine()
		var resp callToolResp
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode tools/call %s: %v (%s)", c.Name, err, raw)
		}
		if resp.Error != nil {
			t.Fatalf("rpc error on %s: %+v", c.Name, resp.Error)
		}
		out = append(out, resp)
	}
	return out
}

func runNestJSHTTPCalls(t *testing.T, projectDir string, extraEnv []string, calls []toolCallSpec) []callToolResp {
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
			"clientInfo":      map[string]any{"name": "nestjs-e2e-test", "version": "1.0.0"},
		},
	})
	sessionID := initResp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatalf("missing Mcp-Session-Id header")
	}
	post(sessionID, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})

	out := make([]callToolResp, 0, len(calls))
	for i, c := range calls {
		_, rawCall := post(sessionID, map[string]any{
			"jsonrpc": "2.0", "id": i + 2, "method": "tools/call",
			"params": map[string]any{"name": c.Name, "arguments": c.Args},
		})
		payload := extractJSONFromHTTPOrSSE(t, rawCall)
		var resp callToolResp
		if err := json.Unmarshal(payload, &resp); err != nil {
			t.Fatalf("decode http tools/call %s: %v (%s)", c.Name, err, payload)
		}
		if resp.Error != nil {
			t.Fatalf("rpc error on %s: %+v", c.Name, resp.Error)
		}
		out = append(out, resp)
	}
	return out
}
