package domain

import (
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// SourceTarget describe qué debe ingestar un caso de uso de discovery.
//
// Un mismo struct cubre los tres modos de la CLI (--http, --spec, --local):
// cada caso de uso interpreta el campo que le corresponde y ignora el resto.
// Documentación de diseño: docs/02-arquitectura.md §4.
type SourceTarget struct {
	// URL es el endpoint a descubrir o la spec remota (--http / --spec https://...).
	URL string
	// FilePath es la ruta local de una spec OpenAPI/Swagger (--spec <file>).
	FilePath string
	// LocalDir es el directorio raíz del proyecto a analizar (--local <dir>).
	LocalDir string
	// Headers son cabeceras HTTP adicionales para autenticar la lectura de la spec.
	Headers map[string]string
	// BaseURLOverride fuerza api.baseUrl cuando la fuente no declara servers (o miente).
	BaseURLOverride string
}

// FetchedSpec es el documento crudo obtenido por un SpecFetcher, junto con la
// trazabilidad necesaria para resolver `$ref` relativos y reconstruir servers.
type FetchedSpec struct {
	Data        []byte
	ContentType string
	SourceURL   string
	FinalURL    string
}

// DiscoveryResult es la salida común de los casos de uso de discovery.
//
// Warnings transporta los diagnósticos no bloqueantes producidos durante la
// ingesta (además de los ya incluidos dentro de IR.Warnings).
type DiscoveryResult struct {
	IR             *shared.IR
	DiscoveredFrom string
	TriedURLs      []string
	Warnings       shared.Diagnostics
}
