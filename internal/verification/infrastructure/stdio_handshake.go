package infrastructure

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

// StdioHandshakeChecker lanza el servidor MCP por stdio y ejecuta
// initialize -> notifications/initialized -> tools/list.
type StdioHandshakeChecker struct{}

// NewStdioHandshakeChecker construye el checker de handshake stdio.
func NewStdioHandshakeChecker() *StdioHandshakeChecker { return &StdioHandshakeChecker{} }

func (c *StdioHandshakeChecker) Transport() string { return "stdio" }

func (c *StdioHandshakeChecker) Check(ctx context.Context, projectDir string, apiBaseURL string) (domain.HandshakeResult, error) {
	start := time.Now()
	result := domain.HandshakeResult{Transport: "stdio"}

	finishError := func(err error) (domain.HandshakeResult, error) {
		result.Passed = false
		result.Error = err.Error()
		result.DurationMs = time.Since(start).Milliseconds()
		return result, err
	}

	ctx, cancel := withDefaultTimeout(ctx, defaultHandshakeTimeout)
	defer cancel()

	baseURL := strings.TrimSpace(apiBaseURL)
	if baseURL == "" {
		baseURL = "http://127.0.0.1:1"
	}

	command := "node"
	args := []string{"dist/index.js"}
	if _, err := os.Stat(filepath.Join(projectDir, "dist", "index.js")); err != nil {
		command = "npx"
		args = []string{"tsx", "src/index.ts"}
	}

	cmd := exec.Command(command, args...)
	cmd.Dir = projectDir
	cmd.Env = mergeEnv(os.Environ(), map[string]string{
		"MCP_TRANSPORT": "stdio",
		"API_BASE_URL":  baseURL,
	})

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return finishError(fmt.Errorf("no se pudo abrir stdin del servidor stdio: %w", err))
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return finishError(fmt.Errorf("no se pudo abrir stdout del servidor stdio: %w", err))
	}
	stderr := newLockedBuffer(64 * 1024)
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return finishError(fmt.Errorf("no se pudo iniciar el servidor stdio (%s %s): %w", command, strings.Join(args, " "), err))
	}

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	defer stopProcess(cmd, done, stdin)

	lines := make(chan []byte, 64)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(stdout, 1024*1024)
		for {
			line, readErr := reader.ReadBytes('\n')
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				select {
				case lines <- trimmed:
				case <-done:
					return
				case <-ctx.Done():
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}()

	writeLine := func(payload []byte) error {
		_, wErr := stdin.Write(append(append([]byte(nil), payload...), '\n'))
		return wErr
	}

	initReq, err := encodeInitializeRequest(1)
	if err != nil {
		return finishError(err)
	}
	if err := writeLine(initReq); err != nil {
		return finishError(fmt.Errorf("no se pudo enviar initialize: %w", err))
	}
	initResp, err := readStdioResponse(ctx, 1, lines, done, &waitErr, stderr)
	if err != nil {
		return finishError(fmt.Errorf("initialize stdio falló: %w", err))
	}
	serverInfo, instructions, err := decodeInitializeResult(initResp.Result)
	if err != nil {
		return finishError(err)
	}

	notif, err := encodeInitializedNotification()
	if err != nil {
		return finishError(err)
	}
	if err := writeLine(notif); err != nil {
		return finishError(fmt.Errorf("no se pudo enviar notifications/initialized: %w", err))
	}

	toolsReq, err := encodeToolsListRequest(2)
	if err != nil {
		return finishError(err)
	}
	if err := writeLine(toolsReq); err != nil {
		return finishError(fmt.Errorf("no se pudo enviar tools/list: %w", err))
	}
	toolsResp, err := readStdioResponse(ctx, 2, lines, done, &waitErr, stderr)
	if err != nil {
		return finishError(fmt.Errorf("tools/list stdio falló: %w", err))
	}
	tools, err := decodeToolsListResult(toolsResp.Result)
	if err != nil {
		return finishError(err)
	}

	result.Passed = true
	result.ServerInfo = serverInfo
	result.Instructions = instructions
	result.Tools = tools
	result.DurationMs = time.Since(start).Milliseconds()
	return result, nil
}

func readStdioResponse(
	ctx context.Context,
	id int,
	lines <-chan []byte,
	done <-chan struct{},
	waitErr *error,
	stderr *lockedBuffer,
) (rpcResponse, error) {
	parseLine := func(line []byte) (rpcResponse, bool, error) {
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			return rpcResponse{}, false, nil
		}
		trimmedID := bytes.TrimSpace(resp.ID)
		if len(trimmedID) == 0 || string(trimmedID) == "null" {
			return rpcResponse{}, false, nil
		}
		if !responseIDMatches(resp.ID, id) {
			return rpcResponse{}, false, nil
		}
		if resp.Error != nil {
			return rpcResponse{}, false, resp.Error
		}
		return resp, true, nil
	}

	for {
		select {
		case <-ctx.Done():
			return rpcResponse{}, fmt.Errorf("timeout o cancelación esperando respuesta id %d: %w", id, ctx.Err())
		case line, ok := <-lines:
			if !ok {
				select {
				case <-done:
					return rpcResponse{}, fmt.Errorf("proceso stdio terminó antes de responder id %d: %v: %s",
						id, waitErrValue(done, waitErr), strings.TrimSpace(stderr.String()))
				case <-ctx.Done():
					return rpcResponse{}, ctx.Err()
				}
			}
			resp, matched, err := parseLine(line)
			if err != nil {
				return rpcResponse{}, err
			}
			if matched {
				return resp, nil
			}
		case <-done:
			for {
				select {
				case line, ok := <-lines:
					if !ok {
						return rpcResponse{}, fmt.Errorf("proceso stdio terminó antes de responder id %d: %v: %s",
							id, waitErrValue(done, waitErr), strings.TrimSpace(stderr.String()))
					}
					resp, matched, err := parseLine(line)
					if err != nil {
						return rpcResponse{}, err
					}
					if matched {
						return resp, nil
					}
				default:
					return rpcResponse{}, fmt.Errorf("proceso stdio terminó antes de responder id %d: %v: %s",
						id, waitErrValue(done, waitErr), strings.TrimSpace(stderr.String()))
				}
			}
		}
	}
}

func waitErrValue(done <-chan struct{}, waitErr *error) error {
	select {
	case <-done:
		if waitErr != nil {
			return *waitErr
		}
		return nil
	default:
		return nil
	}
}
