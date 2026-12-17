// Command mcp-anything es el entrypoint CLI y composition root con inyección
// manual de dependencias de Mcp-Anything.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	curationapp "github.com/alejandro-technology/mcp-anything/internal/curation/application"
	curationdomain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	curationinfra "github.com/alejandro-technology/mcp-anything/internal/curation/infrastructure"
	discoveryapp "github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	discoverydomain "github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	discoveryframeworks "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks"
	discoveryaspnet "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/aspnet"
	discoverychi "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/chi"
	discoveryecho "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/echo"
	discoveryexpress "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/express"
	discoveryfastify "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/fastify"
	discoveryfiber "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/fiber"
	discoverygin "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/gin"
	discoveryhono "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/hono"
	discoverynestjs "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/nestjs"
	discoveryspring "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/spring"
	discoverystdlib "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/stdlib"
	discoveryhttp "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/http"
	discoveryopenapi "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/openapi"
	genapp "github.com/alejandro-technology/mcp-anything/internal/generation/application"
	gendomain "github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	geninfra "github.com/alejandro-technology/mcp-anything/internal/generation/infrastructure"
	gents "github.com/alejandro-technology/mcp-anything/internal/generation/infrastructure/typescript"
	"github.com/alejandro-technology/mcp-anything/internal/mcpserver"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	verifyapp "github.com/alejandro-technology/mcp-anything/internal/verification/application"
	verifydomain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
	verifyinfra "github.com/alejandro-technology/mcp-anything/internal/verification/infrastructure"
)

// version se sobrescribe en build con -ldflags "-X main.version=...".
var version = "0.4.0-dev"

// Códigos de salida deterministas (contrato Agent-First / CI).
const (
	exitOK           = 0
	exitInternal     = 1
	exitInvalidInput = 2
	exitDiscovery    = 3
	exitInvalidIR    = 4
	exitIOOrNetwork  = 5
	exitGeneration   = 6
	exitVerification = 7
)

type cliApp struct {
	discoverHTTP *discoveryapp.DiscoverHTTPUseCase
	parseSpec    *discoveryapp.ParseSpecUseCase
	analyzeLocal *discoveryapp.AnalyzeLocalUseCase

	curateIR *curationapp.CurateIRUseCase
	syncIR   *curationapp.SyncIRUseCase
	loadIR   *curationapp.LoadIRUseCase
	saveIR   *curationapp.SaveIRUseCase

	generator gendomain.ProjectGenerator
	newWriter func(overwrite bool) gendomain.FileWriter

	verifyProject *verifyapp.VerifyProjectUseCase
}

func newDefaultApp() *cliApp {
	fetcher := discoveryhttp.NewHTTPFetcher(nil)
	parser := discoveryopenapi.NewParser()
	// Orden crítico de detección:
	// - JS/TS: nestjs SIEMPRE antes de fastify, hono y express.
	// - Go: gin, echo, fiber, chi SIEMPRE antes de stdlib (net/http fallback).
	registry := discoveryframeworks.NewRegistry(
		discoverynestjs.NewAnalyzer(),
		discoveryfastify.NewAnalyzer(),
		discoveryhono.NewAnalyzer(),
		discoveryexpress.NewAnalyzer(),
		discoverygin.NewAnalyzer(),
		discoveryecho.NewAnalyzer(),
		discoveryfiber.NewAnalyzer(),
		discoverychi.NewAnalyzer(),
		discoverystdlib.NewAnalyzer(),
		discoveryaspnet.NewAnalyzer(),
		discoveryspring.NewAnalyzer(),
	)
	irRepo := curationinfra.NewFSIRRepository()
	curateUC := curationapp.NewCurateIRUseCase()

	return &cliApp{
		discoverHTTP: discoveryapp.NewDiscoverHTTPUseCase(fetcher, parser),
		parseSpec:    discoveryapp.NewParseSpecUseCase(fetcher, parser),
		analyzeLocal: discoveryapp.NewAnalyzeLocalUseCase(registry),

		curateIR: curateUC,
		syncIR:   curationapp.NewSyncIRUseCase(curateUC),
		loadIR:   curationapp.NewLoadIRUseCase(irRepo),
		saveIR:   curationapp.NewSaveIRUseCase(irRepo),

		generator: gents.NewGenerator(),
		newWriter: func(overwrite bool) gendomain.FileWriter {
			return geninfra.NewFSWriter(overwrite)
		},

		verifyProject: verifyapp.NewVerifyProjectUseCase(
			verifyinfra.NewNodeBuildChecker(),
			verifyinfra.NewStdioHandshakeChecker(),
			verifyinfra.NewHTTPHandshakeChecker(),
		),
	}
}

func main() {
	os.Exit(run(context.Background(), newDefaultApp(), os.Args[1:], os.Stdout, os.Stderr))
}

func run(ctx context.Context, app *cliApp, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return exitInvalidInput
	}

	switch args[0] {
	case "version", "--version", "-v":
		return runVersion(args[1:], stdout, stderr)
	case "scan":
		return app.runScan(ctx, args[1:], stdout, stderr)
	case "sync":
		return app.runSync(ctx, args[1:], stdout, stderr)
	case "generate":
		return app.runGenerate(ctx, args[1:], stdout, stderr)
	case "verify":
		return app.runVerify(ctx, args[1:], stdout, stderr)
	case "mcp":
		return app.runMCP(ctx, args[1:], stdout, stderr)
	case "setup":
		return runSetup(args[1:], stdout, stderr)
	case "help", "--help", "-h":
		usage(stdout)
		return exitOK
	default:
		err := shared.NewErr(shared.KindInvalidInput, "cli", "comando desconocido %q", args[0])
		writeError("cli", err, false, stdout, stderr)
		usage(stderr)
		return exitCodeFor(err)
	}
}

// ---------------------------------------------------------------------------
// version
// ---------------------------------------------------------------------------

type versionJSON struct {
	OK        bool   `json:"ok"`
	Command   string `json:"command"`
	Version   string `json:"version"`
	IRVersion string `json:"irVersion"`
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "Salida estructurada en JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, "Uso: mcp-anything version [--json]")
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.version", err, "flags inválidos")
		writeError("version", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	if *jsonOut {
		writeJSON(stdout, versionJSON{
			OK:        true,
			Command:   "version",
			Version:   version,
			IRVersion: shared.IRVersion,
		})
		return exitOK
	}
	fmt.Fprintf(stdout, "mcp-anything %s (IR %s)\n", version, shared.IRVersion)
	return exitOK
}

// ---------------------------------------------------------------------------
// scan
// ---------------------------------------------------------------------------

type apiSummaryJSON struct {
	Name               string                    `json:"name"`
	Title              string                    `json:"title"`
	Version            string                    `json:"version"`
	BaseURL            string                    `json:"baseUrl"`
	InstructionsSource shared.InstructionsSource `json:"instructionsSource"`
}

type scanJSON struct {
	OK                      bool               `json:"ok"`
	Command                 string             `json:"command"`
	Out                     string             `json:"out"`
	DiscoveredFrom          string             `json:"discoveredFrom,omitempty"`
	Source                  shared.SourceInfo  `json:"source"`
	API                     apiSummaryJSON     `json:"api"`
	Groups                  []string           `json:"groups"`
	ToolCount               int                `json:"toolCount"`
	SynthesizedDescriptions int                `json:"synthesizedDescriptions"`
	Warnings                shared.Diagnostics `json:"warnings"`
}

func (a *cliApp) runScan(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	httpURL := fs.String("http", "", "URL base de una API HTTP para auto-discovery OpenAPI/Swagger")
	specPath := fs.String("spec", "", "Ruta local o URL directa de una spec OpenAPI/Swagger (JSON o YAML)")
	localDir := fs.String("local", "", "Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)")
	outFile := fs.String("out", "./mcp-anything.ir.json", "Archivo de salida para el IR canónico")
	baseURL := fs.String("base-url", "", "Sobrescribe api.baseUrl detectado")
	nameOverride := fs.String("name", "", "Sobrescribe api.name (normalizado a kebab-case)")
	readOnly := fs.Bool("read-only", false, "Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)")
	var includes stringSliceFlag
	var excludes stringSliceFlag
	var headers headerFlag
	fs.Var(&includes, "include", "Patrón glob o lista separada por comas de rutas/tags a incluir")
	fs.Var(&excludes, "exclude", "Patrón glob o lista separada por comas de rutas/tags a excluir")
	fs.Var(&headers, "header", `Header HTTP adicional "Nombre: Valor" (repetible)`)
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"http": true, "spec": true, "local": true, "out": true,
		"base-url": true, "name": true, "include": true, "exclude": true, "header": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			scanUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.scan", err, "flags inválidos")
		writeError("scan", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.scan", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("scan", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	discovered, err := a.discoverSource(ctx, "cli.scan", *httpURL, *specPath, *localDir, *baseURL, headers)
	if err != nil {
		writeError("scan", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        *readOnly,
		Include:         curationdomain.ParsePatternList(includes),
		Exclude:         curationdomain.ParsePatternList(excludes),
		BaseURLOverride: *baseURL,
		NameOverride:    *nameOverride,
	}
	curated, diags, err := a.curateIR.Execute(ctx, discovered.IR, filterOpts)
	if err != nil {
		writeError("scan", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	outPath := strings.TrimSpace(*outFile)
	if outPath == "" {
		outPath = "./mcp-anything.ir.json"
	}
	saveDiags, err := a.saveIR.Execute(ctx, outPath, curated)
	if err != nil {
		writeError("scan", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	allWarnings := mergeWarnings(curated.Warnings, diags, saveDiags)
	synthCount := countSynthesized(curated.Tools)
	groups := nonNilStrings(curated.Groups())

	if *jsonOut {
		writeJSON(stdout, scanJSON{
			OK:             true,
			Command:        "scan",
			Out:            outPath,
			DiscoveredFrom: discovered.DiscoveredFrom,
			Source:         curated.Source,
			API: apiSummaryJSON{
				Name:               curated.API.Name,
				Title:              curated.API.Title,
				Version:            curated.API.Version,
				BaseURL:            curated.API.BaseURL,
				InstructionsSource: curated.API.InstructionsSource,
			},
			Groups:                  groups,
			ToolCount:               len(curated.Tools),
			SynthesizedDescriptions: synthCount,
			Warnings:                allWarnings,
		})
		return exitOK
	}

	fmt.Fprintf(stdout, "IR guardado en %s\n", outPath)
	fmt.Fprintf(stdout, "  API:      %s (%s) — %s\n", curated.API.Title, curated.API.Name, curated.API.BaseURL)
	fmt.Fprintf(stdout, "  Origen:   %s (%s)\n", curated.Source.Type, curated.Source.SpecFormat)
	fmt.Fprintf(stdout, "  Tools:    %d en %d módulo(s) [%s]\n", len(curated.Tools), len(groups), strings.Join(groups, ", "))
	if synthCount > 0 {
		fmt.Fprintf(stdout, "  Curación: %d tool(s) con descriptionSource=synthesized (puedes enriquecerlas en el IR)\n", synthCount)
	}
	printWarnings(stderr, allWarnings)
	return exitOK
}

// ---------------------------------------------------------------------------
// generate
// ---------------------------------------------------------------------------

type generateJSON struct {
	OK             bool                    `json:"ok"`
	Command        string                  `json:"command"`
	OutDir         string                  `json:"outDir"`
	Transport      gendomain.TransportMode `json:"transport"`
	DiscoveredFrom string                  `json:"discoveredFrom,omitempty"`
	API            apiSummaryJSON          `json:"api"`
	Groups         []string                `json:"groups"`
	ToolCount      int                     `json:"toolCount"`
	Files          []string                `json:"files"`
	IRSaved        bool                    `json:"irSaved"`
	Warnings       shared.Diagnostics      `json:"warnings"`
}

func (a *cliApp) runGenerate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	httpURL := fs.String("http", "", "URL base de una API HTTP para auto-discovery OpenAPI/Swagger")
	specPath := fs.String("spec", "", "Ruta local o URL directa de una spec OpenAPI/Swagger (JSON o YAML)")
	localDir := fs.String("local", "", "Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)")
	fromIR := fs.String("from-ir", "", "Ruta a un mcp-anything.ir.json existente")
	outDir := fs.String("out", "", "Directorio de salida del proyecto MCP (default: ./<api-name>-mcp)")
	baseURL := fs.String("base-url", "", "Sobrescribe api.baseUrl detectado")
	nameOverride := fs.String("name", "", "Sobrescribe api.name (normalizado a kebab-case)")
	transport := fs.String("transport", string(gendomain.TransportBoth), "Transporte MCP: stdio | http | both")
	readOnly := fs.Bool("read-only", false, "Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)")
	var includes stringSliceFlag
	var excludes stringSliceFlag
	var headers headerFlag
	fs.Var(&includes, "include", "Patrón glob o lista separada por comas de rutas/tags a incluir")
	fs.Var(&excludes, "exclude", "Patrón glob o lista separada por comas de rutas/tags a excluir")
	fs.Var(&headers, "header", `Header HTTP adicional "Nombre: Valor" (repetible)`)
	saveIR := fs.Bool("save-ir", true, "Guarda mcp-anything.ir.json dentro del proyecto generado")
	overwrite := fs.Bool("overwrite", true, "Permite sobrescribir archivos existentes en --out")
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"http": true, "spec": true, "local": true, "from-ir": true, "out": true,
		"base-url": true, "name": true, "transport": true, "include": true, "exclude": true, "header": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			generateUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.generate", err, "flags inválidos")
		writeError("generate", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.generate", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("generate", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	mode := gendomain.TransportMode(strings.ToLower(strings.TrimSpace(*transport)))
	if !mode.Valid() {
		e := shared.NewErr(shared.KindInvalidInput, "cli.generate", "transporte %q inválido (valores: stdio | http | both)", *transport)
		writeError("generate", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	sources := countNonEmpty(*httpURL, *specPath, *localDir, *fromIR)
	if sources == 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.generate", "indica una fuente: --http <url>, --spec <archivo>, --local <dir> o --from-ir <archivo>")
		writeError("generate", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if sources > 1 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.generate", "usa solo una fuente a la vez (--http, --spec, --local o --from-ir)")
		writeError("generate", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        *readOnly,
		Include:         curationdomain.ParsePatternList(includes),
		Exclude:         curationdomain.ParsePatternList(excludes),
		BaseURLOverride: *baseURL,
		NameOverride:    *nameOverride,
	}

	var (
		ir             *shared.IR
		discoveredFrom string
		extraDiags     shared.Diagnostics
	)

	if strings.TrimSpace(*fromIR) != "" {
		loaded, loadDiags, err := a.loadIR.Execute(ctx, strings.TrimSpace(*fromIR))
		if err != nil {
			writeError("generate", err, *jsonOut, stdout, stderr)
			return exitCodeFor(err)
		}
		discoveredFrom = strings.TrimSpace(*fromIR)
		extraDiags = append(extraDiags, loadDiags...)
		if hasCurationOverrides(filterOpts) {
			curated, curDiags, err := a.curateIR.Execute(ctx, loaded, filterOpts)
			if err != nil {
				writeError("generate", err, *jsonOut, stdout, stderr)
				return exitCodeFor(err)
			}
			ir = curated
			extraDiags = append(extraDiags, curDiags...)
		} else {
			ir = loaded
		}
	} else {
		discovered, err := a.discoverSource(ctx, "cli.generate", *httpURL, *specPath, *localDir, *baseURL, headers)
		if err != nil {
			writeError("generate", err, *jsonOut, stdout, stderr)
			return exitCodeFor(err)
		}
		discoveredFrom = discovered.DiscoveredFrom
		curated, curDiags, err := a.curateIR.Execute(ctx, discovered.IR, filterOpts)
		if err != nil {
			writeError("generate", err, *jsonOut, stdout, stderr)
			return exitCodeFor(err)
		}
		ir = curated
		extraDiags = append(extraDiags, curDiags...)
	}

	targetOut := strings.TrimSpace(*outDir)
	if targetOut == "" {
		targetOut = defaultOutDir(ir.API.Name)
	}

	genOpts := gendomain.GenerateOptions{
		OutDir:    targetOut,
		Transport: mode,
		SaveIR:    *saveIR,
		Overwrite: *overwrite,
	}
	genUC := genapp.NewGenerateProjectUseCase(a.generator, a.newWriter(*overwrite))
	genRes, err := genUC.Execute(ctx, ir, genOpts)
	if err != nil {
		writeError("generate", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	allWarnings := mergeWarnings(ir.Warnings, extraDiags)
	groups := nonNilStrings(genRes.Groups)

	if *jsonOut {
		writeJSON(stdout, generateJSON{
			OK:             true,
			Command:        "generate",
			OutDir:         genRes.OutDir,
			Transport:      genRes.Transport,
			DiscoveredFrom: discoveredFrom,
			API: apiSummaryJSON{
				Name:               ir.API.Name,
				Title:              ir.API.Title,
				Version:            ir.API.Version,
				BaseURL:            ir.API.BaseURL,
				InstructionsSource: ir.API.InstructionsSource,
			},
			Groups:    groups,
			ToolCount: genRes.ToolCount,
			Files:     nonNilStrings(genRes.Files),
			IRSaved:   *saveIR,
			Warnings:  allWarnings,
		})
		return exitOK
	}

	fmt.Fprintf(stdout, "Proyecto MCP generado en %s\n", genRes.OutDir)
	fmt.Fprintf(stdout, "  API:        %s (%s)\n", ir.API.Title, ir.API.BaseURL)
	fmt.Fprintf(stdout, "  Transporte: %s\n", genRes.Transport)
	fmt.Fprintf(stdout, "  Módulos:    %d [%s]\n", len(groups), strings.Join(groups, ", "))
	fmt.Fprintf(stdout, "  Tools:      %d (%d archivos escritos)\n", genRes.ToolCount, len(genRes.Files))
	fmt.Fprintf(stdout, "Siguiente paso:\n  mcp-anything verify %s\n", genRes.OutDir)
	printWarnings(stderr, allWarnings)
	return exitOK
}

// ---------------------------------------------------------------------------
// verify
// ---------------------------------------------------------------------------

type verifyJSON struct {
	OK      bool                            `json:"ok"`
	Command string                          `json:"command"`
	Report  verifydomain.VerificationReport `json:"report"`
	Error   *errorPayloadJSON               `json:"error,omitempty"`
}

func (a *cliApp) runVerify(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	skipInstall := fs.Bool("skip-install", false, "Omite npm install si node_modules ya existe")
	transport := fs.String("transport", "", "Transportes a verificar: stdio | http | both (default: autodetectar)")
	timeout := fs.Duration("timeout", 0, "Timeout global de verificación (p. ej. 2m)")
	baseURL := fs.String("base-url", "", "API_BASE_URL usado durante el handshake")
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"transport": true, "timeout": true, "base-url": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			verifyUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.verify", err, "flags inválidos")
		writeError("verify", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	if fs.NArg() != 1 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.verify", "indica el directorio del proyecto MCP: mcp-anything verify <dir>")
		writeError("verify", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	projectDir := filepath.Clean(fs.Arg(0))

	var transports []string
	if t := strings.ToLower(strings.TrimSpace(*transport)); t != "" {
		switch gendomain.TransportMode(t) {
		case gendomain.TransportStdio:
			transports = []string{"stdio"}
		case gendomain.TransportHTTP:
			transports = []string{"http"}
		case gendomain.TransportBoth:
			transports = []string{"stdio", "http"}
		default:
			e := shared.NewErr(shared.KindInvalidInput, "cli.verify", "transporte %q inválido (valores: stdio | http | both)", *transport)
			writeError("verify", e, *jsonOut, stdout, stderr)
			return exitCodeFor(e)
		}
	}

	opts := verifydomain.VerifyOptions{
		ProjectDir:  projectDir,
		SkipInstall: *skipInstall,
		Transports:  transports,
		Timeout:     *timeout,
		APIBaseURL:  *baseURL,
	}

	report, err := a.verifyProject.Execute(ctx, opts)
	if *jsonOut {
		payload := verifyJSON{
			OK:      err == nil && report.Passed,
			Command: "verify",
			Report:  report,
		}
		if err != nil {
			payload.Error = buildErrorPayload(err)
		}
		writeJSON(stdout, payload)
		if err != nil {
			return exitCodeFor(err)
		}
		return exitOK
	}

	if report.Build.Passed {
		fmt.Fprintf(stdout, "[OK] build/typecheck (%dms)\n", report.Build.DurationMs)
	} else {
		fmt.Fprintf(stderr, "[FAIL] build/typecheck: %s\n", report.Build.Message)
		if report.Build.Output != "" {
			fmt.Fprintln(stderr, report.Build.Output)
		}
	}
	for _, h := range report.Handshakes {
		if h.Passed {
			fmt.Fprintf(stdout, "[OK] handshake %-5s — server=%s@%s, instructions=%d chars, tools=%d (%dms)\n",
				h.Transport, h.ServerInfo.Name, h.ServerInfo.Version, len(h.Instructions), len(h.Tools), h.DurationMs)
		} else {
			fmt.Fprintf(stderr, "[FAIL] handshake %-5s: %s\n", h.Transport, h.Error)
		}
	}
	for _, d := range report.Diagnostics {
		fmt.Fprintf(stderr, "  %s\n", d)
	}
	if err != nil {
		return exitCodeFor(err)
	}
	fmt.Fprintf(stdout, "Verificación completada con éxito en %s\n", projectDir)
	return exitOK
}

// ---------------------------------------------------------------------------
// sync
// ---------------------------------------------------------------------------

type syncJSON struct {
	OK             bool                    `json:"ok"`
	Command        string                  `json:"command"`
	IRPath         string                  `json:"irPath"`
	OutDir         string                  `json:"outDir,omitempty"`
	DryRun         bool                    `json:"dryRun"`
	Regenerated    bool                    `json:"regenerated"`
	DiscoveredFrom string                  `json:"discoveredFrom,omitempty"`
	Source         shared.SourceInfo       `json:"source"`
	API            apiSummaryJSON          `json:"api"`
	ToolCount      int                     `json:"toolCount"`
	Diff           curationdomain.SyncDiff `json:"diff"`
	Files          []string                `json:"files,omitempty"`
	Warnings       shared.Diagnostics      `json:"warnings"`
}

func (a *cliApp) runSync(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	httpURL := fs.String("http", "", "URL base de una API HTTP para auto-discovery OpenAPI/Swagger")
	specPath := fs.String("spec", "", "Ruta local o URL directa de una spec OpenAPI/Swagger (JSON o YAML)")
	localDir := fs.String("local", "", "Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)")
	irFlag := fs.String("ir", "", "Ruta al archivo mcp-anything.ir.json existente a actualizar")
	outDir := fs.String("out", "", "Directorio del proyecto MCP a re-generar tras actualizar el IR (opcional)")
	transport := fs.String("transport", string(gendomain.TransportBoth), "Transporte MCP al re-generar: stdio | http | both")
	baseURL := fs.String("base-url", "", "Sobrescribe api.baseUrl detectado")
	nameOverride := fs.String("name", "", "Sobrescribe api.name (normalizado a kebab-case)")
	readOnly := fs.Bool("read-only", false, "Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)")
	var includes stringSliceFlag
	var excludes stringSliceFlag
	var headers headerFlag
	fs.Var(&includes, "include", "Patrón glob o lista separada por comas de rutas/tags a incluir")
	fs.Var(&excludes, "exclude", "Patrón glob o lista separada por comas de rutas/tags a excluir")
	fs.Var(&headers, "header", `Header HTTP adicional "Nombre: Valor" (repetible)`)
	dryRun := fs.Bool("dry-run", false, "Calcula y muestra el diff sin modificar archivos en disco")
	jsonOut := fs.Bool("json", false, "Emite salida estructurada JSON en stdout")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"http": true, "spec": true, "local": true, "ir": true, "out": true,
		"transport": true, "base-url": true, "name": true, "include": true, "exclude": true, "header": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			syncUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.sync", err, "flags inválidos")
		writeError("sync", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.sync", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("sync", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	mode := gendomain.TransportMode(strings.ToLower(strings.TrimSpace(*transport)))
	if !mode.Valid() {
		e := shared.NewErr(shared.KindInvalidInput, "cli.sync", "transporte %q inválido (valores: stdio | http | both)", *transport)
		writeError("sync", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	irPath := strings.TrimSpace(*irFlag)
	targetOut := strings.TrimSpace(*outDir)
	if irPath == "" && targetOut != "" {
		irPath = filepath.Join(targetOut, "mcp-anything.ir.json")
	}
	if irPath == "" {
		e := shared.NewErr(shared.KindInvalidInput, "cli.sync", "indica el IR existente con --ir <mcp-anything.ir.json>")
		writeError("sync", e, *jsonOut, stdout, stderr)
		return exitCodeFor(e)
	}

	existingIR, loadDiags, err := a.loadIR.Execute(ctx, irPath)
	if err != nil {
		writeError("sync", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	discovered, err := a.discoverSource(ctx, "cli.sync", *httpURL, *specPath, *localDir, *baseURL, headers)
	if err != nil {
		writeError("sync", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        *readOnly,
		Include:         curationdomain.ParsePatternList(includes),
		Exclude:         curationdomain.ParsePatternList(excludes),
		BaseURLOverride: *baseURL,
		NameOverride:    *nameOverride,
	}
	syncUC := a.syncIR
	if syncUC == nil {
		syncUC = curationapp.NewSyncIRUseCase(a.curateIR)
	}
	syncRes, err := syncUC.Execute(ctx, existingIR, discovered.IR, filterOpts)
	if err != nil {
		writeError("sync", err, *jsonOut, stdout, stderr)
		return exitCodeFor(err)
	}

	var saveDiags shared.Diagnostics
	var genFiles []string
	regenerated := false

	if !*dryRun {
		saveDiags, err = a.saveIR.Execute(ctx, irPath, syncRes.IR)
		if err != nil {
			writeError("sync", err, *jsonOut, stdout, stderr)
			return exitCodeFor(err)
		}
		if targetOut != "" {
			genOpts := gendomain.GenerateOptions{
				OutDir:    targetOut,
				Transport: mode,
				SaveIR:    true,
				Overwrite: true,
			}
			genUC := genapp.NewGenerateProjectUseCase(a.generator, a.newWriter(true))
			genRes, err := genUC.Execute(ctx, syncRes.IR, genOpts)
			if err != nil {
				writeError("sync", err, *jsonOut, stdout, stderr)
				return exitCodeFor(err)
			}
			genFiles = nonNilStrings(genRes.Files)
			regenerated = true
		}
	}

	allWarnings := mergeWarnings(syncRes.IR.Warnings, loadDiags, syncRes.Diagnostics, saveDiags)

	if *jsonOut {
		writeJSON(stdout, syncJSON{
			OK:             true,
			Command:        "sync",
			IRPath:         irPath,
			OutDir:         targetOut,
			DryRun:         *dryRun,
			Regenerated:    regenerated,
			DiscoveredFrom: discovered.DiscoveredFrom,
			Source:         syncRes.IR.Source,
			API: apiSummaryJSON{
				Name:               syncRes.IR.API.Name,
				Title:              syncRes.IR.API.Title,
				Version:            syncRes.IR.API.Version,
				BaseURL:            syncRes.IR.API.BaseURL,
				InstructionsSource: syncRes.IR.API.InstructionsSource,
			},
			ToolCount: len(syncRes.IR.Tools),
			Diff:      syncRes.Diff,
			Files:     genFiles,
			Warnings:  allWarnings,
		})
		return exitOK
	}

	if *dryRun {
		fmt.Fprintf(stdout, "Sync (dry-run) contra %s — sin cambios escritos en disco\n", irPath)
	} else {
		fmt.Fprintf(stdout, "IR sincronizado en %s\n", irPath)
	}
	fmt.Fprintf(stdout, "  Added (%d):    %s\n", len(syncRes.Diff.Added), formatDiffList(syncRes.Diff.Added))
	fmt.Fprintf(stdout, "  Updated (%d):  %s\n", len(syncRes.Diff.Updated), formatDiffList(syncRes.Diff.Updated))
	fmt.Fprintf(stdout, "  Removed (%d):  %s\n", len(syncRes.Diff.Removed), formatDiffList(syncRes.Diff.Removed))
	fmt.Fprintf(stdout, "  Curated (%d):  %s (instructions preserved: %v)\n",
		len(syncRes.Diff.PreservedCurated), formatDiffList(syncRes.Diff.PreservedCurated), syncRes.Diff.PreservedInstructions)
	if regenerated {
		fmt.Fprintf(stdout, "  Proyecto MCP re-generado en %s (%d archivos)\n", targetOut, len(genFiles))
	}
	printWarnings(stderr, allWarnings)
	return exitOK
}

func formatDiffList(items []string) string {
	if len(items) == 0 {
		return "(ninguna)"
	}
	return strings.Join(items, ", ")
}

// ---------------------------------------------------------------------------
// mcp
// ---------------------------------------------------------------------------

func (a *cliApp) runMCP(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	defaults := mcpserver.DefaultServeOptions()
	if envTransport := strings.TrimSpace(os.Getenv("MCP_TRANSPORT")); envTransport != "" {
		defaults.Transport = mcpserver.TransportMode(strings.ToLower(envTransport))
	}
	if envHost := strings.TrimSpace(os.Getenv("MCP_HOST")); envHost != "" {
		defaults.Host = envHost
	}
	if envPort := strings.TrimSpace(os.Getenv("MCP_PORT")); envPort != "" {
		if p, err := strconv.Atoi(envPort); err == nil && p >= 0 && p <= 65535 {
			defaults.Port = p
		}
	}
	if envPath := strings.TrimSpace(os.Getenv("MCP_PATH")); envPath != "" {
		defaults.Path = envPath
	}

	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	transport := fs.String("transport", string(defaults.Transport), "Transporte MCP: stdio | http (env: MCP_TRANSPORT, default: stdio)")
	host := fs.String("host", defaults.Host, "Host de escucha para transporte http (env: MCP_HOST, default: 127.0.0.1)")
	port := fs.Int("port", defaults.Port, "Puerto de escucha para transporte http; 0 elige puerto efímero (env: MCP_PORT, default: 3001)")
	endpointPath := fs.String("path", defaults.Path, "Ruta del endpoint Streamable HTTP (env: MCP_PATH, default: /mcp)")

	reordered := reorderFlagsFirst(args, map[string]bool{
		"transport": true, "host": true, "port": true, "path": true,
	})
	if err := fs.Parse(reordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			mcpUsage(stdout)
			return exitOK
		}
		e := shared.WrapErr(shared.KindInvalidInput, "cli.mcp", err, "flags inválidos")
		writeError("mcp", e, false, stdout, stderr)
		return exitCodeFor(e)
	}
	if fs.NArg() > 0 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.mcp", "argumentos posicionales inesperados: %s", strings.Join(fs.Args(), " "))
		writeError("mcp", e, false, stdout, stderr)
		return exitCodeFor(e)
	}

	mode := mcpserver.TransportMode(strings.ToLower(strings.TrimSpace(*transport)))
	if !mode.Valid() {
		e := shared.NewErr(shared.KindInvalidInput, "cli.mcp", "transporte %q inválido (valores: stdio | http)", *transport)
		writeError("mcp", e, false, stdout, stderr)
		return exitCodeFor(e)
	}
	if *port < 0 || *port > 65535 {
		e := shared.NewErr(shared.KindInvalidInput, "cli.mcp", "puerto %d inválido (rango 0..65535)", *port)
		writeError("mcp", e, false, stdout, stderr)
		return exitCodeFor(e)
	}

	server := mcpserver.NewServer(mcpserver.Dependencies{
		Version:       version,
		DiscoverHTTP:  a.discoverHTTP,
		ParseSpec:     a.parseSpec,
		AnalyzeLocal:  a.analyzeLocal,
		CurateIR:      a.curateIR,
		SyncIR:        a.syncIR,
		LoadIR:        a.loadIR,
		SaveIR:        a.saveIR,
		Generator:     a.generator,
		NewWriter:     a.newWriter,
		VerifyProject: a.verifyProject,
	})

	runCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	opts := mcpserver.ServeOptions{
		Transport: mode,
		Host:      *host,
		Port:      *port,
		Path:      *endpointPath,
		Version:   version,
	}
	if err := mcpserver.Serve(runCtx, server, opts, stderr); err != nil && !errors.Is(err, context.Canceled) {
		e := shared.WrapErr(shared.KindIO, "cli.mcp", err, "error ejecutando servidor MCP")
		writeError("mcp", e, false, stdout, stderr)
		return exitCodeFor(e)
	}
	return exitOK
}

// ---------------------------------------------------------------------------
// Helpers compartidos
// ---------------------------------------------------------------------------

func (a *cliApp) discoverSource(
	ctx context.Context,
	op string,
	httpURL, specPath, localDir, baseURL string,
	headers map[string]string,
) (discoverydomain.DiscoveryResult, error) {
	n := countNonEmpty(httpURL, specPath, localDir)
	if n == 0 {
		return discoverydomain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op,
			"indica una fuente: --http <url>, --spec <archivo> o --local <dir>")
	}
	if n > 1 {
		return discoverydomain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op,
			"usa solo una fuente a la vez (--http, --spec o --local)")
	}

	target := discoverydomain.SourceTarget{
		URL:             strings.TrimSpace(httpURL),
		FilePath:        strings.TrimSpace(specPath),
		LocalDir:        strings.TrimSpace(localDir),
		Headers:         headers,
		BaseURLOverride: strings.TrimSpace(baseURL),
	}

	switch {
	case target.URL != "":
		return a.discoverHTTP.Execute(ctx, target)
	case target.FilePath != "":
		return a.parseSpec.Execute(ctx, target)
	default:
		return a.analyzeLocal.Execute(ctx, target)
	}
}

func countNonEmpty(values ...string) int {
	n := 0
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

func hasCurationOverrides(opts curationdomain.FilterOptions) bool {
	return opts.ReadOnly ||
		len(opts.Include) > 0 ||
		len(opts.Exclude) > 0 ||
		strings.TrimSpace(opts.BaseURLOverride) != "" ||
		strings.TrimSpace(opts.NameOverride) != "" ||
		strings.TrimSpace(opts.TitleOverride) != ""
}

func defaultOutDir(apiName string) string {
	slug := curationdomain.NormalizeAPIName(apiName)
	if strings.HasSuffix(slug, "-mcp") {
		return "./" + slug
	}
	return "./" + slug + "-mcp"
}

func countSynthesized(tools []shared.ToolSpec) int {
	n := 0
	for _, t := range tools {
		if t.DescriptionSource == shared.DescriptionSynthesized {
			n++
		}
	}
	return n
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func mergeWarnings(groups ...shared.Diagnostics) shared.Diagnostics {
	seen := map[string]bool{}
	out := shared.Diagnostics{}
	for _, g := range groups {
		for _, d := range g {
			if d.Severity == shared.SeverityError {
				continue
			}
			key := string(d.Severity) + "|" + d.Code + "|" + d.Path + "|" + d.Message
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, d)
		}
	}
	return out
}

func exitCodeFor(err error) int {
	if err == nil {
		return exitOK
	}
	switch shared.KindOf(err) {
	case shared.KindInvalidInput:
		return exitInvalidInput
	case shared.KindSpecNotFound, shared.KindSpecInvalid, shared.KindUnsupportedSpec, shared.KindFrameworkNotDetected:
		return exitDiscovery
	case shared.KindInvalidIR, shared.KindUnsupportedIRVersion:
		return exitInvalidIR
	case shared.KindNetwork, shared.KindIO:
		return exitIOOrNetwork
	case shared.KindGeneration:
		return exitGeneration
	case shared.KindVerification:
		return exitVerification
	default:
		return exitInternal
	}
}

type errorPayloadJSON struct {
	Kind        shared.ErrorKind   `json:"kind"`
	Message     string             `json:"message"`
	Diagnostics shared.Diagnostics `json:"diagnostics,omitempty"`
}

type errorEnvelopeJSON struct {
	OK       bool              `json:"ok"`
	Command  string            `json:"command"`
	ExitCode int               `json:"exitCode"`
	Error    *errorPayloadJSON `json:"error"`
}

func buildErrorPayload(err error) *errorPayloadJSON {
	return &errorPayloadJSON{
		Kind:        shared.KindOf(err),
		Message:     err.Error(),
		Diagnostics: shared.DiagnosticsOf(err),
	}
}

func writeError(command string, err error, asJSON bool, stdout, stderr io.Writer) {
	if asJSON {
		writeJSON(stdout, errorEnvelopeJSON{
			OK:       false,
			Command:  command,
			ExitCode: exitCodeFor(err),
			Error:    buildErrorPayload(err),
		})
		return
	}
	fmt.Fprintf(stderr, "mcp-anything: %v\n", err)
	for _, d := range shared.DiagnosticsOf(err) {
		fmt.Fprintf(stderr, "  - %s\n", d)
	}
}

func writeJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func printWarnings(w io.Writer, ws shared.Diagnostics) {
	if len(ws) == 0 {
		return
	}
	fmt.Fprintf(w, "Avisos (%d):\n", len(ws))
	for _, d := range ws {
		fmt.Fprintf(w, "  - %s\n", d)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything <comando> [flags]

Comandos:
  generate   Genera un servidor MCP TypeScript con Clean Architecture modular
  scan       Escanea una fuente y guarda el IR canónico (mcp-anything.ir.json)
  sync       Actualiza un IR existente preservando curaciones (y opcionalmente re-genera)
  verify     Verifica un proyecto MCP generado (tsc --noEmit + handshake stdio/HTTP)
  mcp        Inicia el servidor MCP oficial de mcp-anything (stdio o Streamable HTTP)
  setup      Instala la skill oficial (local/global) o configura el servidor MCP en tu cliente
  version    Muestra la versión de la CLI y del IR

Usa "mcp-anything <comando> --help" para ver los flags de cada comando.
`)
}

func scanUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything scan (--http <url> | --spec <archivo|url> | --local <dir>) [flags]

Flags:
  --http <url>         Auto-discovery OpenAPI/Swagger desde una API en vivo
  --spec <ruta|url>    Especificación OpenAPI 3.x / Swagger 2.0 (JSON o YAML)
  --local <dir>        Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)
  --out <archivo>      Archivo IR de salida (default: ./mcp-anything.ir.json)
  --base-url <url>     Sobrescribe api.baseUrl detectado
  --name <slug>        Sobrescribe api.name (kebab-case)
  --read-only          Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)
  --include <patrón>   Filtra rutas o tags a incluir (glob o lista por comas)
  --exclude <patrón>   Excluye rutas o tags (glob o lista por comas)
  --header "K: V"      Header HTTP adicional durante --http / --spec remoto
  --json               Emite salida estructurada JSON en stdout
`)
}

func generateUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything generate (--http <url> | --spec <archivo|url> | --local <dir> | --from-ir <archivo>) [flags]

Flags:
  --http <url>         Auto-discovery OpenAPI/Swagger desde una API en vivo
  --spec <ruta|url>    Especificación OpenAPI 3.x / Swagger 2.0 (JSON o YAML)
  --local <dir>        Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)
  --from-ir <archivo>  Genera directamente desde un mcp-anything.ir.json curado
  --out <dir>          Directorio de salida (default: ./<api-name>-mcp)
  --base-url <url>     Sobrescribe api.baseUrl detectado
  --name <slug>        Sobrescribe api.name (kebab-case)
  --transport <modo>   Transporte MCP: stdio | http | both (default: both)
  --read-only          Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)
  --include <patrón>   Filtra rutas o tags a incluir (glob o lista por comas)
  --exclude <patrón>   Excluye rutas o tags (glob o lista por comas)
  --save-ir            Guarda mcp-anything.ir.json en --out (default: true)
  --overwrite          Sobrescribe archivos existentes en --out (default: true)
  --header "K: V"      Header HTTP adicional durante --http / --spec remoto
  --json               Emite salida estructurada JSON en stdout
`)
}

func verifyUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything verify [flags] <dir>

Flags:
  --skip-install       Omite npm install si node_modules ya existe
  --transport <modo>   Transportes a probar: stdio | http | both (default: autodetectar)
  --timeout <duración> Timeout global de verificación (p. ej. 2m)
  --base-url <url>     API_BASE_URL inyectado durante el handshake
  --json               Emite salida estructurada JSON en stdout
`)
}

func syncUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything sync (--http <url> | --spec <archivo|url> | --local <dir>) --ir <mcp-anything.ir.json> [flags]

Flags:
  --http <url>         Auto-discovery OpenAPI/Swagger desde una API en vivo
  --spec <ruta|url>    Especificación OpenAPI 3.x / Swagger 2.0 (JSON o YAML)
  --local <dir>        Directorio local de código fuente (NestJS, Express, Fastify, Hono, Go)
  --ir <archivo>       Archivo IR existente a sincronizar (preserva descripciones/instructions curadas)
  --out <dir>          Directorio MCP a re-generar tras actualizar el IR (opcional)
  --transport <modo>   Transporte MCP al re-generar: stdio | http | both (default: both)
  --base-url <url>     Sobrescribe api.baseUrl detectado
  --name <slug>        Sobrescribe api.name (kebab-case)
  --read-only          Incluye solo operaciones de lectura (GET/HEAD/OPTIONS)
  --include <patrón>   Filtra rutas o tags a incluir (glob o lista por comas)
  --exclude <patrón>   Excluye rutas o tags (glob o lista por comas)
  --header "K: V"      Header HTTP adicional durante --http / --spec remoto
  --dry-run            Calcula y reporta el diff sin escribir en disco
  --json               Emite salida estructurada JSON en stdout
`)
}

func mcpUsage(w io.Writer) {
	fmt.Fprint(w, `Uso: mcp-anything mcp [flags]

Inicia el servidor MCP oficial de mcp-anything (SDK oficial de Go) para exponer
scan_api, inspect_ir, curate_ir, generate_mcp, sync_api, verify_mcp y version
a agentes de IA sobre stdio o Streamable HTTP.

Flags:
  --transport <modo>   Transporte MCP: stdio | http (env: MCP_TRANSPORT, default: stdio)
  --host <host>        Host de escucha para transporte http (env: MCP_HOST, default: 127.0.0.1)
  --port <puerto>      Puerto para transporte http; 0 elige puerto efímero (env: MCP_PORT, default: 3001)
  --path <ruta>        Ruta del endpoint Streamable HTTP (env: MCP_PATH, default: /mcp)
`)
}
