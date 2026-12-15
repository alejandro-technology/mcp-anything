package application

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// CurateIRUseCase normaliza, filtra y enriquece un IR para dejarlo listo para
// las etapas de generación y verificación.
type CurateIRUseCase struct{}

// NewCurateIRUseCase construye el caso de uso.
func NewCurateIRUseCase() *CurateIRUseCase { return &CurateIRUseCase{} }

// Execute cura una copia del IR de entrada y devuelve el IR resultante junto a
// los diagnósticos emitidos (avisos de curación + validación).
func (uc *CurateIRUseCase) Execute(ctx context.Context, input *shared.IR, opts domain.FilterOptions) (*shared.IR, shared.Diagnostics, error) {
	const op = "curation.curate"

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, shared.WrapErr(shared.KindInternal, op, err, "contexto cancelado")
		}
	}
	if input == nil {
		d := shared.Diagnostics{shared.NewError(shared.CodeRequired, "", "el IR de entrada es nil")}
		err := &shared.Error{Kind: shared.KindInvalidInput, Op: op, Message: "IR de entrada nil", Diagnostics: d}
		return nil, d, err
	}

	curated, err := cloneIR(input)
	if err != nil {
		return nil, nil, err
	}

	originalToolCount := len(curated.Tools)

	if v := strings.TrimSpace(opts.BaseURLOverride); v != "" {
		curated.API.BaseURL = opts.BaseURLOverride
	}
	if v := strings.TrimSpace(opts.TitleOverride); v != "" {
		curated.API.Title = opts.TitleOverride
	}
	if v := strings.TrimSpace(opts.NameOverride); v != "" {
		curated.API.Name = opts.NameOverride
	}
	curated.API.Name = domain.NormalizeAPIName(curated.API.Name)

	curated.Tools = domain.FilterTools(curated.Tools, opts)
	if len(curated.Tools) < originalToolCount {
		curated.Auth = pruneAuth(curated.Auth, curated.Tools)
	}

	emitted := shared.Diagnostics{}
	usedNames := map[string]bool{}
	for i := range curated.Tools {
		t := &curated.Tools[i]
		t.Group = domain.NormalizeGroup(t.Group, t.HTTP.Path)

		rawName := t.Name
		name, truncated := domain.NormalizeToolName(rawName, t.HTTP.Method, t.HTTP.Path)
		if truncated {
			d := shared.NewWarning(shared.CodeNameTruncated, fmt.Sprintf("/tools/%d/name", i),
				"nombre de tool %q truncado a 64 caracteres como %q", rawName, name)
			d.Hint = "acorta el nombre de la tool para conservar un identificador legible"
			curated.AddWarning(d)
			emitted = append(emitted, d)
		}

		finalName, collided := domain.DisambiguateName(name, t.Group, usedNames)
		if collided {
			d := shared.NewWarning(shared.CodeNameCollision, fmt.Sprintf("/tools/%d/name", i),
				"nombre de tool %q colisionó; renombrado a %q (grupo %q)", name, finalName, t.Group)
			d.Hint = "renombra la tool o usa un patrón --include/--exclude para evitar duplicados"
			curated.AddWarning(d)
			emitted = append(emitted, d)
		}
		t.Name = finalName

		domain.EnsureDescription(t)
		if !annotationsConsistent(t.Annotations, t.HTTP.Method) {
			t.Annotations = domain.InferAnnotations(t.HTTP.Method)
		}
	}

	if curated.API.InstructionsSource != shared.InstructionsCurated || strings.TrimSpace(curated.API.Instructions) == "" {
		curated.API.Instructions = domain.SynthesizeInstructions(curated)
		curated.API.InstructionsSource = shared.InstructionsSynthesized
	}

	diags, err := curated.Validate()
	allDiags := make(shared.Diagnostics, 0, len(emitted)+len(diags))
	allDiags = append(allDiags, emitted...)
	allDiags = append(allDiags, diags...)
	if err != nil {
		return curated, allDiags, err
	}
	return curated, allDiags, nil
}

func annotationsConsistent(a shared.ToolAnnotations, method shared.HTTPMethod) bool {
	inferred := domain.InferAnnotations(method)
	if a == inferred {
		return true
	}
	zero := shared.ToolAnnotations{}
	if a == zero {
		return false
	}
	if a.ReadOnlyHint && a.DestructiveHint {
		return false
	}
	if method.IsSafe() {
		return a.ReadOnlyHint && !a.DestructiveHint
	}
	return !a.ReadOnlyHint
}

func pruneAuth(schemes []shared.AuthScheme, tools []shared.ToolSpec) []shared.AuthScheme {
	used := map[string]bool{}
	for _, t := range tools {
		for _, id := range t.AuthIDs {
			used[id] = true
		}
	}
	var kept []shared.AuthScheme
	for _, a := range schemes {
		if used[a.ID] {
			kept = append(kept, a)
		}
	}
	return kept
}

func cloneIR(ir *shared.IR) (*shared.IR, error) {
	data, err := json.Marshal(ir)
	if err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "curation.curate", err, "no se pudo clonar el IR")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out shared.IR
	if err := dec.Decode(&out); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "curation.curate", err, "no se pudo clonar el IR")
	}
	if out.Tools == nil {
		out.Tools = []shared.ToolSpec{}
	}
	if out.Warnings == nil {
		out.Warnings = shared.Diagnostics{}
	}
	return &out, nil
}
