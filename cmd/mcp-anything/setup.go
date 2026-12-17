package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/setup"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

type setupSkillJSON struct {
	OK      bool              `json:"ok"`
	Command string            `json:"command"`
	Result  setup.SkillResult `json:"result"`
}

type setupMCPJSON struct {
	OK      bool            `json:"ok"`
	Command string          `json:"command"`
	Result  setup.MCPResult `json:"result"`
}

func runSetup(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		setupUsage(stderr)
		return exitInvalidInput
	}

	switch args[0] {
	case "skill":
		return runSetupSkill(args[1:], stdout, stderr)
	case "mcp":
		return runSetupMCP(args[1:], stdout, stderr)
	case "help", "--help", "-h":
		setupUsage(stdout)
		return exitOK
	default:
		err := shared.NewErr(shared.KindInvalidInput, "cli.setup", "subcomando de setup desconocido %q (valores: skill | mcp)", args[0])
		writeError("setup", err, false, stdout, stderr)
		setupUsage(stderr)
		return exitCodeFor(err)
	}
}

func runSetupSkill(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup skill", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	localFlag := fs.Bool("local", false, "Instala la skill en el proyecto actual (default)")
	globalFlag := fs.Bool("global", false, "Instala la skill de forma global en tu HOME")
	clientFlag := fs.String("client", "", "Cliente opcional: antigravity | claude-code | claude-desktop | codex | opencode | vscode (default: estándar .agents/skills)")
	pathFlag := fs.String("path", "", "Ruta explícita destino para SKILL.md (sobrescribe el path por defecto)")
	dryRun := fs.Bool("dry-run", false, "Muestra la ruta y estado sin escribir archivos en disco")
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"client": true, "path": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			setupSkillUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.skill", err, "flags inválidos")
		writeError("setup.skill", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.setup.skill", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("setup.skill", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if *localFlag && *globalFlag {
		e := shared.NewErr(shared.KindInvalidInput, "cli.setup.skill", "usa solo uno de --local o --global")
		writeError("setup.skill", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	var client setup.Client
	if strings.TrimSpace(*clientFlag) != "" {
		c, err := setup.ParseClient(*clientFlag)
		if err != nil {
			e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.skill", err, "cliente inválido")
			writeError("setup.skill", e, *jsonOut, stdout, stderr)
			return exitCodeFor(e)
		}
		client = c
	}

	scope := setup.ScopeLocal
	if *globalFlag {
		scope = setup.ScopeGlobal
	}

	env, err := setup.DefaultEnv()
	if err != nil {
		e := shared.WrapErr(shared.KindIO, "cli.setup.skill", err, "error resolviendo entorno")
		writeError("setup.skill", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	res, err := setup.InstallSkill(setup.SkillOptions{
		Client:       client,
		Scope:        scope,
		OverridePath: *pathFlag,
		DryRun:       *dryRun,
		Env:          env,
	})
	if err != nil {
		e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.skill", err, "no se pudo instalar la skill")
		writeError("setup.skill", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	if *jsonOut {
		writeJSON(stdout, setupSkillJSON{
			OK:      true,
			Command: "setup.skill",
			Result:  res,
		})
		return exitOK
	}

	if res.DryRun {
		fmt.Fprintf(stdout, "[dry-run] Skill oficial (%s): %s (%s)\n", res.Scope, res.Path, res.Status)
		return exitOK
	}
	fmt.Fprintf(stdout, "Skill oficial (%s): %s (%s, %d bytes)\n", res.Scope, res.Path, res.Status, res.Bytes)
	return exitOK
}

func runSetupMCP(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	clientFlag := fs.String("client", "", "Cliente MCP destino (requerido): antigravity | claude-code | claude-desktop | codex | opencode | vscode")
	localFlag := fs.Bool("local", false, "Configura el MCP en el proyecto actual (si el cliente lo soporta)")
	globalFlag := fs.Bool("global", false, "Configura el MCP de forma global para el usuario")
	commandFlag := fs.String("command", "mcp-anything", "Comando/ruta del binario mcp-anything para transporte stdio")
	urlFlag := fs.String("url", "", "URL de Streamable HTTP (p. ej. http://127.0.0.1:3001/mcp) en lugar de stdio")
	pathFlag := fs.String("path", "", "Ruta explícita del archivo de configuración (sobrescribe el path por defecto)")
	dryRun := fs.Bool("dry-run", false, "Muestra el archivo resultante sin escribir cambios en disco")
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"client": true, "command": true, "url": true, "path": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			setupMCPUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.mcp", err, "flags inválidos")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.setup.mcp", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if *localFlag && *globalFlag {
		e := shared.NewErr(shared.KindInvalidInput, "cli.setup.mcp", "usa solo uno de --local o --global")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if strings.TrimSpace(*clientFlag) == "" {
		e := shared.NewErr(shared.KindInvalidInput, "cli.setup.mcp", "indica el cliente con --client <antigravity|claude-code|claude-desktop|codex|opencode|vscode>")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	client, err := setup.ParseClient(*clientFlag)
	if err != nil {
		e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.mcp", err, "cliente inválido")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	var scope setup.Scope
	switch {
	case *localFlag:
		scope = setup.ScopeLocal
	case *globalFlag:
		scope = setup.ScopeGlobal
	default:
		scope = setup.DefaultMCPScope(client)
	}

	env, err := setup.DefaultEnv()
	if err != nil {
		e := shared.WrapErr(shared.KindIO, "cli.setup.mcp", err, "error resolviendo entorno")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	res, err := setup.ConfigureMCP(setup.MCPOptions{
		Client:       client,
		Scope:        scope,
		Command:      *commandFlag,
		URL:          *urlFlag,
		OverridePath: *pathFlag,
		DryRun:       *dryRun,
		Env:          env,
	})
	if err != nil {
		e := shared.WrapErr(shared.KindInvalidInput, "cli.setup.mcp", err, "no se pudo configurar el servidor MCP")
		writeError("setup.mcp", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	if *jsonOut {
		writeJSON(stdout, setupMCPJSON{
			OK:      true,
			Command: "setup.mcp",
			Result:  res,
		})
		return exitOK
	}

	if res.DryRun {
		fmt.Fprintf(stdout, "[dry-run] MCP %s (%s, %s): %s (%s)\n", res.Client, res.Scope, res.Transport, res.Path, res.Status)
		if res.Preview != "" {
			fmt.Fprintf(stdout, "\n%s", res.Preview)
		}
		fmt.Fprintf(stdout, "\nNota: %s\n", res.RestartHint)
		return exitOK
	}

	fmt.Fprintf(stdout, "MCP configurado para %s (%s, %s): %s (%s)\n", res.Client, res.Scope, res.Transport, res.Path, res.Status)
	fmt.Fprintf(stdout, "Nota: %s\n", res.RestartHint)
	return exitOK
}

func setupUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything setup <skill|mcp> [flags]

Subcomandos:
  skill   Instala la skill oficial embebida (SKILL.md) en el proyecto o de forma global
  mcp     Configura el servidor MCP de mcp-anything en un cliente (merge no destructivo)

Clientes soportados:
  antigravity | claude-code | claude-desktop | codex | opencode | vscode

Usa "mcp-anything setup <subcomando> --help" para ver todos los flags.
`)
}

func setupSkillUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything setup skill [flags]

Flags:
  --local              Instala en el proyecto actual (default: .agents/skills/mcp-anything/SKILL.md)
  --global             Instala de forma global en HOME (default: ~/.agents/skills/mcp-anything/SKILL.md)
  --client <nombre>    Usa la ruta nativa del cliente: antigravity | claude-code | claude-desktop | codex | opencode | vscode
  --path <archivo>     Ruta destino explícita para SKILL.md
  --dry-run            Muestra el resultado sin escribir en disco
  --json               Emite salida estructurada JSON en stdout
`)
}

func setupMCPUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything setup mcp --client <nombre> [flags]

Flags:
  --client <nombre>    Cliente destino (requerido): antigravity | claude-code | claude-desktop | codex | opencode | vscode
  --local              Configura el MCP en el proyecto actual (default para vscode; soportado también en claude-code, codex, opencode)
  --global             Configura el MCP de forma global (default para antigravity, claude-code, claude-desktop, codex, opencode)
  --command <bin>      Binario o ruta absoluta para stdio (default: mcp-anything)
  --url <http-url>     Configura Streamable HTTP (p. ej. http://127.0.0.1:3001/mcp) en lugar de stdio
  --path <archivo>     Ruta explícita del archivo de configuración
  --dry-run            Previsualiza el archivo resultante sin modificar disco
  --json               Emite salida estructurada JSON en stdout

Nota: Tras configurar un nuevo servidor MCP, reinicia o recarga tu cliente/harness para activarlo.
`)
}
