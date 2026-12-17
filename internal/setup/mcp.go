package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const serverKey = "mcp-anything"

// MCPOptions configura el registro de mcp-anything como servidor MCP en un cliente.
type MCPOptions struct {
	Client       Client
	Scope        Scope  // vacío = DefaultMCPScope(Client)
	Command      string // default: "mcp-anything"
	URL          string // opcional: si se indica, configura transporte Streamable HTTP en lugar de stdio
	OverridePath string
	DryRun       bool
	Env          Env
}

// MCPResult describe el resultado de configurar el servidor MCP en un cliente.
type MCPResult struct {
	Client          Client `json:"client"`
	Scope           Scope  `json:"scope"`
	Path            string `json:"path"`
	Format          string `json:"format"` // json | toml
	Transport       string `json:"transport"`
	Status          string `json:"status"` // created | updated | unchanged | would_create | would_update
	DryRun          bool   `json:"dryRun"`
	RestartRequired bool   `json:"restartRequired"`
	RestartHint     string `json:"restartHint"`
	Preview         string `json:"preview,omitempty"`
}

// ConfigureMCP registra o actualiza `mcp-anything` en la configuración del cliente
// realizando un merge no destructivo.
func ConfigureMCP(opts MCPOptions) (MCPResult, error) {
	if !opts.Client.Valid() {
		return MCPResult{}, fmt.Errorf("cliente %q no soportado", opts.Client)
	}
	scope := opts.Scope
	if scope == "" {
		scope = DefaultMCPScope(opts.Client)
	}
	targetPath, err := ResolveMCPPath(opts.Client, scope, opts.OverridePath, opts.Env)
	if err != nil {
		return MCPResult{}, err
	}

	cmd := strings.TrimSpace(opts.Command)
	if cmd == "" {
		cmd = "mcp-anything"
	}
	remoteURL := strings.TrimSpace(opts.URL)
	transport := "stdio"
	if remoteURL != "" {
		transport = "http"
	}

	existing, readErr := os.ReadFile(targetPath)
	existed := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return MCPResult{}, fmt.Errorf("no se pudo leer %s: %w", targetPath, readErr)
	}

	format := "json"
	var updated []byte
	if opts.Client == ClientCodex {
		format = "toml"
		updated = mergeCodexTOML(existing, cmd, remoteURL)
	} else {
		updated, err = mergeJSONConfig(opts.Client, existing, cmd, remoteURL)
		if err != nil {
			return MCPResult{}, fmt.Errorf("error actualizando %s: %w", targetPath, err)
		}
	}

	restartHint := fmt.Sprintf("Reinicia o recarga %s para activar el servidor MCP 'mcp-anything'.", opts.Client)

	if existed && bytes.Equal(existing, updated) {
		return MCPResult{
			Client:          opts.Client,
			Scope:           scope,
			Path:            targetPath,
			Format:          format,
			Transport:       transport,
			Status:          "unchanged",
			DryRun:          opts.DryRun,
			RestartRequired: true,
			RestartHint:     restartHint,
		}, nil
	}

	if opts.DryRun {
		status := "would_create"
		if existed {
			status = "would_update"
		}
		return MCPResult{
			Client:          opts.Client,
			Scope:           scope,
			Path:            targetPath,
			Format:          format,
			Transport:       transport,
			Status:          status,
			DryRun:          true,
			RestartRequired: true,
			RestartHint:     restartHint,
			Preview:         string(updated),
		}, nil
	}

	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return MCPResult{}, fmt.Errorf("no se pudo crear el directorio %s: %w", filepath.Dir(targetPath), err)
	}
	if err := os.WriteFile(targetPath, updated, 0o644); err != nil {
		return MCPResult{}, fmt.Errorf("no se pudo escribir %s: %w", targetPath, err)
	}

	status := "created"
	if existed {
		status = "updated"
	}
	return MCPResult{
		Client:          opts.Client,
		Scope:           scope,
		Path:            targetPath,
		Format:          format,
		Transport:       transport,
		Status:          status,
		DryRun:          false,
		RestartRequired: true,
		RestartHint:     restartHint,
	}, nil
}

func mergeJSONConfig(client Client, existing []byte, command, remoteURL string) ([]byte, error) {
	root := map[string]any{}
	if len(bytes.TrimSpace(existing)) > 0 {
		if err := json.Unmarshal(existing, &root); err != nil {
			return nil, fmt.Errorf("JSON inválido existente: %w", err)
		}
	}

	switch client {
	case ClientAntigravity, ClientClaudeCode, ClientClaudeDesktop:
		servers := ensureObject(root, "mcpServers")
		if remoteURL != "" {
			if client == ClientClaudeCode {
				servers[serverKey] = map[string]any{
					"type": "http",
					"url":  remoteURL,
				}
			} else {
				servers[serverKey] = map[string]any{
					"url": remoteURL,
				}
			}
		} else {
			servers[serverKey] = map[string]any{
				"command": command,
				"args":    []string{"mcp"},
			}
		}

	case ClientVSCode:
		servers := ensureObject(root, "servers")
		if remoteURL != "" {
			servers[serverKey] = map[string]any{
				"type": "http",
				"url":  remoteURL,
			}
		} else {
			servers[serverKey] = map[string]any{
				"type":    "stdio",
				"command": command,
				"args":    []string{"mcp"},
			}
		}

	case ClientOpenCode:
		mcpObj := ensureObject(root, "mcp")
		target := mcpObj
		if nested, ok := mcpObj["servers"].(map[string]any); ok {
			target = nested
		}
		if remoteURL != "" {
			target[serverKey] = map[string]any{
				"type":    "remote",
				"url":     remoteURL,
				"enabled": true,
			}
		} else {
			target[serverKey] = map[string]any{
				"type":    "local",
				"command": []string{command, "mcp"},
				"enabled": true,
			}
		}

	default:
		return nil, fmt.Errorf("cliente JSON no soportado: %s", client)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(root); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ensureObject(parent map[string]any, key string) map[string]any {
	if existing, ok := parent[key].(map[string]any); ok {
		return existing
	}
	m := map[string]any{}
	parent[key] = m
	return m
}

func mergeCodexTOML(existing []byte, command, remoteURL string) []byte {
	var block strings.Builder
	block.WriteString("[mcp_servers.mcp-anything]\n")
	if remoteURL != "" {
		fmt.Fprintf(&block, "url = %q\n", remoteURL)
	} else {
		fmt.Fprintf(&block, "command = %q\n", command)
		block.WriteString("args = [\"mcp\"]\n")
	}
	newSection := block.String()

	text := strings.ReplaceAll(string(existing), "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return []byte(newSection)
	}

	lines := strings.Split(text, "\n")
	start := -1
	end := len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "[mcp_servers.mcp-anything]" || trimmed == `[mcp_servers."mcp-anything"]` {
			start = i
			continue
		}
		if start != -1 && strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			end = i
			break
		}
	}

	if start != -1 {
		prefix := strings.Join(lines[:start], "\n")
		suffix := strings.Join(lines[end:], "\n")
		var out strings.Builder
		if prefix != "" {
			out.WriteString(strings.TrimRight(prefix, "\n"))
			out.WriteString("\n\n")
		}
		out.WriteString(newSection)
		if strings.TrimSpace(suffix) != "" {
			out.WriteString("\n")
			out.WriteString(strings.TrimLeft(suffix, "\n"))
			if !strings.HasSuffix(suffix, "\n") {
				out.WriteString("\n")
			}
		}
		return []byte(out.String())
	}

	trimmed := strings.TrimRight(text, "\n")
	return []byte(trimmed + "\n\n" + newSection)
}
