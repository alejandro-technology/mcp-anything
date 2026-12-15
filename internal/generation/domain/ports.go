package domain

import (
	"context"
	"io/fs"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// GeneratedFile es un fichero producido por el generador, con ruta relativa a la raíz del proyecto.
// La ruta usa separadores "/" independientemente del sistema operativo.
type GeneratedFile struct {
	Path    string
	Content []byte
	Mode    fs.FileMode
}

// GenerationResult resume lo que se generó y dónde.
type GenerationResult struct {
	OutDir    string
	Files     []string
	Groups    []string
	ToolCount int
	Transport TransportMode
}

// ProjectGenerator produce en memoria los ficheros de un proyecto MCP a partir del IR.
// Debe ser determinista: mismo IR y opciones ⇒ mismos ficheros y bytes.
type ProjectGenerator interface {
	Generate(ctx context.Context, ir *shared.IR, opts GenerateOptions) ([]GeneratedFile, error)
}

// FileWriter persiste ficheros generados bajo outDir.
type FileWriter interface {
	WriteFiles(ctx context.Context, outDir string, files []GeneratedFile) error
}
