// Package typescript implementa domain.ProjectGenerator: produce un proyecto MCP TypeScript
// con Clean Architecture modular (src/shared + src/modules/<group>/{domain,application,infrastructure})
// alineado con testdata/reference/petstore-mini-mcp/.
package typescript

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"sort"
	"strings"
	"text/template"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

//go:embed templates
var templatesFS embed.FS

const (
	staticRoot    = "templates/static"
	stdioTemplate = "src/mcp/stdio.transport.ts"
	httpTemplate  = "src/mcp/http.transport.ts"
	irFileName    = "mcp-anything.ir.json"
	// Versiones de dependencias del proyecto generado (alineadas con la plantilla de referencia).
	sdkVersion        = "^1.32.2"
	zodVersion        = "^4.6.7"
	nodeTypesVersion  = "^24.19.5"
	tscAliasVersion   = "^1.8.16"
	tsxVersion        = "^4.23.16"
	typescriptVersion = "^7.0.2"
)

var tmpl = template.Must(
	template.New("ts").
		Funcs(template.FuncMap{"js": JSString}).
		ParseFS(templatesFS, "templates/*.tmpl"),
)

// Generator es la implementación TypeScript de domain.ProjectGenerator.
type Generator struct{}

var _ domain.ProjectGenerator = (*Generator)(nil)

// NewGenerator crea el generador TypeScript.
func NewGenerator() *Generator { return &Generator{} }

// Generate produce todos los ficheros del proyecto en memoria, ordenados por ruta.
// Es determinista: mismo IR y opciones ⇒ mismos bytes.
func (g *Generator) Generate(ctx context.Context, ir *shared.IR, opts domain.GenerateOptions) ([]domain.GeneratedFile, error) {
	const op = "generation.typescript"
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if _, err := ir.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindGeneration, op, err, "generación cancelada")
	}

	p, err := buildProject(ir, opts)
	if err != nil {
		return nil, err
	}

	var files []domain.GeneratedFile
	add := func(p string, content []byte) {
		files = append(files, domain.GeneratedFile{Path: p, Content: content, Mode: 0o644})
	}

	pkg, err := renderPackageJSON(p)
	if err != nil {
		return nil, err
	}
	add("package.json", pkg)

	if err := copyStatic(p, add); err != nil {
		return nil, err
	}

	rendered := []struct{ tmpl, dest string }{
		{"env.example.tmpl", ".env.example"},
		{"README.md.tmpl", "README.md"},
		{"index.ts.tmpl", "src/index.ts"},
		{"composition.ts.tmpl", "src/config/composition.ts"},
		{"config.ts.tmpl", "src/config/config.ts"},
		{"instructions.ts.tmpl", "src/mcp/instructions.ts"},
		{"server.factory.ts.tmpl", "src/mcp/server.factory.ts"},
	}
	for _, r := range rendered {
		content, err := render(r.tmpl, p)
		if err != nil {
			return nil, err
		}
		add(r.dest, content)
	}

	if opts.SaveIR {
		data, _, err := shared.Marshal(ir)
		if err != nil {
			return nil, err
		}
		add(irFileName, data)
	}

	for _, g := range p.Groups {
		base := "src/modules/" + g.Slug
		modFiles := []struct{ tmpl, dest string }{
			{"module.schemas.ts.tmpl", base + "/domain/" + g.Slug + ".schemas.ts"},
			{"module.repository.port.ts.tmpl", base + "/domain/" + g.Slug + ".repository.port.ts"},
			{"module.use-cases.ts.tmpl", base + "/application/" + g.Slug + ".use-cases.ts"},
			{"module.http.repository.ts.tmpl", base + "/infrastructure/" + g.Slug + ".http.repository.ts"},
			{"module.mcp.tools.ts.tmpl", base + "/infrastructure/" + g.Slug + ".mcp.tools.ts"},
		}
		for _, mf := range modFiles {
			content, err := render(mf.tmpl, g)
			if err != nil {
				return nil, err
			}
			add(mf.dest, content)
		}
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// render ejecuta una plantilla de texto y normaliza el final de línea (exactamente un "\n").
func render(name string, data any) ([]byte, error) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, shared.WrapErr(shared.KindGeneration, "generation.template", err, "no se pudo renderizar %s", name)
	}
	return normalizeEOF(buf.Bytes()), nil
}

// normalizeEOF elimina líneas vacías al inicio y al final, y termina el fichero en un único "\n".
func normalizeEOF(b []byte) []byte {
	trimmed := bytes.Trim(b, "\n")
	return append(trimmed, '\n')
}

// copyStatic añade los ficheros sin plantillas (idénticos en todos los proyectos),
// omitiendo los transportes que no se han solicitado.
func copyStatic(p *project, add func(string, []byte)) error {
	return fs.WalkDir(templatesFS, staticRoot, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		dest := strings.TrimPrefix(file, staticRoot+"/")
		if dest == stdioTemplate && !p.HasStdio {
			return nil
		}
		if dest == httpTemplate && !p.HasHTTP {
			return nil
		}
		data, err := templatesFS.ReadFile(file)
		if err != nil {
			return shared.WrapErr(shared.KindGeneration, "generation.static", err, "no se pudo leer %s", file)
		}
		add(dest, data)
		return nil
	})
}

// packageJSON sigue el orden de claves de la plantilla de referencia; encoding/json ordena
// las claves de los mapas, así que la salida es determinista.
type packageJSON struct {
	Name            string            `json:"name"`
	Version         string            `json:"version"`
	Description     string            `json:"description"`
	Private         bool              `json:"private"`
	Type            string            `json:"type"`
	Bin             map[string]string `json:"bin"`
	Engines         map[string]string `json:"engines"`
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func renderPackageJSON(p *project) ([]byte, error) {
	scripts := map[string]string{
		"build":       "tsc -p tsconfig.json && tsc-alias -p tsconfig.json",
		"typecheck":   "tsc -p tsconfig.json --noEmit",
		"start":       "node dist/index.js",
		"dev":         "tsx src/index.ts",
		"dev:inspect": "npx -y @modelcontextprotocol/inspector npx tsx src/index.ts",
	}
	if p.HasHTTP {
		scripts["start:http"] = "MCP_TRANSPORT=http node dist/index.js"
	}

	doc := packageJSON{
		Name:        p.Name,
		Version:     p.Version,
		Description: p.Description,
		Private:     true,
		Type:        "module",
		Bin:         map[string]string{p.Name: "dist/index.js"},
		Engines:     map[string]string{"node": ">=20"},
		Scripts:     scripts,
		Dependencies: map[string]string{
			"@modelcontextprotocol/sdk": sdkVersion,
			"zod":                       zodVersion,
		},
		DevDependencies: map[string]string{
			"@types/node": nodeTypesVersion,
			"tsc-alias":   tscAliasVersion,
			"tsx":         tsxVersion,
			"typescript":  typescriptVersion,
		},
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return nil, shared.WrapErr(shared.KindGeneration, "generation.package_json", err, "no se pudo serializar package.json")
	}
	return buf.Bytes(), nil
}
