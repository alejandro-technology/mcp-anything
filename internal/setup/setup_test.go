package setup_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/setup"
)

func testEnv(t *testing.T, goos string) setup.Env {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	return setup.Env{
		HomeDir:    home,
		WorkDir:    work,
		GOOS:       goos,
		AppDataDir: filepath.Join(home, "AppData", "Roaming"),
	}
}

func TestInstallSkill_LocalGlobalAndIdempotent(t *testing.T) {
	env := testEnv(t, "darwin")

	// Dry-run local
	dryRes, err := setup.InstallSkill(setup.SkillOptions{
		Scope:  setup.ScopeLocal,
		DryRun: true,
		Env:    env,
	})
	if err != nil {
		t.Fatalf("dry-run local skill: %v", err)
	}
	if dryRes.Status != "would_create" || !dryRes.DryRun {
		t.Fatalf("unexpected dry-run result: %+v", dryRes)
	}
	if _, err := os.Stat(dryRes.Path); !os.IsNotExist(err) {
		t.Fatalf("expected file not to exist after dry-run")
	}

	// Real local install
	res, err := setup.InstallSkill(setup.SkillOptions{
		Scope: setup.ScopeLocal,
		Env:   env,
	})
	if err != nil {
		t.Fatalf("install local skill: %v", err)
	}
	wantLocal := filepath.Join(env.WorkDir, ".agents", "skills", "mcp-anything", "SKILL.md")
	if res.Path != wantLocal || res.Status != "created" || res.Bytes == 0 {
		t.Fatalf("unexpected local install result: %+v", res)
	}

	// Second call is idempotent (unchanged)
	res2, err := setup.InstallSkill(setup.SkillOptions{
		Scope: setup.ScopeLocal,
		Env:   env,
	})
	if err != nil {
		t.Fatalf("re-install local skill: %v", err)
	}
	if res2.Status != "unchanged" {
		t.Fatalf("expected unchanged, got %q", res2.Status)
	}

	// Global install for claude-code
	globalRes, err := setup.InstallSkill(setup.SkillOptions{
		Client: setup.ClientClaudeCode,
		Scope:  setup.ScopeGlobal,
		Env:    env,
	})
	if err != nil {
		t.Fatalf("install global claude-code skill: %v", err)
	}
	wantGlobal := filepath.Join(env.HomeDir, ".claude", "skills", "mcp-anything", "SKILL.md")
	if globalRes.Path != wantGlobal || globalRes.Status != "created" {
		t.Fatalf("unexpected global install result: %+v", globalRes)
	}
}

func TestConfigureMCP_AllSixClients(t *testing.T) {
	for _, client := range setup.SupportedClients() {
		t.Run(string(client), func(t *testing.T) {
			env := testEnv(t, "darwin")
			res, err := setup.ConfigureMCP(setup.MCPOptions{
				Client: client,
				Env:    env,
			})
			if err != nil {
				t.Fatalf("ConfigureMCP(%s): %v", client, err)
			}
			if res.Status != "created" || !res.RestartRequired || res.RestartHint == "" {
				t.Fatalf("unexpected result for %s: %+v", client, res)
			}
			data, err := os.ReadFile(res.Path)
			if err != nil {
				t.Fatalf("read written config %s: %v", res.Path, err)
			}
			if !strings.Contains(string(data), "mcp-anything") {
				t.Fatalf("expected mcp-anything in %s, got:\n%s", res.Path, string(data))
			}

			// Idempotent second call
			res2, err := setup.ConfigureMCP(setup.MCPOptions{
				Client: client,
				Env:    env,
			})
			if err != nil {
				t.Fatalf("second ConfigureMCP(%s): %v", client, err)
			}
			if res2.Status != "unchanged" {
				t.Fatalf("expected unchanged on second run for %s, got %q", client, res2.Status)
			}
		})
	}
}

func TestConfigureMCP_NonDestructiveJSONMerge(t *testing.T) {
	env := testEnv(t, "linux")

	// Pre-populate Antigravity config with another MCP server and extra keys
	path, err := setup.ResolveMCPPath(setup.ClientAntigravity, setup.ScopeGlobal, "", env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "mcpServers": {
    "existing-server": {
      "command": "node",
      "args": ["server.js"]
    }
  },
  "customKey": true
}
`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := setup.ConfigureMCP(setup.MCPOptions{
		Client: setup.ClientAntigravity,
		Env:    env,
	})
	if err != nil {
		t.Fatalf("ConfigureMCP: %v", err)
	}
	if res.Status != "updated" {
		t.Fatalf("expected updated, got %q", res.Status)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal merged JSON: %v", err)
	}
	if parsed["customKey"] != true {
		t.Fatalf("customKey was lost during merge: %+v", parsed)
	}
	servers := parsed["mcpServers"].(map[string]any)
	if _, ok := servers["existing-server"]; !ok {
		t.Fatalf("existing-server was lost during merge: %+v", servers)
	}
	if _, ok := servers["mcp-anything"]; !ok {
		t.Fatalf("mcp-anything missing after merge: %+v", servers)
	}
}

func TestConfigureMCP_CodexTOMLMergeAndReplace(t *testing.T) {
	env := testEnv(t, "darwin")
	path, err := setup.ResolveMCPPath(setup.ClientCodex, setup.ScopeGlobal, "", env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := `# User codex config
model = "o3"

[mcp_servers.other]
command = "other-mcp"
args = []

[mcp_servers.mcp-anything]
command = "/old/path/mcp-anything"
args = ["mcp"]

[features]
enabled = true
`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := setup.ConfigureMCP(setup.MCPOptions{
		Client:  setup.ClientCodex,
		Command: "/usr/local/bin/mcp-anything",
		Env:     env,
	})
	if err != nil {
		t.Fatalf("ConfigureMCP codex: %v", err)
	}
	if res.Status != "updated" || res.Format != "toml" {
		t.Fatalf("unexpected codex result: %+v", res)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(raw)
	if !strings.Contains(content, `command = "/usr/local/bin/mcp-anything"`) {
		t.Fatalf("expected updated command in TOML:\n%s", content)
	}
	if strings.Contains(content, "/old/path/mcp-anything") {
		t.Fatalf("expected old command to be replaced:\n%s", content)
	}
	if !strings.Contains(content, "[mcp_servers.other]") || !strings.Contains(content, "[features]") {
		t.Fatalf("expected sibling TOML sections to be preserved:\n%s", content)
	}
}

func TestConfigureMCP_HTTPURLAndOpenCodeAndVSCode(t *testing.T) {
	env := testEnv(t, "darwin")

	// OpenCode HTTP
	ocRes, err := setup.ConfigureMCP(setup.MCPOptions{
		Client: setup.ClientOpenCode,
		Scope:  setup.ScopeLocal,
		URL:    "http://127.0.0.1:3001/mcp",
		DryRun: true,
		Env:    env,
	})
	if err != nil {
		t.Fatalf("opencode http dry-run: %v", err)
	}
	if ocRes.Transport != "http" || !strings.Contains(ocRes.Preview, `"type": "remote"`) {
		t.Fatalf("unexpected opencode HTTP preview:\n%s", ocRes.Preview)
	}

	// VS Code stdio local
	vsRes, err := setup.ConfigureMCP(setup.MCPOptions{
		Client: setup.ClientVSCode,
		DryRun: true,
		Env:    env,
	})
	if err != nil {
		t.Fatalf("vscode dry-run: %v", err)
	}
	if !strings.HasSuffix(vsRes.Path, filepath.Join(".vscode", "mcp.json")) || !strings.Contains(vsRes.Preview, `"servers"`) {
		t.Fatalf("unexpected vscode result: path=%s preview=\n%s", vsRes.Path, vsRes.Preview)
	}
}
