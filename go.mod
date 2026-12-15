module github.com/alejandro-technology/mcp-anything

go 1.23

// Única dependencia externa permitida (docs/02-arquitectura.md §3).
// Se consumirá desde internal/discovery/infrastructure/openapi (Fase 1).
require gopkg.in/yaml.v3 v3.0.1
