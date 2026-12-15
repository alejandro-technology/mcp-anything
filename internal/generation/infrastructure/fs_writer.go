package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

const (
	dirPerm  fs.FileMode = 0o755
	filePerm fs.FileMode = 0o644
)

// FSWriter implementa domain.FileWriter sobre el sistema de archivos local.
//
// Garantías:
//   - Valida todas las rutas antes de escribir nada (sin escrituras parciales por rutas inválidas).
//   - Rechaza rutas absolutas, con ".." o que escapen de outDir (path traversal).
//   - Rechaza duplicados y, salvo Overwrite, ficheros que ya existen.
//   - Nunca escribe a través de symlinks.
type FSWriter struct {
	overwrite bool
}

var _ domain.FileWriter = (*FSWriter)(nil)

// NewFSWriter crea un escritor. overwrite=true permite reemplazar ficheros existentes.
func NewFSWriter(overwrite bool) *FSWriter {
	return &FSWriter{overwrite: overwrite}
}

// WriteFiles escribe files bajo outDir creando los directorios intermedios.
func (w *FSWriter) WriteFiles(ctx context.Context, outDir string, files []domain.GeneratedFile) error {
	const op = "generation.fs_writer"

	if strings.TrimSpace(outDir) == "" {
		return shared.NewErr(shared.KindIO, op, "outDir vacío")
	}
	root, err := filepath.Abs(outDir)
	if err != nil {
		return shared.WrapErr(shared.KindIO, op, err, "no se pudo resolver %q", outDir)
	}
	if err := os.MkdirAll(root, dirPerm); err != nil {
		return shared.WrapErr(shared.KindIO, op, err, "no se pudo crear %q", root)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return shared.WrapErr(shared.KindIO, op, err, "no se pudo resolver %q", root)
	}

	// Fase 1: validar todo antes de tocar el disco.
	plan, err := w.plan(root, files)
	if err != nil {
		return err
	}

	// Fase 2: escribir.
	for _, item := range plan {
		if err := ctx.Err(); err != nil {
			return shared.WrapErr(shared.KindIO, op, err, "escritura cancelada")
		}
		if err := os.MkdirAll(filepath.Dir(item.target), dirPerm); err != nil {
			return shared.WrapErr(shared.KindIO, op, err, "no se pudo crear el directorio de %q", item.rel)
		}
		if err := ensureInside(realRoot, filepath.Dir(item.target)); err != nil {
			return err
		}
		if err := os.WriteFile(item.target, item.content, item.mode); err != nil {
			return shared.WrapErr(shared.KindIO, op, err, "no se pudo escribir %q", item.rel)
		}
	}
	return nil
}

type plannedWrite struct {
	rel     string
	target  string
	content []byte
	mode    fs.FileMode
}

func (w *FSWriter) plan(root string, files []domain.GeneratedFile) ([]plannedWrite, error) {
	const op = "generation.fs_writer"
	seen := make(map[string]bool, len(files))
	out := make([]plannedWrite, 0, len(files))

	for _, f := range files {
		rel, err := cleanRelPath(f.Path)
		if err != nil {
			return nil, err
		}
		if seen[rel] {
			return nil, shared.NewErr(shared.KindIO, op, "fichero duplicado %q", rel)
		}
		seen[rel] = true

		target := filepath.Join(root, filepath.FromSlash(rel))
		if !within(root, target) {
			return nil, shared.NewErr(shared.KindIO, op, "la ruta %q escapa de outDir", f.Path)
		}

		info, err := os.Lstat(target)
		switch {
		case err == nil:
			if info.Mode()&fs.ModeSymlink != 0 {
				return nil, shared.NewErr(shared.KindIO, op, "%q es un symlink; no se escribe a través de enlaces", rel)
			}
			if info.IsDir() {
				return nil, shared.NewErr(shared.KindIO, op, "%q es un directorio", rel)
			}
			if !w.overwrite {
				return nil, shared.NewErr(shared.KindIO, op, "%q ya existe (usa overwrite para reemplazarlo)", rel)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, shared.WrapErr(shared.KindIO, op, err, "no se pudo inspeccionar %q", rel)
		}

		mode := f.Mode
		if mode == 0 {
			mode = filePerm
		}
		out = append(out, plannedWrite{rel: rel, target: target, content: f.Content, mode: mode.Perm()})
	}
	return out, nil
}

// cleanRelPath valida una ruta relativa "/"-separada y la normaliza al formato del SO.
func cleanRelPath(p string) (string, error) {
	const op = "generation.fs_writer"
	if p == "" {
		return "", shared.NewErr(shared.KindIO, op, "ruta vacía")
	}
	if strings.ContainsRune(p, '\\') || strings.ContainsRune(p, 0) {
		return "", shared.NewErr(shared.KindIO, op, "ruta %q contiene caracteres no permitidos", p)
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) || (len(p) > 1 && p[1] == ':') {
		return "", shared.NewErr(shared.KindIO, op, "la ruta %q debe ser relativa", p)
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", shared.NewErr(shared.KindIO, op, "la ruta %q escapa del directorio de salida", p)
	}
	return clean, nil
}

// within indica si target queda dentro de root (ambos absolutos y limpios).
func within(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ensureInside verifica, tras crear directorios, que el directorio resuelto (sin symlinks)
// sigue dentro de la raíz real.
func ensureInside(realRoot, dir string) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return shared.WrapErr(shared.KindIO, "generation.fs_writer", err, "no se pudo resolver %q", dir)
	}
	if !within(realRoot, resolved) {
		return shared.NewErr(shared.KindIO, "generation.fs_writer", fmt.Sprintf("%q escapa de outDir mediante symlinks", dir))
	}
	return nil
}
