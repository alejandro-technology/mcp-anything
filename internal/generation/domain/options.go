package domain

import (
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TransportMode indica qué transportes MCP expone el servidor generado.
type TransportMode string

const (
	// TransportStdio genera solo transporte stdio (clientes locales / IDEs).
	TransportStdio TransportMode = "stdio"
	// TransportHTTP genera solo Streamable HTTP en /mcp.
	TransportHTTP TransportMode = "http"
	// TransportBoth genera stdio (por defecto) y Streamable HTTP, conmutables por MCP_TRANSPORT.
	TransportBoth TransportMode = "both"
)

// Valid indica si el modo es conocido.
func (m TransportMode) Valid() bool {
	switch m {
	case TransportStdio, TransportHTTP, TransportBoth:
		return true
	}
	return false
}

// IncludesStdio indica si el proyecto generado incluye transporte stdio.
func (m TransportMode) IncludesStdio() bool {
	return m == TransportStdio || m == TransportBoth
}

// IncludesHTTP indica si el proyecto generado incluye transporte Streamable HTTP.
func (m TransportMode) IncludesHTTP() bool {
	return m == TransportHTTP || m == TransportBoth
}

// GenerateOptions parametriza la generación de un proyecto MCP.
type GenerateOptions struct {
	// OutDir es el directorio de salida (se crea si no existe).
	OutDir string
	// Transport selecciona los transportes MCP a generar.
	Transport TransportMode
	// SaveIR indica si se copia mcp-anything.ir.json dentro del proyecto generado.
	SaveIR bool
	// Overwrite permite sobrescribir ficheros existentes en OutDir.
	Overwrite bool
}

// Validate comprueba que las opciones son utilizables. Devuelve un *shared.Error
// de categoría KindInvalidInput.
func (o GenerateOptions) Validate() error {
	const op = "generation.options"
	if strings.TrimSpace(o.OutDir) == "" {
		return shared.NewErr(shared.KindInvalidInput, op, "el directorio de salida (OutDir) es obligatorio")
	}
	if !o.Transport.Valid() {
		return shared.NewErr(shared.KindInvalidInput, op,
			"transporte %q desconocido (stdio | http | both)", o.Transport)
	}
	return nil
}
