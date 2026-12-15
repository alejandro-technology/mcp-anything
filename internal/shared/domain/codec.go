package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

// Marshal valida el IR y lo serializa como JSON indentado (2 espacios) con
// salto de línea final. Nunca serializa un IR inválido. La salida es
// determinista: mismo IR ⇒ mismos bytes.
func Marshal(ir *IR) ([]byte, Diagnostics, error) {
	diags, err := ir.Validate()
	if err != nil {
		return nil, diags, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // descripciones con <, >, & legibles para humanos/agentes
	if err := enc.Encode(ir); err != nil {
		return nil, diags, WrapErr(KindInternal, "ir.marshal", err, "no se pudo serializar el IR")
	}
	return buf.Bytes(), diags, nil
}

// Unmarshal decodifica estrictamente un mcp-anything.ir.json y lo valida.
//
//   - Rechaza campos desconocidos (protege ante typos al curar el IR a mano o por un agente).
//   - Comprueba irVersion antes de decodificar el resto (KindUnsupportedIRVersion).
//   - Preserva números de `enum`/`default` como json.Number (round-trip exacto).
//
// Devuelve el IR junto con todos los diagnósticos (incluidos warnings).
func Unmarshal(data []byte) (*IR, Diagnostics, error) {
	const op = "ir.unmarshal"

	var probe struct {
		IRVersion *string `json:"irVersion"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, nil, WrapErr(KindInvalidIR, op, err, "JSON mal formado")
	}
	if probe.IRVersion == nil {
		d := Diagnostics{NewError(CodeRequired, "/irVersion", "falta irVersion")}
		return nil, d, &Error{Kind: KindInvalidIR, Op: op, Message: "IR inválido", Diagnostics: d}
	}
	if *probe.IRVersion != IRVersion {
		d := Diagnostics{unsupportedVersion(*probe.IRVersion)}
		return nil, d, &Error{Kind: KindUnsupportedIRVersion, Op: op,
			Message: fmt.Sprintf("irVersion %q no soportada (se esperaba %q)", *probe.IRVersion, IRVersion), Diagnostics: d}
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var ir IR
	if err := dec.Decode(&ir); err != nil {
		return nil, nil, WrapErr(KindInvalidIR, op, err, "el documento no cumple el esquema IR %s", IRVersion)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, NewErr(KindInvalidIR, op, "contenido extra tras el objeto IR")
	}

	diags, err := ir.Validate()
	if err != nil {
		return nil, diags, err
	}
	return &ir, diags, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
