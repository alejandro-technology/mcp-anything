package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TransportMode define los transportes soportados por `mcp-anything mcp`.
type TransportMode string

const (
	TransportStdio TransportMode = "stdio"
	TransportHTTP  TransportMode = "http"
)

// Valid indica si el modo de transporte es válido.
func (m TransportMode) Valid() bool {
	return m == TransportStdio || m == TransportHTTP
}

// ServeOptions configura el arranque del servidor MCP.
type ServeOptions struct {
	Transport TransportMode
	Host      string
	Port      int
	Path      string
	Version   string
}

// DefaultServeOptions devuelve la configuración por defecto (stdio; 127.0.0.1:3001/mcp para HTTP).
func DefaultServeOptions() ServeOptions {
	return ServeOptions{
		Transport: TransportStdio,
		Host:      "127.0.0.1",
		Port:      3001,
		Path:      "/mcp",
	}
}

// Serve ejecuta el servidor MCP por el transporte solicitado hasta que ctx se cancele
// o finalice la conexión stdio.
func Serve(ctx context.Context, server *mcp.Server, opts ServeOptions, stderr io.Writer) error {
	if !opts.Transport.Valid() {
		return fmt.Errorf("transporte MCP inválido %q (valores: stdio | http)", opts.Transport)
	}
	if opts.Transport == TransportStdio {
		return ServeStdio(ctx, server)
	}
	return ServeHTTP(ctx, server, opts, stderr)
}

// ServeStdio ejecuta el servidor MCP sobre stdin/stdout.
func ServeStdio(ctx context.Context, server *mcp.Server) error {
	return server.Run(ctx, &mcp.StdioTransport{})
}

// NewHTTPMux construye el http.Handler con Streamable HTTP en opts.Path (/mcp)
// y healthcheck JSON en /health.
func NewHTTPMux(server *mcp.Server, endpointPath string, version string) http.Handler {
	path := strings.TrimSpace(endpointPath)
	if path == "" {
		path = "/mcp"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return server
	}, nil)

	mux := http.NewServeMux()
	mux.Handle(path, mcpHandler)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":    "ok",
			"server":    "mcp-anything",
			"version":   version,
			"transport": "streamable-http",
			"endpoint":  path,
		})
	})
	return mux
}

// ServeHTTP levanta el servidor Streamable HTTP y realiza apagado ordenado al cancelar ctx.
func ServeHTTP(ctx context.Context, server *mcp.Server, opts ServeOptions, stderr io.Writer) error {
	host := strings.TrimSpace(opts.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	path := strings.TrimSpace(opts.Path)
	if path == "" {
		path = "/mcp"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	addr := fmt.Sprintf("%s:%d", host, opts.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("error escuchando en %s: %w", addr, err)
	}

	httpServer := &http.Server{
		Handler:           NewHTTPMux(server, path, opts.Version),
		ReadHeaderTimeout: 10 * time.Second,
	}

	if stderr != nil {
		fmt.Fprintf(stderr, "mcp-anything MCP server listening on http://%s%s (health: http://%s/health)\n",
			ln.Addr().String(), path, ln.Addr().String())
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		return <-errCh
	}
}
