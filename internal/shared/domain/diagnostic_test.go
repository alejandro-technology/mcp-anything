package domain

import "testing"

func TestDiagnostic_String(t *testing.T) {
	cases := []struct {
		d    Diagnostic
		want string
	}{
		{NewError(CodeRequired, "/api/name", "campo %s vacío", "name"), "error [IR_REQUIRED] /api/name: campo name vacío"},
		{Diagnostic{Severity: SeverityWarning, Code: CodeUnsupportedType, Message: "tipo genérico", File: "src/a.ts", Line: 12, Hint: "usa un DTO"},
			"warning [UNSUPPORTED_TYPE] src/a.ts:12: tipo genérico (hint: usa un DTO)"},
		{Diagnostic{Severity: SeverityInfo, Code: "X", Message: "m", File: "spec.yaml"}, "info [X] spec.yaml: m"},
		{Diagnostic{Severity: SeverityInfo, Code: "X", Message: "m"}, "info [X]: m"},
	}
	for _, c := range cases {
		if got := c.d.String(); got != c.want {
			t.Errorf("String() = %q; want %q", got, c.want)
		}
	}
}

func TestDiagnostics_Filters(t *testing.T) {
	ds := Diagnostics{
		NewWarning("W1", "", "w"),
		NewError("E1", "", "e"),
		{Severity: SeverityInfo, Code: "I1", Message: "i"},
		NewWarning("W2", "", "w"),
	}
	if !ds.HasErrors() || len(ds.Errors()) != 1 || len(ds.Warnings()) != 2 {
		t.Fatalf("filtros incorrectos: %v", ds)
	}
	if (Diagnostics{NewWarning("W", "", "w")}).HasErrors() {
		t.Fatal("sin errores no debe reportar HasErrors")
	}
	if Diagnostics(nil).HasErrors() || Diagnostics(nil).Errors() != nil {
		t.Fatal("nil seguro")
	}
}

func TestPointer_EscapesRFC6901(t *testing.T) {
	if got := pointer("tools", 3, "a/b~c"); got != "/tools/3/a~1b~0c" {
		t.Fatalf("pointer = %q", got)
	}
}
