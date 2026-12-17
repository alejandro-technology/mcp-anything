package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TestIntegration_Offline_AllPhase3Frameworks ejecuta scan + generate + verify
// (tsc --noEmit, tsc, handshakes stdio y Streamable HTTP) sobre los 8 nuevos
// frameworks JS/TS y Go de la Fase 3.
func TestIntegration_Offline_AllPhase3Frameworks(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	cases := []struct {
		fixtureDir     string
		wantFramework  string
		wantSpecFormat shared.SpecFormat
		wantMinTools   int
		wantGroups     []string
		wantAuth       bool
	}{
		{
			fixtureDir:     "express",
			wantFramework:  "express",
			wantSpecFormat: shared.SpecTSAST,
			wantMinTools:   6,
			wantGroups:     []string{"tasks", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "fastify",
			wantFramework:  "fastify",
			wantSpecFormat: shared.SpecTSAST,
			wantMinTools:   5,
			wantGroups:     []string{"products", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "hono",
			wantFramework:  "hono",
			wantSpecFormat: shared.SpecTSAST,
			wantMinTools:   6,
			wantGroups:     []string{"notes", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "go-stdlib",
			wantFramework:  "go-stdlib",
			wantSpecFormat: shared.SpecGoAST,
			wantMinTools:   5,
			wantGroups:     []string{"users", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "go-chi",
			wantFramework:  "chi",
			wantSpecFormat: shared.SpecGoAST,
			wantMinTools:   5,
			wantGroups:     []string{"books", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "go-gin",
			wantFramework:  "gin",
			wantSpecFormat: shared.SpecGoAST,
			wantMinTools:   5,
			wantGroups:     []string{"orders", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "go-echo",
			wantFramework:  "echo",
			wantSpecFormat: shared.SpecGoAST,
			wantMinTools:   6,
			wantGroups:     []string{"invoices", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "go-fiber",
			wantFramework:  "fiber",
			wantSpecFormat: shared.SpecGoAST,
			wantMinTools:   6,
			wantGroups:     []string{"projects", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "aspnet",
			wantFramework:  "aspnet",
			wantSpecFormat: shared.SpecCSharpAST,
			wantMinTools:   8,
			wantGroups:     []string{"orders", "customers", "health"},
			wantAuth:       true,
		},
		{
			fixtureDir:     "spring",
			wantFramework:  "spring",
			wantSpecFormat: shared.SpecJavaAST,
			wantMinTools:   6,
			wantGroups:     []string{"products", "health"},
			wantAuth:       true,
		},
	}

	app := newDefaultApp()
	testdataRoot := filepath.Join("..", "..", "testdata")

	for _, tc := range cases {
		t.Run(tc.wantFramework, func(t *testing.T) {
			fixturePath := filepath.Join(testdataRoot, tc.fixtureDir)
			irPath := filepath.Join(t.TempDir(), "mcp-anything.ir.json")

			// 1. scan --local <fixture> --out <irPath> --json
			var scanOut, scanErr bytes.Buffer
			code := run(context.Background(), app, []string{
				"scan", "--local", fixturePath, "--out", irPath, "--json",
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
			if scanRes.Source.Type != shared.SourceLocal ||
				scanRes.Source.SpecFormat != tc.wantSpecFormat ||
				scanRes.Source.Framework != tc.wantFramework {
				t.Fatalf("unexpected source: got %+v, want type=%q format=%q framework=%q",
					scanRes.Source, shared.SourceLocal, tc.wantSpecFormat, tc.wantFramework)
			}
			if scanRes.ToolCount < tc.wantMinTools {
				t.Fatalf("toolCount = %d, want >= %d", scanRes.ToolCount, tc.wantMinTools)
			}

			irBytes, err := os.ReadFile(irPath)
			if err != nil {
				t.Fatalf("read saved ir: %v", err)
			}
			savedIR, _, err := shared.Unmarshal(irBytes)
			if err != nil {
				t.Fatalf("unmarshal saved ir: %v", err)
			}
			if tc.wantAuth && len(savedIR.Auth) == 0 {
				t.Fatalf("expected auth scheme in %s IR", tc.wantFramework)
			}

			// 2. generate --local <fixture> --out <outDir> --transport both --json
			outDir := filepath.Join(t.TempDir(), tc.wantFramework+"-mcp")
			var genOut, genErr bytes.Buffer
			code = run(context.Background(), app, []string{
				"generate", "--local", fixturePath, "--out", outDir, "--transport", "both", "--json",
			}, &genOut, &genErr)
			if code != exitOK {
				t.Fatalf("generate failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
			}
			var genRes generateJSON
			if err := json.Unmarshal(genOut.Bytes(), &genRes); err != nil {
				t.Fatalf("decode generate json: %v", err)
			}
			if !genRes.OK || genRes.ToolCount != scanRes.ToolCount {
				t.Fatalf("unexpected generate result: %+v", genRes)
			}

			for _, grp := range tc.wantGroups {
				for _, layer := range []string{"domain", "application", "infrastructure"} {
					layerDir := filepath.Join(outDir, "src", "modules", grp, layer)
					if st, err := os.Stat(layerDir); err != nil || !st.IsDir() {
						t.Fatalf("missing Clean Architecture module layer %s: %v", layerDir, err)
					}
				}
			}

			// 3. verify <outDir> --skip-install --json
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
				t.Fatalf("decode verify json: %v", err)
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

// TestIntegration_Offline_RegistryPrecedenceAndNonHTTPGo verifica que:
// - NestJS gana sobre Express/Fastify cuando coexisten en package.json.
// - Un proyecto Go sin rutas net/http no es capturado falsamente por stdlib.
func TestIntegration_Offline_RegistryPrecedenceAndNonHTTPGo(t *testing.T) {
	app := newDefaultApp()

	t.Run("nestjs takes precedence over express in package.json", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{
			"name": "nest-with-express",
			"dependencies": { "@nestjs/core": "^10.0.0", "@nestjs/common": "^10.0.0", "express": "^4.19.0", "fastify": "^4.0.0" }
		}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "src", "ping.controller.ts"), []byte(`
import { Controller, Get } from '@nestjs/common';
@Controller('ping')
export class PingController {
  @Get()
  ping() { return { ok: true }; }
}
`), 0o644); err != nil {
			t.Fatal(err)
		}

		irPath := filepath.Join(t.TempDir(), "ir.json")
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"scan", "--local", dir, "--out", irPath, "--json"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("scan failed (code=%d): %s %s", code, out.String(), errBuf.String())
		}
		var res scanJSON
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Source.Framework != "nestjs" {
			t.Fatalf("expected framework=nestjs, got %q", res.Source.Framework)
		}
	})

	t.Run("non-http Go library is not falsely captured by go-stdlib", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/cli-only\n\ngo 1.22\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hi\") }\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--local", dir, "--out", filepath.Join(t.TempDir(), "ir.json"), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("expected exitDiscovery (%d), got %d (out=%s err=%s)", exitDiscovery, code, out.String(), errBuf.String())
		}
		var env errorEnvelopeJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if env.Error == nil || env.Error.Kind != shared.KindFrameworkNotDetected {
			t.Fatalf("expected framework_not_detected, got %+v", env)
		}
	})

	t.Run("non-web C# console project is not falsely captured by aspnet", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "ConsoleApp.csproj"), []byte(`<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Program.cs"), []byte(`Console.WriteLine("hi");`), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--local", dir, "--out", filepath.Join(t.TempDir(), "ir.json"), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("expected exitDiscovery (%d), got %d (out=%s err=%s)", exitDiscovery, code, out.String(), errBuf.String())
		}
	})

	t.Run("non-spring Java project is not falsely captured by spring", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(`<project><artifactId>plain-java</artifactId></project>`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Main.java"), []byte(`public class Main { public static void main(String[] args) {} }`), 0o644); err != nil {
			t.Fatal(err)
		}
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--local", dir, "--out", filepath.Join(t.TempDir(), "ir.json"), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("expected exitDiscovery (%d), got %d (out=%s err=%s)", exitDiscovery, code, out.String(), errBuf.String())
		}
	})
}

// TestIntegration_Offline_Phase3_ToolsCall valida llamadas reales tools/call
// contra httptest.Server para frameworks JS/TS (Express vía stdio, Hono vía
// stdio) y Go (Gin vía Streamable HTTP, stdlib vía Streamable HTTP).
func TestIntegration_Offline_Phase3_ToolsCall(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	var (
		mu              sync.Mutex
		gotExpressBody  map[string]any
		gotExpressAuth  string
		gotGinBody      map[string]any
		gotGinAuth      string
		gotGinTenant    string
		gotHonoBody     map[string]any
		gotStdlibBody   map[string]any
		gotStdlibUserID string
		gotAspNetBody   map[string]any
		gotAspNetAuth   string
		gotAspNetTenant string
		gotSpringBody   map[string]any
		gotSpringAuth   string
		gotSpringTenant string
	)

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		// Express routes
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"page":   r.URL.Query().Get("page"),
				"status": r.URL.Query().Get("status"),
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tasks":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotExpressAuth = r.Header.Get("Authorization")
			gotExpressBody = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		// Hono routes
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/notes":
			if r.Header.Get("Authorization") != "Bearer hono-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotHonoBody = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		// Gin routes
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/ord-99":
			mu.Lock()
			gotGinAuth = r.Header.Get("Authorization")
			gotGinTenant = r.Header.Get("X-Tenant-Id")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ord-99", "tenant": r.Header.Get("X-Tenant-Id")})
		// Gin & ASP.NET Core shared POST /api/v1/orders route
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/orders":
			auth := r.Header.Get("Authorization")
			if auth != "Bearer gin-token" && auth != "Bearer aspnet-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if auth == "Bearer aspnet-token" {
				gotAspNetBody = body
			} else {
				gotGinBody = body
			}
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		// Go stdlib routes
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/users/u-7":
			mu.Lock()
			gotStdlibUserID = "u-7"
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "u-7", "name": "Grace"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/users":
			if r.Header.Get("Authorization") != "Bearer stdlib-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotStdlibBody = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		// ASP.NET Core routes
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/orders/550e8400-e29b-41d4-a716-446655440055":
			mu.Lock()
			gotAspNetAuth = r.Header.Get("Authorization")
			gotAspNetTenant = r.Header.Get("X-Tenant-Id")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "550e8400-e29b-41d4-a716-446655440055", "tenant": r.Header.Get("X-Tenant-Id")})

		// Spring Boot routes
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/products/550e8400-e29b-41d4-a716-446655440077":
			mu.Lock()
			gotSpringAuth = r.Header.Get("Authorization")
			gotSpringTenant = r.Header.Get("X-Tenant-Id")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "550e8400-e29b-41d4-a716-446655440077", "tenant": r.Header.Get("X-Tenant-Id")})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/products":
			if r.Header.Get("Authorization") != "Bearer spring-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotSpringBody = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(body)

		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()

	app := newDefaultApp()
	testdataRoot := filepath.Join("..", "..", "testdata")

	generateAndVerify := func(t *testing.T, fixture string) (string, *shared.IR) {
		t.Helper()
		outDir := filepath.Join(t.TempDir(), fixture+"-mcp")
		var genOut, genErr bytes.Buffer
		if code := run(context.Background(), app, []string{
			"generate", "--local", filepath.Join(testdataRoot, fixture),
			"--base-url", apiSrv.URL, "--out", outDir, "--transport", "both", "--json",
		}, &genOut, &genErr); code != exitOK {
			t.Fatalf("generate %s failed: %s %s", fixture, genOut.String(), genErr.String())
		}
		linkOrInstallNodeModules(t, outDir)
		var verOut, verErr bytes.Buffer
		if code := run(context.Background(), app, []string{
			"verify", outDir, "--skip-install", "--base-url", apiSrv.URL, "--json",
		}, &verOut, &verErr); code != exitOK {
			t.Fatalf("verify %s failed: %s %s", fixture, verOut.String(), verErr.String())
		}
		raw, err := os.ReadFile(filepath.Join(outDir, "mcp-anything.ir.json"))
		if err != nil {
			t.Fatal(err)
		}
		ir, _, err := shared.Unmarshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		return outDir, ir
	}

	findTool := func(t *testing.T, ir *shared.IR, method shared.HTTPMethod, path string) shared.ToolSpec {
		t.Helper()
		for _, tl := range ir.Tools {
			if tl.HTTP.Method == method && tl.HTTP.Path == path {
				return tl
			}
		}
		t.Fatalf("tool not found for %s %s in %s", method, path, ir.Source.Framework)
		return shared.ToolSpec{}
	}

	t.Run("express stdio tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "express")
		listTool := findTool(t, ir, shared.MethodGet, "/api/v1/tasks")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/tasks")
		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=express-token"}
		resps := runNestJSStdioCalls(t, outDir, env, []toolCallSpec{
			{Name: listTool.Name, Args: map[string]any{"page": 2, "status": "open"}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"title": "Ship Phase 3", "priority": "high"}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"open"`) {
			t.Fatalf("unexpected express list resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"Ship Phase 3"`) {
			t.Fatalf("unexpected express create resp: %+v", resps[1].Result)
		}
	})

	t.Run("hono stdio tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "hono")
		healthTool := findTool(t, ir, shared.MethodGet, "/health")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/notes")
		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=hono-token"}
		resps := runNestJSStdioCalls(t, outDir, env, []toolCallSpec{
			{Name: healthTool.Name, Args: map[string]any{}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"title": "Hono Note", "content": "Works offline"}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `true`) {
			t.Fatalf("unexpected hono health resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"Hono Note"`) {
			t.Fatalf("unexpected hono create resp: %+v", resps[1].Result)
		}
	})

	t.Run("gin streamable http tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "go-gin")
		getTool := findTool(t, ir, shared.MethodGet, "/api/v1/orders/{id}")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/orders")

		// Find the header argName dynamically from paramBindings.
		tenantArg := "x_tenant_id"
		for _, b := range getTool.ParamBindings {
			if b.In == shared.ParamInHeader && strings.EqualFold(b.WireName, "X-Tenant-Id") {
				tenantArg = b.ArgName
			}
		}

		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=gin-token"}
		resps := runNestJSHTTPCalls(t, outDir, env, []toolCallSpec{
			{Name: getTool.Name, Args: map[string]any{"id": "ord-99", tenantArg: "acme-corp"}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"customer_email": "ops@acme.dev", "status": "pending"}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"ord-99"`) {
			t.Fatalf("unexpected gin get resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"ops@acme.dev"`) {
			t.Fatalf("unexpected gin create resp: %+v", resps[1].Result)
		}
	})

	t.Run("go-stdlib streamable http tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "go-stdlib")
		getTool := findTool(t, ir, shared.MethodGet, "/api/v1/users/{id}")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/users")
		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=stdlib-token"}
		resps := runNestJSHTTPCalls(t, outDir, env, []toolCallSpec{
			{Name: getTool.Name, Args: map[string]any{"id": "u-7"}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"name": "Grace Hopper", "email": "grace@navy.mil", "role": "admin"}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"Grace"`) {
			t.Fatalf("unexpected stdlib get resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"grace@navy.mil"`) {
			t.Fatalf("unexpected stdlib create resp: %+v", resps[1].Result)
		}
	})

	t.Run("aspnet stdio tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "aspnet")
		getTool := findTool(t, ir, shared.MethodGet, "/api/v1/orders/{id}")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/orders")

		tenantArg := "x_tenant_id"
		for _, b := range getTool.ParamBindings {
			if b.In == shared.ParamInHeader && strings.EqualFold(b.WireName, "X-Tenant-Id") {
				tenantArg = b.ArgName
			}
		}

		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=aspnet-token"}
		resps := runNestJSStdioCalls(t, outDir, env, []toolCallSpec{
			{Name: getTool.Name, Args: map[string]any{"id": "550e8400-e29b-41d4-a716-446655440055", tenantArg: "tenant-dotnet"}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"customer_email": "dotnet@acme.dev", "status": "Pending", "items": []map[string]any{{"sku": "SKU-1", "quantity": 2}}}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"550e8400-e29b-41d4-a716-446655440055"`) {
			t.Fatalf("unexpected aspnet get resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"dotnet@acme.dev"`) {
			t.Fatalf("unexpected aspnet create resp: %+v", resps[1].Result)
		}
	})

	t.Run("spring streamable http tools/call", func(t *testing.T) {
		outDir, ir := generateAndVerify(t, "spring")
		getTool := findTool(t, ir, shared.MethodGet, "/api/v1/products/{id}")
		createTool := findTool(t, ir, shared.MethodPost, "/api/v1/products")

		tenantArg := "x_tenant_id"
		for _, b := range getTool.ParamBindings {
			if b.In == shared.ParamInHeader && strings.EqualFold(b.WireName, "X-Tenant-Id") {
				tenantArg = b.ArgName
			}
		}

		env := []string{"API_BASE_URL=" + apiSrv.URL, ir.Auth[0].EnvVar + "=spring-token"}
		resps := runNestJSHTTPCalls(t, outDir, env, []toolCallSpec{
			{Name: getTool.Name, Args: map[string]any{"id": "550e8400-e29b-41d4-a716-446655440077", tenantArg: "tenant-java"}},
			{Name: createTool.Name, Args: map[string]any{"body": map[string]any{"name": "Mechanical Keyboard", "price": 149.99, "category_code": "ELECTRONICS", "tags": []string{"peripherals"}}}},
		})
		if resps[0].Result.IsError || !strings.Contains(resps[0].Result.Content[0].Text, `"550e8400-e29b-41d4-a716-446655440077"`) {
			t.Fatalf("unexpected spring get resp: %+v", resps[0].Result)
		}
		if resps[1].Result.IsError || !strings.Contains(resps[1].Result.Content[0].Text, `"Mechanical Keyboard"`) {
			t.Fatalf("unexpected spring create resp: %+v", resps[1].Result)
		}
	})

	mu.Lock()
	defer mu.Unlock()
	if gotExpressAuth != "Bearer express-token" || gotExpressBody["title"] != "Ship Phase 3" {
		t.Fatalf("express server assertions failed: auth=%q body=%+v", gotExpressAuth, gotExpressBody)
	}
	if gotHonoBody["title"] != "Hono Note" {
		t.Fatalf("hono server assertions failed: body=%+v", gotHonoBody)
	}
	if gotGinAuth != "Bearer gin-token" || gotGinTenant != "acme-corp" || gotGinBody["customer_email"] != "ops@acme.dev" {
		t.Fatalf("gin server assertions failed: auth=%q tenant=%q body=%+v", gotGinAuth, gotGinTenant, gotGinBody)
	}
	if gotStdlibUserID != "u-7" || gotStdlibBody["email"] != "grace@navy.mil" {
		t.Fatalf("stdlib server assertions failed: id=%q body=%+v", gotStdlibUserID, gotStdlibBody)
	}
	if gotAspNetAuth != "Bearer aspnet-token" || gotAspNetTenant != "tenant-dotnet" || gotAspNetBody["customer_email"] != "dotnet@acme.dev" {
		t.Fatalf("aspnet server assertions failed: auth=%q tenant=%q body=%+v", gotAspNetAuth, gotAspNetTenant, gotAspNetBody)
	}
	if gotSpringAuth != "Bearer spring-token" || gotSpringTenant != "tenant-java" || gotSpringBody["name"] != "Mechanical Keyboard" {
		t.Fatalf("spring server assertions failed: auth=%q tenant=%q body=%+v", gotSpringAuth, gotSpringTenant, gotSpringBody)
	}
}

// TestIntegration_Offline_Sync_PreservesCurations valida de extremo a extremo
// el comando `mcp-anything sync` (dry-run, actualización en disco, re-generación
// del proyecto MCP y verificación de handshake con las instructions curadas).
func TestIntegration_Offline_Sync_PreservesCurations(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no disponible en PATH")
	}

	// 1. Copiar fixture Express a un directorio temporal mutable.
	srcFixture := filepath.Join("..", "..", "testdata", "express")
	projDir := filepath.Join(t.TempDir(), "express-mutable")
	copyDir(t, srcFixture, projDir)

	irPath := filepath.Join(t.TempDir(), "mcp-anything.ir.json")
	mcpDir := filepath.Join(t.TempDir(), "synced-mcp")
	app := newDefaultApp()

	// 2. Scan inicial -> IR
	var scanOut, scanErr bytes.Buffer
	if code := run(context.Background(), app, []string{
		"scan", "--local", projDir, "--out", irPath, "--json",
	}, &scanOut, &scanErr); code != exitOK {
		t.Fatalf("initial scan failed: %s %s", scanOut.String(), scanErr.String())
	}

	// 3. Curar el IR (tool description + summary + annotations + api.instructions + custom auth envVar).
	rawIR, err := os.ReadFile(irPath)
	if err != nil {
		t.Fatal(err)
	}
	ir, _, err := shared.Unmarshal(rawIR)
	if err != nil {
		t.Fatal(err)
	}

	const curatedInstructions = "CURATED_SYNC_GUIDANCE: Always list tasks first before mutating."
	const curatedDesc = "CURATED_TASK_LIST: Retrieves paginated tasks with full business rules."
	const curatedSummary = "Curated task listing"
	const customEnvVar = "CUSTOM_TASKS_JWT"

	ir.API.Instructions = curatedInstructions
	ir.API.InstructionsSource = shared.InstructionsCurated
	if len(ir.Auth) > 0 {
		ir.Auth[0].EnvVar = customEnvVar
	}

	var curatedToolName string
	for i := range ir.Tools {
		if ir.Tools[i].HTTP.Method == shared.MethodGet && ir.Tools[i].HTTP.Path == "/api/v1/tasks" {
			curatedToolName = ir.Tools[i].Name
			ir.Tools[i].Summary = curatedSummary
			ir.Tools[i].Description = curatedDesc
			ir.Tools[i].DescriptionSource = shared.DescriptionCurated
			ir.Tools[i].Annotations.OpenWorldHint = false
		}
	}
	if curatedToolName == "" {
		t.Fatal("failed to locate GET /api/v1/tasks tool")
	}

	curatedBytes, _, err := shared.Marshal(ir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(irPath, curatedBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 4. Evolucionar el proyecto Express: eliminar DELETE /:id y añadir GET /stats.
	tasksRouteFile := filepath.Join(projDir, "src", "routes", "tasks.ts")
	tasksSrc, err := os.ReadFile(tasksRouteFile)
	if err != nil {
		t.Fatal(err)
	}
	updatedSrc := strings.Replace(string(tasksSrc),
		"router.delete('/:id', requireAuth, deleteTask);",
		"/** Return aggregated task metrics. */\nrouter.get('/stats', requireAuth, async (_req: Request, _res: Response) => ({ total: 1 }));",
		1,
	)
	if updatedSrc == string(tasksSrc) {
		t.Fatal("failed to mutate tasks.ts route file")
	}
	if err := os.WriteFile(tasksRouteFile, []byte(updatedSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// 5. sync --dry-run --json (no debe modificar el IR en disco).
	var dryOut, dryErr bytes.Buffer
	if code := run(context.Background(), app, []string{
		"sync", "--local", projDir, "--ir", irPath, "--dry-run", "--json",
	}, &dryOut, &dryErr); code != exitOK {
		t.Fatalf("sync dry-run failed: %s %s", dryOut.String(), dryErr.String())
	}
	var dryRes syncJSON
	if err := json.Unmarshal(dryOut.Bytes(), &dryRes); err != nil {
		t.Fatalf("decode dry-run json: %v (%s)", err, dryOut.String())
	}
	if !dryRes.OK || !dryRes.DryRun || dryRes.Regenerated {
		t.Fatalf("unexpected dry-run metadata: %+v", dryRes)
	}
	if len(dryRes.Diff.Added) != 1 || len(dryRes.Diff.Removed) != 1 ||
		!dryRes.Diff.PreservedInstructions ||
		len(dryRes.Diff.PreservedCurated) != 1 || dryRes.Diff.PreservedCurated[0] != curatedToolName {
		t.Fatalf("unexpected dry-run diff: %+v", dryRes.Diff)
	}
	afterDryBytes, err := os.ReadFile(irPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(curatedBytes, afterDryBytes) {
		t.Fatalf("sync --dry-run modified %s on disk", irPath)
	}

	// 6. sync en modo texto (dry-run) para validar formato legible.
	var textOut, textErr bytes.Buffer
	if code := run(context.Background(), app, []string{
		"sync", "--local", projDir, "--ir", irPath, "--dry-run",
	}, &textOut, &textErr); code != exitOK {
		t.Fatalf("sync text mode failed: %s %s", textOut.String(), textErr.String())
	}
	if !strings.Contains(textOut.String(), "Added (1):") || !strings.Contains(textOut.String(), "Removed (1):") || !strings.Contains(textOut.String(), "Curated (1):") {
		t.Fatalf("unexpected sync text output: %s", textOut.String())
	}

	// 7. sync real con --out <mcpDir> --json (actualiza IR y re-genera el MCP).
	var syncOut, syncErr bytes.Buffer
	if code := run(context.Background(), app, []string{
		"sync", "--local", projDir, "--ir", irPath, "--out", mcpDir, "--json",
	}, &syncOut, &syncErr); code != exitOK {
		t.Fatalf("sync failed: %s %s", syncOut.String(), syncErr.String())
	}
	var syncRes syncJSON
	if err := json.Unmarshal(syncOut.Bytes(), &syncRes); err != nil {
		t.Fatalf("decode sync json: %v", err)
	}
	if !syncRes.OK || syncRes.DryRun || !syncRes.Regenerated || len(syncRes.Files) == 0 {
		t.Fatalf("unexpected sync result: %+v", syncRes)
	}

	// Verificar IR actualizado en disco.
	syncedBytes, err := os.ReadFile(irPath)
	if err != nil {
		t.Fatal(err)
	}
	syncedIR, _, err := shared.Unmarshal(syncedBytes)
	if err != nil {
		t.Fatal(err)
	}
	if syncedIR.API.Instructions != curatedInstructions || syncedIR.API.InstructionsSource != shared.InstructionsCurated {
		t.Fatalf("curated instructions lost after sync: %+v", syncedIR.API)
	}
	if len(syncedIR.Auth) == 0 || syncedIR.Auth[0].EnvVar != customEnvVar {
		t.Fatalf("custom auth envVar lost after sync: %+v", syncedIR.Auth)
	}
	foundCurated := false
	foundStats := false
	for _, tl := range syncedIR.Tools {
		if tl.Name == curatedToolName {
			foundCurated = true
			if tl.Description != curatedDesc || tl.Summary != curatedSummary || tl.DescriptionSource != shared.DescriptionCurated || tl.Annotations.OpenWorldHint != false {
				t.Fatalf("curated tool fields lost after sync: %+v", tl)
			}
		}
		if tl.HTTP.Path == "/api/v1/tasks/stats" {
			foundStats = true
		}
		if tl.HTTP.Method == shared.MethodDelete && tl.HTTP.Path == "/api/v1/tasks/{id}" {
			t.Fatalf("removed DELETE route still present in synced IR")
		}
	}
	if !foundCurated || !foundStats {
		t.Fatalf("expected curated=%v and stats=%v in synced IR", foundCurated, foundStats)
	}

	// 8. verify <mcpDir> --skip-install --json -> debe compilar y devolver curatedInstructions en el handshake.
	linkOrInstallNodeModules(t, mcpDir)
	var verOut, verErr bytes.Buffer
	if code := run(context.Background(), app, []string{
		"verify", mcpDir, "--skip-install", "--json",
	}, &verOut, &verErr); code != exitOK {
		t.Fatalf("verify after sync failed: %s %s", verOut.String(), verErr.String())
	}
	var verRes verifyJSON
	if err := json.Unmarshal(verOut.Bytes(), &verRes); err != nil {
		t.Fatal(err)
	}
	if !verRes.OK || !verRes.Report.Passed {
		t.Fatalf("verify report failed after sync: %+v", verRes)
	}
	for _, h := range verRes.Report.Handshakes {
		if h.Instructions != curatedInstructions {
			t.Fatalf("handshake %s instructions = %q, want %q", h.Transport, h.Instructions, curatedInstructions)
		}
	}
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatalf("copyDir(%s -> %s): %v", src, dst, err)
	}
}
