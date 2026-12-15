package domain

import (
	"context"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// SpecFetcher es el puerto de ingesta de documentos de spec.
//
// Fetch obtiene una URL concreta; Discover sondea un baseURL en busca de una
// spec OpenAPI/Swagger y devuelve además la lista determinista de URLs
// intentadas (trazabilidad para el modo --json).
type SpecFetcher interface {
	Fetch(ctx context.Context, rawURL string, headers map[string]string) (FetchedSpec, error)
	Discover(ctx context.Context, baseURL string, headers map[string]string) (FetchedSpec, []string, error)
}

// SpecParser es el puerto de traducción de una spec (OpenAPI/Swagger) al IR
// canónico. sourceType informa del origen (http-openapi | file-openapi) y
// sourceLocation se usa para resolver servers relativos y `$ref` relativos.
type SpecParser interface {
	Parse(ctx context.Context, data []byte, sourceLocation string, sourceType shared.SourceType, baseURLOverride string) (*shared.IR, error)
}

// FrameworkAnalyzer es el puerto de análisis estático de código fuente local
// (--local). Cada implementación cubre un framework (nestjs, django, ...).
type FrameworkAnalyzer interface {
	// Name devuelve el slug del framework ("nestjs"); coincide con source.framework.
	Name() string
	// Detect indica si rootDir contiene un proyecto de este framework.
	Detect(ctx context.Context, rootDir string) (bool, error)
	// Analyze produce el IR del proyecto en rootDir.
	Analyze(ctx context.Context, rootDir string) (*shared.IR, error)
}

// AnalyzerRegistry selecciona el analizador aplicable a un directorio local.
type AnalyzerRegistry interface {
	Register(analyzer FrameworkAnalyzer)
	Detect(ctx context.Context, rootDir string) (FrameworkAnalyzer, error)
}
