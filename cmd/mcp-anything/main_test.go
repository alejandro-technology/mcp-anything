package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	verifyapp "github.com/alejandro-technology/mcp-anything/internal/verification/application"
	verifydomain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

func TestCLI_VersionAndHelp(t *testing.T) {
	app := newDefaultApp()

	t.Run("text version", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"version"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("code = %d, stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "IR "+shared.IRVersion) {
			t.Fatalf("unexpected version output: %q", out.String())
		}
	})

	t.Run("json version", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"version", "--json"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("code = %d, stderr=%s", code, errBuf.String())
		}
		var payload versionJSON
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid json: %v (%s)", err, out.String())
		}
		if !payload.OK || payload.IRVersion != shared.IRVersion {
			t.Fatalf("unexpected payload: %+v", payload)
		}
	})

	t.Run("unknown command returns exitInvalidInput", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"nope"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("code = %d, want %d", code, exitInvalidInput)
		}
	})
}

func TestCLI_ScanAndGenerateFromIR_TwoStepAgentWorkflow(t *testing.T) {
	app := newDefaultApp()
	tmp := t.TempDir()
	specPath := filepath.Join("..", "..", "testdata", "openapi", "petstore-v3.json")
	irPath := filepath.Join(tmp, "petstore.ir.json")
	outDir := filepath.Join(tmp, "petstore-mcp")

	// Step 1: scan --spec --read-only --json
	var scanOut, scanErr bytes.Buffer
	code := run(context.Background(), app, []string{
		"scan",
		"--spec", specPath,
		"--read-only",
		"--include", "pet,store",
		"--out", irPath,
		"--json",
	}, &scanOut, &scanErr)
	if code != exitOK {
		t.Fatalf("scan failed: code=%d stdout=%s stderr=%s", code, scanOut.String(), scanErr.String())
	}

	var scanRes scanJSON
	if err := json.Unmarshal(scanOut.Bytes(), &scanRes); err != nil {
		t.Fatalf("scan json decode: %v (%s)", err, scanOut.String())
	}
	if !scanRes.OK || scanRes.ToolCount == 0 || scanRes.Out != irPath {
		t.Fatalf("unexpected scanRes: %+v", scanRes)
	}

	// Step 2: curate instructions directly in IR file (simulating AI Agent)
	rawIR, err := os.ReadFile(irPath)
	if err != nil {
		t.Fatalf("read ir: %v", err)
	}
	ir, _, err := shared.Unmarshal(rawIR)
	if err != nil {
		t.Fatalf("unmarshal ir: %v", err)
	}
	for _, tool := range ir.Tools {
		if !tool.HTTP.Method.IsSafe() {
			t.Fatalf("read-only filter leaked unsafe method: %s %s", tool.HTTP.Method, tool.Name)
		}
	}
	ir.API.Instructions = "Curated instructions from agent workflow."
	ir.API.InstructionsSource = shared.InstructionsCurated
	curatedBytes, _, err := shared.Marshal(ir)
	if err != nil {
		t.Fatalf("marshal curated ir: %v", err)
	}
	if err := os.WriteFile(irPath, curatedBytes, 0o644); err != nil {
		t.Fatalf("write curated ir: %v", err)
	}

	// Step 3: generate --from-ir --transport stdio --json
	var genOut, genErr bytes.Buffer
	code = run(context.Background(), app, []string{
		"generate",
		"--from-ir", irPath,
		"--out", outDir,
		"--transport", "stdio",
		"--json",
	}, &genOut, &genErr)
	if code != exitOK {
		t.Fatalf("generate failed: code=%d stdout=%s stderr=%s", code, genOut.String(), genErr.String())
	}

	var genRes generateJSON
	if err := json.Unmarshal(genOut.Bytes(), &genRes); err != nil {
		t.Fatalf("generate json decode: %v (%s)", err, genOut.String())
	}
	if !genRes.OK || genRes.Transport != "stdio" || genRes.API.InstructionsSource != shared.InstructionsCurated {
		t.Fatalf("unexpected genRes: %+v", genRes)
	}

	instructionsTS, err := os.ReadFile(filepath.Join(outDir, "src", "mcp", "instructions.ts"))
	if err != nil {
		t.Fatalf("read instructions.ts: %v", err)
	}
	if !strings.Contains(string(instructionsTS), "Curated instructions from agent workflow.") {
		t.Fatalf("curated instructions were not preserved in instructions.ts: %s", instructionsTS)
	}
}

func TestCLI_DeterministicExitCodesAndErrors(t *testing.T) {
	app := newDefaultApp()

	t.Run("missing source -> exitInvalidInput (2)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"generate", "--json"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("code = %d, want %d", code, exitInvalidInput)
		}
		var env errorEnvelopeJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("invalid error json: %v (%s)", err, out.String())
		}
		if env.OK || env.ExitCode != exitInvalidInput || env.Error.Kind != shared.KindInvalidInput {
			t.Fatalf("unexpected envelope: %+v", env)
		}
	})

	t.Run("multiple sources -> exitInvalidInput (2)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--http", "https://example.com", "--spec", "a.yaml", "--json",
		}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("code = %d, want %d", code, exitInvalidInput)
		}
	})

	t.Run("invalid transport -> exitInvalidInput (2)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--spec", "a.yaml", "--transport", "grpc", "--json",
		}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("code = %d, want %d", code, exitInvalidInput)
		}
	})

	t.Run("invalid header format -> exitInvalidInput (2)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--http", "https://example.com", "--header", "NoColonHere", "--json",
		}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("code = %d, want %d", code, exitInvalidInput)
		}
	})

	t.Run("local without registered framework -> exitDiscovery (3)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--local", t.TempDir(), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("code = %d, want %d (out=%s)", code, exitDiscovery, out.String())
		}
	})

	t.Run("missing spec file -> exitIOOrNetwork (5)", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"scan", "--spec", filepath.Join(t.TempDir(), "does-not-exist.yaml"), "--json",
		}, &out, &errBuf)
		if code != exitIOOrNetwork {
			t.Fatalf("code = %d, want %d (out=%s)", code, exitIOOrNetwork, out.String())
		}
	})

	t.Run("negative http without OpenAPI -> exitDiscovery (3) with SPEC_NOT_DISCOVERED", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--http", srv.URL, "--out", filepath.Join(t.TempDir(), "out"), "--json",
		}, &out, &errBuf)
		if code != exitDiscovery {
			t.Fatalf("code = %d, want %d (out=%s)", code, exitDiscovery, out.String())
		}
		var env errorEnvelopeJSON
		if err := json.Unmarshal(out.Bytes(), &env); err != nil {
			t.Fatalf("invalid json: %v (%s)", err, out.String())
		}
		if env.Error == nil || env.Error.Kind != shared.KindSpecNotFound {
			t.Fatalf("expected spec_not_found, got %+v", env)
		}
	})
}

type stubBuildChecker struct {
	res verifydomain.CheckResult
	err error
}

func (s stubBuildChecker) Check(context.Context, string, bool) (verifydomain.CheckResult, error) {
	return s.res, s.err
}

type stubHandshakeChecker struct {
	transport string
	res       verifydomain.HandshakeResult
	err       error
}

func (s stubHandshakeChecker) Transport() string { return s.transport }
func (s stubHandshakeChecker) Check(context.Context, string, string) (verifydomain.HandshakeResult, error) {
	return s.res, s.err
}

func TestCLI_VerifyReordersFlagsAfterPositionalDir(t *testing.T) {
	app := newDefaultApp()
	app.verifyProject = verifyapp.NewVerifyProjectUseCase(
		stubBuildChecker{res: verifydomain.CheckResult{Name: "build", Passed: true, DurationMs: 12}},
		stubHandshakeChecker{
			transport: "stdio",
			res: verifydomain.HandshakeResult{
				Transport:    "stdio",
				Passed:       true,
				ServerInfo:   verifydomain.ServerInfo{Name: "demo-mcp", Version: "1.0.0"},
				Instructions: "Use demo tools responsibly.",
				Tools:        []string{"list_items"},
				DurationMs:   5,
			},
		},
	)

	dir := t.TempDir()
	var out, errBuf bytes.Buffer
	// Positional <dir> BEFORE --json and --transport flags (exact SKILL.md invocation)
	code := run(context.Background(), app, []string{"verify", dir, "--transport", "stdio", "--json"}, &out, &errBuf)
	if code != exitOK {
		t.Fatalf("verify failed: code=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
	}

	var payload verifyJSON
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("verify json decode: %v (%s)", err, out.String())
	}
	if !payload.OK || !payload.Report.Passed || len(payload.Report.Handshakes) != 1 {
		t.Fatalf("unexpected verify payload: %+v", payload)
	}
}

func TestCLI_MCPFlagsAndHelp(t *testing.T) {
	app := newDefaultApp()

	t.Run("help", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"mcp", "--help"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("mcp --help: code=%d stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "mcp-anything mcp") || !strings.Contains(out.String(), "--transport") {
			t.Fatalf("unexpected mcp help output: %s", out.String())
		}
	})

	t.Run("invalid transport", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"mcp", "--transport", "websocket"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("expected exitInvalidInput (%d), got %d", exitInvalidInput, code)
		}
	})

	t.Run("invalid port", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"mcp", "--transport", "http", "--port", "70000"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("expected exitInvalidInput (%d), got %d", exitInvalidInput, code)
		}
	})

	t.Run("unexpected positional", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"mcp", "extra"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("expected exitInvalidInput (%d), got %d", exitInvalidInput, code)
		}
	})
}

func TestCLI_SetupSkillAndMCP(t *testing.T) {
	app := newDefaultApp()

	t.Run("setup help", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"setup", "--help"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("setup --help: code=%d stderr=%s", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "skill") || !strings.Contains(out.String(), "antigravity") {
			t.Fatalf("unexpected setup help: %s", out.String())
		}
	})

	t.Run("setup skill dry-run json", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "SKILL.md")
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"setup", "skill", "--path", target, "--dry-run", "--json"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("setup skill failed: code=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload setupSkillJSON
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode setup skill json: %v (%s)", err, out.String())
		}
		if !payload.OK || payload.Result.Status != "would_create" {
			t.Fatalf("unexpected setup skill payload: %+v", payload)
		}
	})

	t.Run("setup mcp dry-run json", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "mcp_config.json")
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"setup", "mcp", "--client", "antigravity", "--path", target, "--dry-run", "--json"}, &out, &errBuf)
		if code != exitOK {
			t.Fatalf("setup mcp failed: code=%d stdout=%s stderr=%s", code, out.String(), errBuf.String())
		}
		var payload setupMCPJSON
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode setup mcp json: %v (%s)", err, out.String())
		}
		if !payload.OK || !payload.Result.RestartRequired || !strings.Contains(payload.Result.Preview, `"mcpServers"`) {
			t.Fatalf("unexpected setup mcp payload: %+v", payload)
		}
	})

	t.Run("setup mcp missing client", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), app, []string{"setup", "mcp"}, &out, &errBuf)
		if code != exitInvalidInput {
			t.Fatalf("expected exitInvalidInput, got %d", code)
		}
	})
}
