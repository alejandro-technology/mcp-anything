package domain

import (
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// Códigos estables de diagnóstico emitidos por la verificación end-to-end.
const (
	CodeBuildFailed         = "VERIFY_BUILD_FAILED"
	CodeHandshakeFailed     = "VERIFY_HANDSHAKE_FAILED"
	CodeMissingMetadata     = "VERIFY_MISSING_METADATA"
	CodeMissingInstructions = "VERIFY_MISSING_INSTRUCTIONS"
	CodeToolsMismatch       = "VERIFY_TOOLS_MISMATCH"
	CodeIRUnreadable        = "VERIFY_IR_UNREADABLE"
)

// VerifyOptions controla la verificación de un proyecto MCP generado.
type VerifyOptions struct {
	ProjectDir  string        `json:"projectDir"`
	SkipInstall bool          `json:"skipInstall"`
	Transports  []string      `json:"transports,omitempty"`
	Timeout     time.Duration `json:"timeout"`
	APIBaseURL  string        `json:"apiBaseUrl,omitempty"`
}

// CheckResult es el resultado de un paso de build/typecheck.
type CheckResult struct {
	Name       string `json:"name"`
	Passed     bool   `json:"passed"`
	DurationMs int64  `json:"durationMs"`
	Message    string `json:"message"`
	Output     string `json:"output"`
}

// ServerInfo son los metadatos declarados por el servidor en initialize.
type ServerInfo struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description"`
	WebsiteURL  string `json:"websiteUrl"`
}

// HandshakeResult es el resultado de un handshake MCP sobre un transporte.
type HandshakeResult struct {
	Transport    string     `json:"transport"`
	Passed       bool       `json:"passed"`
	ServerInfo   ServerInfo `json:"serverInfo"`
	Instructions string     `json:"instructions"`
	Tools        []string   `json:"tools"`
	DurationMs   int64      `json:"durationMs"`
	Error        string     `json:"error"`
}

// VerificationReport agrega el resultado completo de la verificación.
type VerificationReport struct {
	ProjectDir  string             `json:"projectDir"`
	Passed      bool               `json:"passed"`
	Build       CheckResult        `json:"build"`
	Handshakes  []HandshakeResult  `json:"handshakes"`
	Diagnostics shared.Diagnostics `json:"diagnostics"`
}
