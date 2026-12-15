package domain

import "context"

// BuildChecker valida y compila el proyecto TypeScript generado.
type BuildChecker interface {
	Check(ctx context.Context, projectDir string, skipInstall bool) (CheckResult, error)
}

// HandshakeChecker verifica un handshake MCP real sobre un transporte concreto.
type HandshakeChecker interface {
	Transport() string
	Check(ctx context.Context, projectDir string, apiBaseURL string) (HandshakeResult, error)
}
