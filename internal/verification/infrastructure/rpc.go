package infrastructure

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

const (
	mcpProtocolVersion = "2025-03-26"
	verifyClientName   = "mcp-anything-verify"
	verifyClientVer    = "1.0.0"
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int   `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type initializeParams struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    map[string]any `json:"capabilities"`
	ClientInfo      clientInfo     `json:"clientInfo"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func encodeInitializeRequest(id int) ([]byte, error) {
	return json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  "initialize",
		Params: initializeParams{
			ProtocolVersion: mcpProtocolVersion,
			Capabilities:    map[string]any{},
			ClientInfo:      clientInfo{Name: verifyClientName, Version: verifyClientVer},
		},
	})
}

func encodeInitializedNotification() ([]byte, error) {
	return json.Marshal(rpcNotification{
		JSONRPC: "2.0",
		Method:  "notifications/initialized",
	})
}

func encodeToolsListRequest(id int) ([]byte, error) {
	return json.Marshal(rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  "tools/list",
		Params:  map[string]any{},
	})
}

// responseIDMatches acepta ids numéricos o string (JSON-RPC permite ambos).
func responseIDMatches(raw json.RawMessage, want int) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	if trimmed == strconv.Itoa(want) {
		return true
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		return asString == strconv.Itoa(want)
	}
	var asNumber float64
	if err := json.Unmarshal(raw, &asNumber); err == nil {
		return asNumber == float64(want)
	}
	return false
}

// findRPCResponse busca la respuesta con el id pedido; convierte rpcError en error Go.
func findRPCResponse(responses []rpcResponse, id int) (rpcResponse, error) {
	for _, resp := range responses {
		if !responseIDMatches(resp.ID, id) {
			continue
		}
		if resp.Error != nil {
			return rpcResponse{}, resp.Error
		}
		return resp, nil
	}
	return rpcResponse{}, fmt.Errorf("no se recibió respuesta JSON-RPC para id %d", id)
}

// parseSSEData extrae los payloads `data:` de un cuerpo text/event-stream.
// Soporta data multilínea (se une con "\n"), comentarios `:` y delimitadores en blanco.
func parseSSEData(body []byte) [][]byte {
	normalized := strings.ReplaceAll(string(body), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	var out [][]byte
	var dataLines []string
	flush := func() {
		if len(dataLines) > 0 {
			out = append(out, []byte(strings.Join(dataLines, "\n")))
			dataLines = nil
		}
	}
	for _, line := range lines {
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field := line
		value := ""
		if idx := strings.IndexByte(line, ':'); idx >= 0 {
			field = line[:idx]
			value = line[idx+1:]
			if strings.HasPrefix(value, " ") {
				value = value[1:]
			}
		}
		if field == "data" {
			dataLines = append(dataLines, value)
		}
	}
	flush()
	return out
}

// decodeRPCResponses decodifica respuestas JSON-RPC desde JSON plano, batch o SSE.
func decodeRPCResponses(body []byte, contentType string) ([]rpcResponse, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return nil, nil
	}

	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		payloads := parseSSEData(body)
		var out []rpcResponse
		for _, payload := range payloads {
			raw := strings.TrimSpace(string(payload))
			if raw == "" || raw == "[DONE]" {
				continue
			}
			parsed, err := decodeRPCJSON([]byte(raw))
			if err != nil {
				return nil, fmt.Errorf("payload SSE inválido: %w", err)
			}
			out = append(out, parsed...)
		}
		return out, nil
	}

	return decodeRPCJSON([]byte(trimmed))
}

func decodeRPCJSON(raw []byte) ([]rpcResponse, error) {
	if len(raw) > 0 && raw[0] == '[' {
		var batch []rpcResponse
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, fmt.Errorf("respuesta JSON-RPC batch inválida: %w", err)
		}
		return batch, nil
	}
	var single rpcResponse
	if err := json.Unmarshal(raw, &single); err != nil {
		return nil, fmt.Errorf("respuesta JSON-RPC inválida: %w", err)
	}
	return []rpcResponse{single}, nil
}

type initializeResultPayload struct {
	ProtocolVersion string            `json:"protocolVersion"`
	ServerInfo      serverInfoPayload `json:"serverInfo"`
	Instructions    string            `json:"instructions"`
}

type serverInfoPayload struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description"`
	WebsiteURL  string `json:"websiteUrl"`
}

func decodeInitializeResult(raw json.RawMessage) (domain.ServerInfo, string, error) {
	var payload initializeResultPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return domain.ServerInfo{}, "", fmt.Errorf("resultado initialize inválido: %w", err)
	}
	return domain.ServerInfo{
		Name:        payload.ServerInfo.Name,
		Version:     payload.ServerInfo.Version,
		Title:       payload.ServerInfo.Title,
		Description: payload.ServerInfo.Description,
		WebsiteURL:  payload.ServerInfo.WebsiteURL,
	}, payload.Instructions, nil
}

type toolsListResultPayload struct {
	Tools []struct {
		Name string `json:"name"`
	} `json:"tools"`
}

func decodeToolsListResult(raw json.RawMessage) ([]string, error) {
	var payload toolsListResultPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("resultado tools/list inválido: %w", err)
	}
	names := make([]string, 0, len(payload.Tools))
	for _, t := range payload.Tools {
		names = append(names, t.Name)
	}
	return names, nil
}

var listeningURLPattern = regexp.MustCompile(`MCP Streamable HTTP listening on (https?://[^\s]+)`)

// extractListeningURL extrae la URL anunciada por el transporte HTTP en stderr.
func extractListeningURL(line string) (string, bool) {
	match := listeningURLPattern.FindStringSubmatch(line)
	if len(match) < 2 {
		return "", false
	}
	return strings.TrimSpace(match[1]), true
}
