package domain

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestError_IsByKind(t *testing.T) {
	err := NewErr(KindSpecNotFound, "discovery.http", "no se encontró OpenAPI en %s", "https://x")
	if !errors.Is(err, ErrSpecNotFound) {
		t.Fatal("errors.Is debe coincidir por categoría")
	}
	if errors.Is(err, ErrInvalidIR) {
		t.Fatal("no debe coincidir con otra categoría")
	}
	wrapped := fmt.Errorf("generate: %w", err)
	if !errors.Is(wrapped, ErrSpecNotFound) || KindOf(wrapped) != KindSpecNotFound {
		t.Fatal("la categoría debe sobrevivir a fmt.Errorf(%w)")
	}
	if errors.Is(err, io.EOF) {
		t.Fatal("no debe coincidir con errores no tipados")
	}
}

func TestError_WrapAndUnwrap(t *testing.T) {
	cause := io.ErrUnexpectedEOF
	err := WrapErr(KindNetwork, "discovery.http", cause, "fallo al descargar %s", "spec")
	if !errors.Is(err, cause) || !errors.Is(err, ErrNetwork) {
		t.Fatal("debe exponer causa y categoría")
	}
	if got := err.Error(); got != "discovery.http: fallo al descargar spec: unexpected EOF" {
		t.Fatalf("Error() = %q", got)
	}
	var target *Error
	if !errors.As(fmt.Errorf("x: %w", err), &target) || target.Op != "discovery.http" {
		t.Fatal("errors.As debe recuperar *Error")
	}
}

func TestError_MessageFallbacks(t *testing.T) {
	if got := (&Error{Kind: KindIO}).Error(); got != "io" {
		t.Fatalf("Error() sin mensaje = %q", got)
	}
	e := &Error{Kind: KindInvalidIR, Op: "ir.validate", Message: "IR inválido",
		Diagnostics: Diagnostics{NewWarning("W", "/a", "w"), NewError(CodeRequired, "/api/name", "vacío")}}
	if got := e.Error(); !strings.Contains(got, "1 error(es)") || !strings.Contains(got, "/api/name") {
		t.Fatalf("Error() = %q", got)
	}
}

func TestKindOfAndDiagnosticsOf(t *testing.T) {
	if KindOf(nil) != "" {
		t.Error("KindOf(nil) debe ser vacío")
	}
	if KindOf(errors.New("boom")) != KindInternal {
		t.Error("errores no tipados → internal")
	}
	if DiagnosticsOf(errors.New("boom")) != nil {
		t.Error("errores no tipados no tienen diagnósticos")
	}
	d := Diagnostics{NewError("C", "/p", "m")}
	if got := DiagnosticsOf(fmt.Errorf("w: %w", &Error{Kind: KindInvalidIR, Diagnostics: d})); len(got) != 1 {
		t.Errorf("DiagnosticsOf = %v", got)
	}
}

func TestErrorKinds_AreUniqueAndStable(t *testing.T) {
	sentinels := []*Error{
		ErrInvalidInput, ErrInvalidIR, ErrUnsupportedIRVersion, ErrSpecNotFound, ErrSpecInvalid,
		ErrUnsupportedSpec, ErrFrameworkNotDetected, ErrNetwork, ErrIO, ErrGeneration, ErrVerification, ErrInternal,
	}
	seen := map[ErrorKind]bool{}
	for _, s := range sentinels {
		if s.Kind == "" || seen[s.Kind] {
			t.Fatalf("kind vacío o duplicado: %q", s.Kind)
		}
		if strings.ToLower(string(s.Kind)) != string(s.Kind) || strings.Contains(string(s.Kind), " ") {
			t.Fatalf("kind %q debe ser snake_case estable", s.Kind)
		}
		seen[s.Kind] = true
	}
}
