package application

import (
	"context"
	"strings"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// SyncResult agrupa el IR fusionado, el diff determinista y los diagnósticos.
type SyncResult struct {
	IR          *shared.IR
	Diff        domain.SyncDiff
	Diagnostics shared.Diagnostics
}

// SyncIRUseCase fusiona un IR recién descubierto sobre uno existente
// preservando las curaciones humanas o de agente.
type SyncIRUseCase struct {
	curate *CurateIRUseCase
}

// NewSyncIRUseCase construye el caso de uso de sincronización incremental.
func NewSyncIRUseCase(curate *CurateIRUseCase) *SyncIRUseCase {
	if curate == nil {
		curate = NewCurateIRUseCase()
	}
	return &SyncIRUseCase{curate: curate}
}

// Execute normaliza/filtra discovered con filterOpts, lo fusiona con existing
// preservando curaciones y valida el resultado final.
func (uc *SyncIRUseCase) Execute(
	ctx context.Context,
	existing *shared.IR,
	discovered *shared.IR,
	filterOpts domain.FilterOptions,
) (SyncResult, error) {
	const op = "curation.sync"

	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return SyncResult{}, shared.WrapErr(shared.KindInternal, op, err, "contexto cancelado")
		}
	}
	if existing == nil || discovered == nil {
		d := shared.Diagnostics{shared.NewError(shared.CodeRequired, "", "los IRs de entrada para sync no pueden ser nil")}
		return SyncResult{Diagnostics: d}, &shared.Error{Kind: shared.KindInvalidInput, Op: op, Message: "IR nil en sync", Diagnostics: d}
	}

	curatedFresh, curDiags, err := uc.curate.Execute(ctx, discovered, filterOpts)
	if err != nil {
		return SyncResult{Diagnostics: curDiags}, err
	}

	existingClone, err := cloneIR(existing)
	if err != nil {
		return SyncResult{}, err
	}

	merged, diff := domain.MergeIR(existingClone, curatedFresh)

	// Aplicar overrides explícitos si el usuario los pasó en sync.
	if v := strings.TrimSpace(filterOpts.BaseURLOverride); v != "" {
		merged.API.BaseURL = v
	}
	if v := strings.TrimSpace(filterOpts.NameOverride); v != "" {
		merged.API.Name = domain.NormalizeAPIName(v)
	}
	if v := strings.TrimSpace(filterOpts.TitleOverride); v != "" {
		merged.API.Title = v
	}

	if merged.API.InstructionsSource != shared.InstructionsCurated || strings.TrimSpace(merged.API.Instructions) == "" {
		merged.API.Instructions = domain.SynthesizeInstructions(merged)
		merged.API.InstructionsSource = shared.InstructionsSynthesized
	}

	valDiags, err := merged.Validate()
	allDiags := make(shared.Diagnostics, 0, len(curDiags)+len(valDiags))
	allDiags = append(allDiags, curDiags...)
	allDiags = append(allDiags, valDiags...)
	if err != nil {
		return SyncResult{IR: merged, Diff: diff, Diagnostics: allDiags}, err
	}

	return SyncResult{
		IR:          merged,
		Diff:        diff,
		Diagnostics: allDiags,
	}, nil
}
