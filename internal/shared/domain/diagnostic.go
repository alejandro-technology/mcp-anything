package domain

import (
	"fmt"
	"strings"
)

// Severity clasifica un Diagnostic.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// Valid indica si la severidad es una de las soportadas.
func (s Severity) Valid() bool {
	switch s {
	case SeverityError, SeverityWarning, SeverityInfo:
		return true
	}
	return false
}

// Códigos estables de diagnóstico. Son parte del contrato con agentes (--json):
// no deben renombrarse una vez publicados.
const (
	// Validación estructural del IR.
	CodeRequired          = "IR_REQUIRED"
	CodeInvalidValue      = "IR_INVALID_VALUE"
	CodeInvalidFormat     = "IR_INVALID_FORMAT"
	CodeDuplicate         = "IR_DUPLICATE"
	CodeUnknownReference  = "IR_UNKNOWN_REFERENCE"
	CodeUnsupportedIR     = "IR_UNSUPPORTED_VERSION"
	CodePathParamMismatch = "IR_PATH_PARAM_MISMATCH"
	CodeUnboundArgument   = "IR_UNBOUND_ARGUMENT"
	CodeInconsistentHints = "IR_INCONSISTENT_ANNOTATIONS"
	CodeNoTools           = "IR_NO_TOOLS"
	CodeInvalidSchema     = "IR_INVALID_SCHEMA"

	// Diagnósticos emitidos por los ingestors / curación (Fase 1+).
	CodeRefCycle          = "REF_CYCLE"
	CodeUnresolvedRef     = "REF_UNRESOLVED"
	CodeNameCollision     = "NAME_COLLISION"
	CodeNameTruncated     = "NAME_TRUNCATED"
	CodeUnsupportedType      = "UNSUPPORTED_TYPE"
	CodeUnsupportedMultipart = "UNSUPPORTED_MULTIPART"
	CodePartialDTO           = "PARTIAL_DTO"
	CodeSpecNotDiscovered = "SPEC_NOT_DISCOVERED"
)

// Diagnostic es un aviso o error estructurado, serializable en el IR
// (campo `warnings`) y en la salida --json de la CLI.
type Diagnostic struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	// Path es un JSON Pointer (RFC 6901) dentro del IR, p. ej. "/tools/3/http/path".
	Path string `json:"path,omitempty"`
	// File y Line localizan el origen en la fuente escaneada (spec o código local).
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// Hint sugiere una acción concreta para resolver el problema.
	Hint string `json:"hint,omitempty"`
}

// String devuelve una representación legible en una línea.
func (d Diagnostic) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s [%s]", d.Severity, d.Code)
	switch {
	case d.Path != "":
		fmt.Fprintf(&b, " %s", d.Path)
	case d.File != "" && d.Line > 0:
		fmt.Fprintf(&b, " %s:%d", d.File, d.Line)
	case d.File != "":
		fmt.Fprintf(&b, " %s", d.File)
	}
	fmt.Fprintf(&b, ": %s", d.Message)
	if d.Hint != "" {
		fmt.Fprintf(&b, " (hint: %s)", d.Hint)
	}
	return b.String()
}

// Diagnostics es una colección ordenada de diagnósticos.
type Diagnostics []Diagnostic

// HasErrors indica si existe al menos un diagnóstico de severidad error.
func (ds Diagnostics) HasErrors() bool {
	for _, d := range ds {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Errors devuelve solo los diagnósticos de severidad error.
func (ds Diagnostics) Errors() Diagnostics { return ds.filter(SeverityError) }

// Warnings devuelve solo los diagnósticos de severidad warning.
func (ds Diagnostics) Warnings() Diagnostics { return ds.filter(SeverityWarning) }

func (ds Diagnostics) filter(s Severity) Diagnostics {
	var out Diagnostics
	for _, d := range ds {
		if d.Severity == s {
			out = append(out, d)
		}
	}
	return out
}

// NewError crea un diagnóstico de severidad error.
func NewError(code, path, format string, args ...any) Diagnostic {
	return Diagnostic{Severity: SeverityError, Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// NewWarning crea un diagnóstico de severidad warning.
func NewWarning(code, path, format string, args ...any) Diagnostic {
	return Diagnostic{Severity: SeverityWarning, Code: code, Path: path, Message: fmt.Sprintf(format, args...)}
}

// pointer construye un JSON Pointer escapando "~" y "/" según RFC 6901.
func pointer(segments ...any) string {
	var b strings.Builder
	for _, s := range segments {
		b.WriteByte('/')
		seg := fmt.Sprint(s)
		seg = strings.ReplaceAll(seg, "~", "~0")
		seg = strings.ReplaceAll(seg, "/", "~1")
		b.WriteString(seg)
	}
	return b.String()
}
