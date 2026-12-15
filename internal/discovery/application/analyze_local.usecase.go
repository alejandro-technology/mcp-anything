package application

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// AnalyzeLocalUseCase implementa `mcp-anything --local <dir>`: selecciona el
// analizador de framework aplicable y obtiene el IR por análisis estático.
type AnalyzeLocalUseCase struct {
	registry domain.AnalyzerRegistry
}

// NewAnalyzeLocalUseCase inyecta el registro de analizadores.
func NewAnalyzeLocalUseCase(registry domain.AnalyzerRegistry) *AnalyzeLocalUseCase {
	return &AnalyzeLocalUseCase{registry: registry}
}

// Execute detecta el framework y analiza el directorio. Sin analizador
// aplicable el error es siempre de categoría KindFrameworkNotDetected, de modo
// que la CLI pueda mapearlo a un código de salida estable.
func (u *AnalyzeLocalUseCase) Execute(ctx context.Context, target domain.SourceTarget) (domain.DiscoveryResult, error) {
	const op = "discovery.usecase.local"

	dir := strings.TrimSpace(target.LocalDir)
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	if dir == "" {
		return domain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op, "se requiere un directorio (--local <dir>)")
	}
	if u.registry == nil {
		return domain.DiscoveryResult{}, notDetected(op, dir, fmt.Errorf("no hay analizadores registrados"))
	}

	analyzer, err := u.registry.Detect(ctx, dir)
	if err != nil {
		return domain.DiscoveryResult{}, err
	}
	if analyzer == nil {
		return domain.DiscoveryResult{}, notDetected(op, dir, nil)
	}

	ir, err := analyzer.Analyze(ctx, dir)
	if err != nil {
		return domain.DiscoveryResult{}, err
	}

	res, err := finalize(ir, domain.DiscoveryResult{
		IR:             ir,
		DiscoveredFrom: dir,
	})
	if err != nil {
		return domain.DiscoveryResult{}, wrapInvalidIR(op, err)
	}
	return res, nil
}

// notDetected preserva el centinela como causa, de modo que
// errors.Is(err, shared.ErrFrameworkNotDetected) sigue siendo true.
func notDetected(op, dir string, cause error) *shared.Error {
	if cause == nil {
		cause = fmt.Errorf("ningún framework soportado coincide con %q", dir)
	}
	return shared.WrapErr(shared.KindFrameworkNotDetected, op, cause, "--local no compatible con %q", dir)
}
