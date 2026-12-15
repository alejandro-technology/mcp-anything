package domain

import (
	"errors"
	"fmt"
	"strings"
)

// ErrorKind es una categoría estable de error. Su valor string forma parte del
// contrato --json con agentes y permite a la CLI mapear códigos de salida
// deterministas sin inspeccionar mensajes.
type ErrorKind string

const (
	KindInvalidInput         ErrorKind = "invalid_input"          // flags / argumentos de usuario inválidos
	KindInvalidIR            ErrorKind = "invalid_ir"             // IR mal formado o que no supera la validación
	KindUnsupportedIRVersion ErrorKind = "unsupported_ir_version" // irVersion no soportada por este binario
	KindSpecNotFound         ErrorKind = "spec_not_found"         // --http sin OpenAPI/Swagger descubrible
	KindSpecInvalid          ErrorKind = "spec_invalid"           // spec encontrado pero no parseable
	KindUnsupportedSpec      ErrorKind = "unsupported_spec"       // versión/formato de spec fuera de alcance
	KindFrameworkNotDetected ErrorKind = "framework_not_detected" // --local sin framework soportado
	KindNetwork              ErrorKind = "network"                // fallos de red / timeouts
	KindIO                   ErrorKind = "io"                     // fallos de sistema de archivos
	KindGeneration           ErrorKind = "generation"             // fallo al generar el proyecto TS
	KindVerification         ErrorKind = "verification"           // tsc o handshake fallidos
	KindInternal             ErrorKind = "internal"               // bug / estado inesperado
)

// Error es el error tipado del dominio. Puede envolver una causa y transportar
// diagnósticos estructurados (p. ej. el resultado de la validación del IR).
type Error struct {
	Kind        ErrorKind
	Op          string // operación que falló, p. ej. "ir.validate", "discovery.http"
	Message     string
	Err         error
	Diagnostics Diagnostics
}

// Errores centinela para comparar con errors.Is por categoría:
//
//	errors.Is(err, domain.ErrInvalidIR)
var (
	ErrInvalidInput         = &Error{Kind: KindInvalidInput}
	ErrInvalidIR            = &Error{Kind: KindInvalidIR}
	ErrUnsupportedIRVersion = &Error{Kind: KindUnsupportedIRVersion}
	ErrSpecNotFound         = &Error{Kind: KindSpecNotFound}
	ErrSpecInvalid          = &Error{Kind: KindSpecInvalid}
	ErrUnsupportedSpec      = &Error{Kind: KindUnsupportedSpec}
	ErrFrameworkNotDetected = &Error{Kind: KindFrameworkNotDetected}
	ErrNetwork              = &Error{Kind: KindNetwork}
	ErrIO                   = &Error{Kind: KindIO}
	ErrGeneration           = &Error{Kind: KindGeneration}
	ErrVerification         = &Error{Kind: KindVerification}
	ErrInternal             = &Error{Kind: KindInternal}
)

// NewErr construye un *Error con mensaje formateado.
func NewErr(kind ErrorKind, op, format string, args ...any) *Error {
	return &Error{Kind: kind, Op: op, Message: fmt.Sprintf(format, args...)}
}

// WrapErr envuelve una causa en un *Error de la categoría indicada.
func WrapErr(kind ErrorKind, op string, err error, format string, args ...any) *Error {
	return &Error{Kind: kind, Op: op, Message: fmt.Sprintf(format, args...), Err: err}
}

func (e *Error) Error() string {
	var b strings.Builder
	if e.Op != "" {
		b.WriteString(e.Op)
		b.WriteString(": ")
	}
	switch {
	case e.Message != "":
		b.WriteString(e.Message)
	default:
		b.WriteString(string(e.Kind))
	}
	if e.Err != nil {
		b.WriteString(": ")
		b.WriteString(e.Err.Error())
	}
	if n := len(e.Diagnostics.Errors()); n > 0 {
		fmt.Fprintf(&b, " (%d error(es); primero: %s)", n, e.Diagnostics.Errors()[0])
	}
	return b.String()
}

// Unwrap expone la causa para errors.Is / errors.As.
func (e *Error) Unwrap() error { return e.Err }

// Is compara por categoría: un *Error coincide con cualquier centinela de su mismo Kind.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok {
		return false
	}
	return t.Kind == e.Kind
}

// KindOf devuelve la categoría del primer *Error de la cadena, o KindInternal
// si el error no es tipado. Devuelve "" para err == nil.
func KindOf(err error) ErrorKind {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindInternal
}

// DiagnosticsOf devuelve los diagnósticos transportados por el primer *Error de la cadena.
func DiagnosticsOf(err error) Diagnostics {
	var e *Error
	if errors.As(err, &e) {
		return e.Diagnostics
	}
	return nil
}
