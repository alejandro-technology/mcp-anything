package application

import (
	"context"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// LoadIRUseCase carga un IR persistido delegando en el repositorio.
type LoadIRUseCase struct {
	repo domain.IRRepository
}

// NewLoadIRUseCase construye el caso de uso con el repositorio indicado.
func NewLoadIRUseCase(repo domain.IRRepository) *LoadIRUseCase {
	return &LoadIRUseCase{repo: repo}
}

// Execute carga y valida el IR de path.
func (uc *LoadIRUseCase) Execute(ctx context.Context, path string) (*shared.IR, shared.Diagnostics, error) {
	const op = "curation.load"
	if uc == nil || uc.repo == nil {
		return nil, nil, shared.NewErr(shared.KindInternal, op, "repositorio IR no configurado")
	}
	return uc.repo.Load(ctx, path)
}

// SaveIRUseCase persiste un IR delegando en el repositorio.
type SaveIRUseCase struct {
	repo domain.IRRepository
}

// NewSaveIRUseCase construye el caso de uso con el repositorio indicado.
func NewSaveIRUseCase(repo domain.IRRepository) *SaveIRUseCase {
	return &SaveIRUseCase{repo: repo}
}

// Execute valida y persiste el IR en path.
func (uc *SaveIRUseCase) Execute(ctx context.Context, path string, ir *shared.IR) (shared.Diagnostics, error) {
	const op = "curation.save"
	if uc == nil || uc.repo == nil {
		return nil, shared.NewErr(shared.KindInternal, op, "repositorio IR no configurado")
	}
	return uc.repo.Save(ctx, path, ir)
}
