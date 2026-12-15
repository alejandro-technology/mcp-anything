package infrastructure

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

const maxHTTPResponseBytes = 8 * 1024 * 1024

// HTTPHandshakeChecker lanza el servidor con Streamable HTTP en un puerto
// efímero y ejecuta initialize -> notifications/initialized -> tools/list.
type HTTPHandshakeChecker struct{}

// NewHTTPHandshakeChecker construye el checker de handshake Streamable HTTP.
func NewHTTPHandshakeChecker() *HTTPHandshakeChecker { return &HTTPHandshakeChecker{} }

func (c *HTTPHandshakeChecker) Transport() string { return "http" }

func (c *HTTPHandshakeChecker) Check(ctx context.Context, projectDir string, apiBaseURL string) (domain.HandshakeResult, error) {
	start := time.Now()
	result := domain.HandshakeResult{Transport: "http"}

	finishError := func(err error) (domain.HandshakeResult, error) {
		result.Passed = false
		result.Error = err.Error()
		result.DurationMs = time.Since(start).Milliseconds()
		return result, err
	}

	ctx, cancel := withDefaultTimeout(ctx, defaultHandshakeTimeout)
	defer cancel()

	entry := filepath.Join(projectDir, "dist", "index.js")
	if _, err := os.Stat(entry); err != nil {
		return finishError(fmt.Errorf("dist/index.js no encontrado en %s (ejecuta el build antes del handshake HTTP)", projectDir))
	}

	baseURL := strings.TrimSpace(apiBaseURL)
	if baseURL == "" {
		baseURL = "http://127.0.0.1:1"
	}

	cmd := exec.Command("node", "dist/index.js")
	cmd.Dir = projectDir
	cmd.Env = mergeEnv(os.Environ(), map[string]string{
		"MCP_TRANSPORT": "http",
		"MCP_HOST":      "127.0.0.1",
		"MCP_PORT":      "0",
		"API_BASE_URL":  baseURL,
	})

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return finishError(fmt.Errorf("no se pudo abrir stdout del servidor HTTP: %w", err))
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return finishError(fmt.Errorf("no se pudo abrir stderr del servidor HTTP: %w", err))
	}

	if err := cmd.Start(); err != nil {
		return finishError(fmt.Errorf("no se pudo iniciar el servidor HTTP: %w", err))
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	defer stopProcess(cmd, done, nil)

	go func() {
		_, _ = io.Copy(io.Discard, stdout)
	}()

	stderrBuf := newLockedBuffer(64 * 1024)
	listenURLCh := make(chan string, 1)
	var urlOnce sync.Once
	go func() {
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			stderrBuf.Write([]byte(line + "\n"))
			if u, ok := extractListeningURL(line); ok {
				urlOnce.Do(func() { listenURLCh <- u })
			}
		}
	}()

	var endpoint string
	select {
	case endpoint = <-listenURLCh:
	case <-ctx.Done():
		return finishError(fmt.Errorf("timeout esperando la URL del servidor HTTP: %w", ctx.Err()))
	case <-done:
		select {
		case endpoint = <-listenURLCh:
		default:
			return finishError(fmt.Errorf("el servidor HTTP terminó antes de anunciar su URL: %v: %s",
				waitErrValue(done, &waitErr), strings.TrimSpace(stderrBuf.String())))
		}
	}

	client := &http.Client{}

	postRPC := func(payload []byte, sessionID string) (int, http.Header, []byte, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if reqErr != nil {
			return 0, nil, nil, reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			return 0, nil, nil, doErr
		}
		defer resp.Body.Close()
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseBytes))
		if readErr != nil {
			return resp.StatusCode, resp.Header, nil, readErr
		}
		return resp.StatusCode, resp.Header, body, nil
	}

	initReq, err := encodeInitializeRequest(1)
	if err != nil {
		return finishError(err)
	}
	status, header, body, err := postRPC(initReq, "")
	if err != nil {
		return finishError(fmt.Errorf("POST initialize falló: %w", err))
	}
	if status < 200 || status >= 300 {
		return finishError(fmt.Errorf("POST initialize devolvió HTTP %d: %s", status, strings.TrimSpace(string(body))))
	}
	sessionID := header.Get("Mcp-Session-Id")
	responses, err := decodeRPCResponses(body, header.Get("Content-Type"))
	if err != nil {
		return finishError(fmt.Errorf("initialize HTTP inválido: %w", err))
	}
	initResp, err := findRPCResponse(responses, 1)
	if err != nil {
		return finishError(fmt.Errorf("initialize HTTP falló: %w", err))
	}
	serverInfo, instructions, err := decodeInitializeResult(initResp.Result)
	if err != nil {
		return finishError(err)
	}

	notif, err := encodeInitializedNotification()
	if err != nil {
		return finishError(err)
	}
	status, _, body, err = postRPC(notif, sessionID)
	if err != nil {
		return finishError(fmt.Errorf("POST notifications/initialized falló: %w", err))
	}
	if status < 200 || status >= 300 {
		return finishError(fmt.Errorf("POST notifications/initialized devolvió HTTP %d: %s", status, strings.TrimSpace(string(body))))
	}

	toolsReq, err := encodeToolsListRequest(2)
	if err != nil {
		return finishError(err)
	}
	status, header, body, err = postRPC(toolsReq, sessionID)
	if err != nil {
		return finishError(fmt.Errorf("POST tools/list falló: %w", err))
	}
	if status < 200 || status >= 300 {
		return finishError(fmt.Errorf("POST tools/list devolvió HTTP %d: %s", status, strings.TrimSpace(string(body))))
	}
	responses, err = decodeRPCResponses(body, header.Get("Content-Type"))
	if err != nil {
		return finishError(fmt.Errorf("tools/list HTTP inválido: %w", err))
	}
	toolsResp, err := findRPCResponse(responses, 2)
	if err != nil {
		return finishError(fmt.Errorf("tools/list HTTP falló: %w", err))
	}
	tools, err := decodeToolsListResult(toolsResp.Result)
	if err != nil {
		return finishError(err)
	}

	if sessionID != "" {
		deleteBestEffort(ctx, client, endpoint, sessionID)
	}

	result.Passed = true
	result.ServerInfo = serverInfo
	result.Instructions = instructions
	result.Tools = tools
	result.DurationMs = time.Since(start).Milliseconds()
	return result, nil
}

func deleteBestEffort(ctx context.Context, client *http.Client, endpoint string, sessionID string) {
	deleteCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(deleteCtx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set("Mcp-Session-Id", sessionID)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}
