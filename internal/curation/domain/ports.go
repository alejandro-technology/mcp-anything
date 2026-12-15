package domain

import (
	"context"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// IRRepository es el puerto de persistencia del IR canónico.
type IRRepository interface {
	// Load lee y valida un IR desde la ruta indicada.
	Load(ctx context.Context, path string) (*shared.IR, shared.Diagnostics, error)
	// Save valida y persiste un IR en la ruta indicada.
	Save(ctx context.Context, path string, ir *shared.IR) (shared.Diagnostics, error)
}
