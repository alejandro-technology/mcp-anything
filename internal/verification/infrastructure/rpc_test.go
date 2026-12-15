package infrastructure

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseSSEData(t *testing.T) {
	body := strings.Join([]string{
		": comentario",
		"event: message",
		`data: {"jsonrpc":"2.0","id":1,"result":{"ok":true}}`,
		"",
		`data: {"jsonrpc":"2.0",`,
		`data: "id":2,`,
		`data: "result":{"tools":[]}}`,
		"",
		"data: [DONE]",
		"",
	}, "\n")

	payloads := parseSSEData([]byte(body))
	if len(payloads) != 3 {
		t.Fatalf("expected 3 data payloads, got %d: %q", len(payloads), payloads)
	}
	if !strings.Contains(string(payloads[1]), `"id":2`) {
		t.Fatalf("unexpected multiline payload: %s", payloads[1])
	}

	var resp rpcResponse
	if err := json.Unmarshal(payloads[0], &resp); err != nil {
		t.Fatalf("first payload should be valid JSON: %v", err)
	}
	if !responseIDMatches(resp.ID, 1) {
		t.Fatalf("expected id 1, got %s", resp.ID)
	}
}

func TestDecodeRPCResponsesJSONAndSSE(t *testing.T) {
	jsonResp, err := decodeRPCResponses([]byte(`{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"x"}}}`), "application/json; charset=utf-8")
	if err != nil {
		t.Fatalf("json decode: %v", err)
	}
	if len(jsonResp) != 1 {
		t.Fatalf("expected 1 json response, got %d", len(jsonResp))
	}

	batch, err := decodeRPCResponses([]byte(`[{"jsonrpc":"2.0","id":"1","result":{}},{"jsonrpc":"2.0","id":2,"result":{}}]`), "application/json")
	if err != nil {
		t.Fatalf("batch decode: %v", err)
	}
	if len(batch) != 2 {
		t.Fatalf("expected 2 batch responses, got %d", len(batch))
	}
	if !responseIDMatches(batch[0].ID, 1) || !responseIDMatches(batch[1].ID, 2) {
		t.Fatalf("unexpected ids: %s %s", batch[0].ID, batch[1].ID)
	}

	sseBody := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"a\"}]}}\n\n"
	sseResp, err := decodeRPCResponses([]byte(sseBody), "text/event-stream")
	if err != nil {
		t.Fatalf("sse decode: %v", err)
	}
	if len(sseResp) != 1 {
		t.Fatalf("expected 1 sse response, got %d", len(sseResp))
	}
	found, err := findRPCResponse(sseResp, 2)
	if err != nil {
		t.Fatalf("find response: %v", err)
	}
	tools, err := decodeToolsListResult(found.Result)
	if err != nil {
		t.Fatalf("decode tools: %v", err)
	}
	if len(tools) != 1 || tools[0] != "a" {
		t.Fatalf("unexpected tools: %v", tools)
	}
}

func TestDecodeRPCResponsesErrorsAndEmpty(t *testing.T) {
	empty, err := decodeRPCResponses([]byte("   \n"), "application/json")
	if err != nil {
		t.Fatalf("empty body should not error: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected no responses, got %d", len(empty))
	}

	if _, err := decodeRPCResponses([]byte("{bad"), "application/json"); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
	if _, err := decodeRPCResponses([]byte("data: {bad\n\n"), "text/event-stream"); err == nil {
		t.Fatal("expected error for malformed SSE payload")
	}

	resps, err := decodeRPCResponses([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"boom"}}`), "application/json")
	if err != nil {
		t.Fatalf("decode error response: %v", err)
	}
	if _, err := findRPCResponse(resps, 1); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected rpc error boom, got %v", err)
	}
	if _, err := findRPCResponse(resps, 99); err == nil {
		t.Fatal("expected missing id error")
	}
}

func TestDecodeInitializeResult(t *testing.T) {
	raw := json.RawMessage(`{"protocolVersion":"2025-03-26","serverInfo":{"name":"demo","version":"1.0.0","title":"Demo","description":"desc","websiteUrl":"https://example.com"},"instructions":"hola"}`)
	info, instructions, err := decodeInitializeResult(raw)
	if err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	if info.Name != "demo" || info.Version != "1.0.0" || info.Title != "Demo" || info.Description != "desc" || info.WebsiteURL != "https://example.com" {
		t.Fatalf("unexpected server info: %+v", info)
	}
	if instructions != "hola" {
		t.Fatalf("unexpected instructions: %q", instructions)
	}

	if _, _, err := decodeInitializeResult(json.RawMessage(`not-json`)); err == nil {
		t.Fatal("expected error for invalid initialize result")
	}
}

func TestExtractListeningURL(t *testing.T) {
	cases := []struct {
		line string
		want string
		ok   bool
	}{
		{"MCP Streamable HTTP listening on http://127.0.0.1:43210/mcp\n", "http://127.0.0.1:43210/mcp", true},
		{"MCP Streamable HTTP listening on http://[::1]:3001/mcp", "http://[::1]:3001/mcp", true},
		{"other log line http://127.0.0.1:1/mcp", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := extractListeningURL(tc.line)
		if ok != tc.ok || got != tc.want {
			t.Errorf("extractListeningURL(%q) = (%q, %v), want (%q, %v)", tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

func TestMergeEnvOverrides(t *testing.T) {
	merged := mergeEnv([]string{"A=1", "B=2"}, map[string]string{"B": "overridden", "C": "3"})
	want := []string{"A=1", "B=overridden", "C=3"}
	if len(merged) != len(want) {
		t.Fatalf("unexpected merged env: %v", merged)
	}
	for i := range want {
		if merged[i] != want[i] {
			t.Fatalf("merged env[%d] = %q, want %q", i, merged[i], want[i])
		}
	}
}
