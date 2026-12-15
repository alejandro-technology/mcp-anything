package application

import (
	"context"
	"errors"
	"sort"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// GenerateProjectUseCase valida opciones e IR, genera el proyecto MCP en memoria
// mediante un ProjectGenerator y lo persiste con un FileWriter.
//
// Nota: la política de sobrescritura (GenerateOptions.Overwrite) la aplica el
// FileWriter concreto; el composition root debe construirlo con el mismo valor.
type GenerateProjectUseCase struct {
	generator domain.ProjectGenerator
	writer    domain.FileWriter
}

// NewGenerateProjectUseCase cablea el caso de uso con sus puertos.
func NewGenerateProjectUseCase(generator domain.ProjectGenerator, writer domain.FileWriter) *GenerateProjectUseCase {
	return &GenerateProjectUseCase{generator: generator, writer: writer}
}

// Execute genera y escribe el proyecto. Errores: KindInvalidInput (opciones),
// KindInvalidIR (IR), KindGeneration (generador), KindIO (escritura).
func (uc *GenerateProjectUseCase) Execute(ctx context.Context, ir *shared.IR, opts domain.GenerateOptions) (domain.GenerationResult, error) {
	if err := opts.Validate(); err != nil {
		return domain.GenerationResult{}, err
	}
	if _, err := ir.Validate(); err != nil {
		return domain.GenerationResult{}, err
	}

	files, err := uc.generator.Generate(ctx, ir, opts)
	if err != nil {
		return domain.GenerationResult{}, asKind(err, shared.KindGeneration, "generation.generate")
	}

	if err := uc.writer.WriteFiles(ctx, opts.OutDir, files); err != nil {
		return domain.GenerationResult{}, asKind(err, shared.KindIO, "generation.write")
	}

	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	sort.Strings(paths)

	return domain.GenerationResult{
		OutDir:    opts.OutDir,
		Files:     paths,
		Groups:    ir.Groups(),
		ToolCount: len(ir.Tools),
		Transport: opts.Transport,
	}, nil
}

// asKind conserva los errores ya tipados y envuelve el resto en la categoría indicada.
func asKind(err error, kind shared.ErrorKind, op string) error {
	var typed *shared.Error
	if errors.As(err, &typed) {
		return err
	}
	return shared.WrapErr(kind, op, err, "fallo en %s", op)
}
