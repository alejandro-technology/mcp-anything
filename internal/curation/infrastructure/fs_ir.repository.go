package infrastructure

import (
	"context"
	"os"
	"path/filepath"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// FSIRRepository implementa domain.IRRepository sobre el sistema de archivos.
type FSIRRepository struct{}

// NewFSIRRepository construye el repositorio.
func NewFSIRRepository() *FSIRRepository { return &FSIRRepository{} }

var _ domain.IRRepository = (*FSIRRepository)(nil)

// Load lee el archivo y lo decodifica con shared.Unmarshal (validación estricta).
func (r *FSIRRepository) Load(ctx context.Context, path string) (*shared.IR, shared.Diagnostics, error) {
	const op = "curation.fs.load"
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, shared.WrapErr(shared.KindIO, op, err, "contexto cancelado")
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, shared.WrapErr(shared.KindIO, op, err, "no se pudo leer el IR en %q", path)
	}
	return shared.Unmarshal(data)
}

// Save serializa el IR con shared.Marshal y lo escribe de forma atómica
// (temp + rename) creando los directorios padre necesarios.
func (r *FSIRRepository) Save(ctx context.Context, path string, ir *shared.IR) (shared.Diagnostics, error) {
	const op = "curation.fs.save"
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, shared.WrapErr(shared.KindIO, op, err, "contexto cancelado")
		}
	}
	if ir == nil {
		d := shared.Diagnostics{shared.NewError(shared.CodeRequired, "", "el IR es nil")}
		err := &shared.Error{Kind: shared.KindInvalidIR, Op: op, Message: "IR nil", Diagnostics: d}
		return d, err
	}

	data, diags, err := shared.Marshal(ir)
	if err != nil {
		return diags, err
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo crear el directorio %q", dir)
	}

	tmp, err := os.CreateTemp(dir, ".mcp-anything-ir-*.tmp")
	if err != nil {
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo crear archivo temporal en %q", dir)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo ajustar permisos del IR temporal")
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo escribir el IR temporal")
	}
	if err := tmp.Close(); err != nil {
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo cerrar el IR temporal")
	}
	if err := os.Rename(tmpName, path); err != nil {
		return diags, shared.WrapErr(shared.KindIO, op, err, "no se pudo mover el IR a %q", path)
	}
	cleanup = false
	return diags, nil
}
