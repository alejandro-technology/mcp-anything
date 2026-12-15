// Command mcp-anything es el entrypoint de la CLI.
//
// Fase 0: solo expone `version`. El router completo (generate, scan, verify)
// y el composition root con inyección manual llegan en Fase 1.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// version se sobrescribe en build con -ldflags "-X main.version=...".
var version = "0.0.0-dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "mcp-anything %s (IR %s)\n", version, domain.IRVersion)
		return 0
	case "generate", "scan", "verify":
		fmt.Fprintf(stderr, "mcp-anything: el comando %q aún no está implementado (Fase 1)\n", args[0])
		return 2
	case "help", "--help", "-h":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "mcp-anything: comando desconocido %q\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything <comando> [flags]

Comandos:
  generate   Genera un servidor MCP TypeScript (Fase 1)
  scan       Escanea una fuente y emite mcp-anything.ir.json (Fase 1)
  verify     Verifica un MCP generado: tsc + handshake stdio/HTTP (Fase 1)
  version    Muestra la versión de la CLI y del IR
`)
}
