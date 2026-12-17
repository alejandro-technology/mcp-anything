// Package setup implementa la instalación offline de la skill oficial y la
// configuración determinista (merge no destructivo) del servidor MCP de
// mcp-anything en clientes de agentes soportados.
package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Client identifica un cliente/harness MCP soportado por `mcp-anything setup`.
type Client string

const (
	ClientAntigravity   Client = "antigravity"
	ClientClaudeCode    Client = "claude-code"
	ClientClaudeDesktop Client = "claude-desktop"
	ClientCodex         Client = "codex"
	ClientOpenCode      Client = "opencode"
	ClientVSCode        Client = "vscode"
)

// SupportedClients devuelve la lista ordenada de clientes soportados.
func SupportedClients() []Client {
	return []Client{
		ClientAntigravity,
		ClientClaudeCode,
		ClientClaudeDesktop,
		ClientCodex,
		ClientOpenCode,
		ClientVSCode,
	}
}

// Valid indica si el cliente es uno de los soportados.
func (c Client) Valid() bool {
	switch c {
	case ClientAntigravity, ClientClaudeCode, ClientClaudeDesktop, ClientCodex, ClientOpenCode, ClientVSCode:
		return true
	}
	return false
}

// ParseClient normaliza y valida un identificador de cliente.
func ParseClient(raw string) (Client, error) {
	c := Client(strings.ToLower(strings.TrimSpace(raw)))
	if !c.Valid() {
		return "", fmt.Errorf("cliente %q no soportado (valores: antigravity | claude-code | claude-desktop | codex | opencode | vscode)", raw)
	}
	return c, nil
}

// Scope indica si la instalación/configuración es local al proyecto o global del usuario.
type Scope string

const (
	ScopeLocal  Scope = "local"
	ScopeGlobal Scope = "global"
)

// Valid indica si el scope es válido.
func (s Scope) Valid() bool {
	return s == ScopeLocal || s == ScopeGlobal
}

// Env agrupa rutas del sistema para facilitar pruebas deterministas sin tocar el HOME real.
type Env struct {
	HomeDir    string
	WorkDir    string
	GOOS       string
	AppDataDir string // Windows %APPDATA%
}

// DefaultEnv resuelve las rutas reales del sistema operativo actual.
func DefaultEnv() (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, fmt.Errorf("no se pudo determinar HOME: %w", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		return Env{}, fmt.Errorf("no se pudo determinar el directorio actual: %w", err)
	}
	return Env{
		HomeDir:    home,
		WorkDir:    wd,
		GOOS:       runtime.GOOS,
		AppDataDir: os.Getenv("APPDATA"),
	}, nil
}

// DefaultMCPScope devuelve el scope recomendado para configurar MCP en cada cliente.
func DefaultMCPScope(client Client) Scope {
	if client == ClientVSCode {
		return ScopeLocal
	}
	return ScopeGlobal
}

// ResolveSkillPath devuelve la ruta destino de SKILL.md para el cliente y scope indicados.
// Si client está vacío usa el estándar multi-agente `.agents/skills/mcp-anything/SKILL.md`.
func ResolveSkillPath(client Client, scope Scope, overridePath string, env Env) (string, error) {
	if p := strings.TrimSpace(overridePath); p != "" {
		return filepath.Clean(p), nil
	}
	if !scope.Valid() {
		return "", fmt.Errorf("scope inválido %q (valores: local | global)", scope)
	}
	if client != "" && !client.Valid() {
		return "", fmt.Errorf("cliente %q no soportado", client)
	}

	base := env.WorkDir
	if scope == ScopeGlobal {
		base = env.HomeDir
	}

	switch client {
	case "", ClientCodex:
		return filepath.Join(base, ".agents", "skills", "mcp-anything", "SKILL.md"), nil
	case ClientAntigravity:
		if scope == ScopeGlobal {
			return filepath.Join(env.HomeDir, ".agents", "skills", "mcp-anything", "SKILL.md"), nil
		}
		return filepath.Join(env.WorkDir, ".agents", "skills", "mcp-anything", "SKILL.md"), nil
	case ClientClaudeCode:
		return filepath.Join(base, ".claude", "skills", "mcp-anything", "SKILL.md"), nil
	case ClientClaudeDesktop:
		if scope == ScopeLocal {
			return "", fmt.Errorf("claude-desktop no soporta skills locales por proyecto; usa --global o --path")
		}
		return filepath.Join(env.HomeDir, ".claude", "skills", "mcp-anything", "SKILL.md"), nil
	case ClientOpenCode:
		if scope == ScopeGlobal {
			return filepath.Join(env.HomeDir, ".config", "opencode", "skills", "mcp-anything", "SKILL.md"), nil
		}
		return filepath.Join(env.WorkDir, ".opencode", "skills", "mcp-anything", "SKILL.md"), nil
	case ClientVSCode:
		if scope == ScopeGlobal {
			return filepath.Join(env.HomeDir, ".agents", "skills", "mcp-anything", "SKILL.md"), nil
		}
		return filepath.Join(env.WorkDir, ".github", "skills", "mcp-anything", "SKILL.md"), nil
	default:
		return filepath.Join(base, ".agents", "skills", "mcp-anything", "SKILL.md"), nil
	}
}

// ResolveMCPPath devuelve la ruta del archivo de configuración MCP para el cliente y scope indicados.
func ResolveMCPPath(client Client, scope Scope, overridePath string, env Env) (string, error) {
	if p := strings.TrimSpace(overridePath); p != "" {
		return filepath.Clean(p), nil
	}
	if !client.Valid() {
		return "", fmt.Errorf("cliente %q no soportado", client)
	}
	if !scope.Valid() {
		return "", fmt.Errorf("scope inválido %q (valores: local | global)", scope)
	}

	switch client {
	case ClientAntigravity:
		if scope == ScopeLocal {
			return "", fmt.Errorf("antigravity usa configuración MCP global (~/.gemini/config/mcp_config.json); usa --global o --path")
		}
		return filepath.Join(env.HomeDir, ".gemini", "config", "mcp_config.json"), nil

	case ClientClaudeCode:
		if scope == ScopeLocal {
			return filepath.Join(env.WorkDir, ".mcp.json"), nil
		}
		return filepath.Join(env.HomeDir, ".claude.json"), nil

	case ClientClaudeDesktop:
		if scope == ScopeLocal {
			return "", fmt.Errorf("claude-desktop solo soporta configuración MCP global; usa --global o --path")
		}
		switch env.GOOS {
		case "darwin":
			return filepath.Join(env.HomeDir, "Library", "Application Support", "Claude", "claude_desktop_config.json"), nil
		case "windows":
			appData := strings.TrimSpace(env.AppDataDir)
			if appData == "" {
				appData = filepath.Join(env.HomeDir, "AppData", "Roaming")
			}
			return filepath.Join(appData, "Claude", "claude_desktop_config.json"), nil
		default:
			return filepath.Join(env.HomeDir, ".config", "Claude", "claude_desktop_config.json"), nil
		}

	case ClientCodex:
		if scope == ScopeLocal {
			return filepath.Join(env.WorkDir, ".codex", "config.toml"), nil
		}
		return filepath.Join(env.HomeDir, ".codex", "config.toml"), nil

	case ClientOpenCode:
		if scope == ScopeLocal {
			return filepath.Join(env.WorkDir, "opencode.json"), nil
		}
		return filepath.Join(env.HomeDir, ".config", "opencode", "opencode.json"), nil

	case ClientVSCode:
		if scope == ScopeLocal {
			return filepath.Join(env.WorkDir, ".vscode", "mcp.json"), nil
		}
		switch env.GOOS {
		case "darwin":
			return filepath.Join(env.HomeDir, "Library", "Application Support", "Code", "User", "mcp.json"), nil
		case "windows":
			appData := strings.TrimSpace(env.AppDataDir)
			if appData == "" {
				appData = filepath.Join(env.HomeDir, "AppData", "Roaming")
			}
			return filepath.Join(appData, "Code", "User", "mcp.json"), nil
		default:
			return filepath.Join(env.HomeDir, ".config", "Code", "User", "mcp.json"), nil
		}
	default:
		return "", fmt.Errorf("cliente %q no soportado", client)
	}
}
