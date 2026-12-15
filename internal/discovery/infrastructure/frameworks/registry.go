// Package frameworks agrupa los analizadores estáticos de frameworks locales
// (--local) y el registro que selecciona el analizador aplicable.
//
// Capa de infraestructura: implementa el puerto domain.AnalyzerRegistry.
package frameworks

import (
	"context"
	"sync"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.AnalyzerRegistry = (*Registry)(nil)

// Registry mantiene analizadores de frameworks en orden determinista de
// registro. Es seguro para uso concurrente.
type Registry struct {
	mu        sync.RWMutex
	analyzers []domain.FrameworkAnalyzer
}

// NewRegistry construye un registro con los analizadores indicados.
// Los analizadores nil se ignoran de forma segura.
func NewRegistry(analyzers ...domain.FrameworkAnalyzer) *Registry {
	r := &Registry{}
	for _, a := range analyzers {
		r.Register(a)
	}
	return r
}

// Register añade un analizador. Si ya existe uno con el mismo Name(), lo
// reemplaza en su posición preservando el orden de registro.
func (r *Registry) Register(analyzer domain.FrameworkAnalyzer) {
	if analyzer == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.analyzers {
		if existing.Name() == analyzer.Name() {
			r.analyzers[i] = analyzer
			return
		}
	}
	r.analyzers = append(r.analyzers, analyzer)
}

// Analyzers devuelve una copia defensiva de los analizadores registrados en
// orden determinista.
func (r *Registry) Analyzers() []domain.FrameworkAnalyzer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.FrameworkAnalyzer, len(r.analyzers))
	copy(out, r.analyzers)
	return out
}

// Detect selecciona el primer analizador que reconoce rootDir. Devuelve
// (nil, nil) si ninguno coincide. Los errores de un analizador se propagan
// sin ser tragados.
func (r *Registry) Detect(ctx context.Context, rootDir string) (domain.FrameworkAnalyzer, error) {
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, "frameworks.detect", err, "context canceled")
	}

	r.mu.RLock()
	snapshot := make([]domain.FrameworkAnalyzer, len(r.analyzers))
	copy(snapshot, r.analyzers)
	r.mu.RUnlock()

	for _, analyzer := range snapshot {
		ok, err := analyzer.Detect(ctx, rootDir)
		if err != nil {
			return nil, err
		}
		if ok {
			return analyzer, nil
		}
	}
	return nil, nil
}
