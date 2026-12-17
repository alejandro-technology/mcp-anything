package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	curationapp "github.com/alejandro-technology/mcp-anything/internal/curation/application"
	curationdomain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	discoveryapp "github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	discoverydomain "github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	genapp "github.com/alejandro-technology/mcp-anything/internal/generation/application"
	gendomain "github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	verifyapp "github.com/alejandro-technology/mcp-anything/internal/verification/application"
	verifydomain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Dependencies agrupa los casos de uso inyectados desde el composition root.
type Dependencies struct {
	Version string

	DiscoverHTTP *discoveryapp.DiscoverHTTPUseCase
	ParseSpec    *discoveryapp.ParseSpecUseCase
	AnalyzeLocal *discoveryapp.AnalyzeLocalUseCase

	CurateIR *curationapp.CurateIRUseCase
	SyncIR   *curationapp.SyncIRUseCase
	LoadIR   *curationapp.LoadIRUseCase
	SaveIR   *curationapp.SaveIRUseCase

	Generator gendomain.ProjectGenerator
	NewWriter func(overwrite bool) gendomain.FileWriter

	VerifyProject *verifyapp.VerifyProjectUseCase
}

// NewServer construye el servidor MCP oficial de mcp-anything registrando todas
// las tools sobre los casos de uso existentes.
func NewServer(deps Dependencies) *mcp.Server {
	ver := strings.TrimSpace(deps.Version)
	if ver == "" {
		ver = "0.4.0-dev"
	}

	server := mcp.NewServer(
		&mcp.Implementation{
			Name:        "mcp-anything",
			Title:       "Mcp-Anything",
			Description: "Deterministic Agent-First MCP server generator: scan HTTP/OpenAPI or local JS/TS & Go codebases into IR v1.0, curate descriptions and instructions, generate Clean Architecture TypeScript MCP servers, sync incrementally, and verify builds + handshakes.",
			Version:     ver,
			WebsiteURL:  "https://github.com/alejandro-technology/mcp-anything",
		},
		&mcp.ServerOptions{
			Instructions: ServerInstructions,
		},
	)

	h := &handlers{deps: deps, version: ver}
	h.registerTools(server)
	return server
}

type handlers struct {
	deps    Dependencies
	version string
}

func (h *handlers) registerTools(s *mcp.Server) {
	addCleanTool(s, &mcp.Tool{
		Name:        "version",
		Title:       "Get mcp-anything Version",
		Description: "Returns the mcp-anything version, IR contract version, supported local frameworks, and supported MCP transports.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Get mcp-anything Version",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, h.handleVersion)

	addCleanTool(s, &mcp.Tool{
		Name:        "scan_api",
		Title:       "Scan API into IR",
		Description: "Scans an HTTP API (auto-discovering OpenAPI/Swagger), a local/remote OpenAPI/Swagger spec file, or local JS/TS/Go source code into a canonical mcp-anything.ir.json file (IR v1.0). Provide exactly one of http, spec, or local.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Scan API into IR",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, h.handleScan)

	addCleanTool(s, &mcp.Tool{
		Name:        "inspect_ir",
		Title:       "Inspect IR",
		Description: "Loads and validates an existing mcp-anything.ir.json file, returning API metadata, auth schemes, groups, and tool summaries (highlighting tools with descriptionSource='synthesized' that benefit from curation).",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Inspect IR",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, h.handleInspectIR)

	addCleanTool(s, &mcp.Tool{
		Name:        "curate_ir",
		Title:       "Apply Curated IR Edits",
		Description: "Deterministic IR patching tool: saves the curated API metadata, global api.instructions, tool descriptions/summaries/annotations, and auth envVar names authored by you (the agent) into mcp-anything.ir.json. It never calls an LLM or invents text; it applies your exact edits, automatically marks updated fields as 'curated', and validates against the strict IR v1.0 schema before saving.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Apply Curated IR Edits",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, h.handleCurateIR)

	addCleanTool(s, &mcp.Tool{
		Name:        "generate_mcp",
		Title:       "Generate TypeScript MCP Server",
		Description: "Generates a production-ready TypeScript MCP server with modular Clean Architecture from a curated mcp-anything.ir.json (from_ir) or directly from http, spec, or local. Provide exactly one source.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Generate TypeScript MCP Server",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, h.handleGenerate)

	addCleanTool(s, &mcp.Tool{
		Name:        "sync_api",
		Title:       "Sync Existing IR Incrementally",
		Description: "Re-scans an evolved HTTP API, OpenAPI spec, or local codebase and merges changes into an existing mcp-anything.ir.json while preserving curated tool descriptions, curated api.instructions, and custom auth envVar names. Supports dry_run preview and optional project regeneration.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Sync Existing IR Incrementally",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(true),
		},
	}, h.handleSync)

	addCleanTool(s, &mcp.Tool{
		Name:        "verify_mcp",
		Title:       "Verify Generated MCP Project",
		Description: "Verifies a generated TypeScript MCP project by running npm install (if needed), TypeScript typecheck/build, and real MCP handshakes over stdio and/or Streamable HTTP, cross-checking exposed tools against mcp-anything.ir.json when present.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Verify Generated MCP Project",
			ReadOnlyHint:    true,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  true,
			OpenWorldHint:   boolPtr(false),
		},
	}, h.handleVerify)
}

// addCleanTool registra una tool infiriendo InputSchema y OutputSchema sin union
// types ["null", T], evitando warnings en clientes como MCP Inspector.
func addCleanTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if t.InputSchema == nil {
		if inSchema, err := jsonschema.For[In](nil); err == nil {
			stripNullTypes(inSchema)
			t.InputSchema = inSchema
		}
	}
	if t.OutputSchema == nil {
		if outSchema, err := jsonschema.For[Out](nil); err == nil {
			stripNullTypes(outSchema)
			t.OutputSchema = outSchema
		}
	}
	mcp.AddTool(s, t, h)
}

func stripNullTypes(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if len(s.Types) > 0 {
		filtered := make([]string, 0, len(s.Types))
		for _, typ := range s.Types {
			if typ != "null" {
				filtered = append(filtered, typ)
			}
		}
		if len(filtered) == 1 {
			s.Type = filtered[0]
			s.Types = nil
		} else if len(filtered) > 1 {
			s.Types = filtered
		}
	}
	if s.Type == "object" && s.Properties == nil && s.AdditionalProperties == nil {
		s.Properties = map[string]*jsonschema.Schema{}
	}
	for _, prop := range s.Properties {
		stripNullTypes(prop)
	}
	for _, def := range s.Defs {
		stripNullTypes(def)
	}
	for _, def := range s.Definitions {
		stripNullTypes(def)
	}
	stripNullTypes(s.Items)
	stripNullTypes(s.AdditionalProperties)
	for _, sub := range s.AllOf {
		stripNullTypes(sub)
	}
	for _, sub := range s.AnyOf {
		stripNullTypes(sub)
	}
	for _, sub := range s.OneOf {
		stripNullTypes(sub)
	}
}

// ---------------------------------------------------------------------------
// version
// ---------------------------------------------------------------------------

type versionInput struct{}

type versionOutput struct {
	Version             string   `json:"version"`
	IRVersion           string   `json:"irVersion"`
	SupportedFrameworks []string `json:"supportedFrameworks"`
	SupportedTransports []string `json:"supportedTransports"`
}

func (h *handlers) handleVersion(_ context.Context, _ *mcp.CallToolRequest, _ versionInput) (*mcp.CallToolResult, versionOutput, error) {
	return nil, versionOutput{
		Version:             h.version,
		IRVersion:           shared.IRVersion,
		SupportedFrameworks: []string{"nestjs", "express", "fastify", "hono", "go-stdlib", "gin", "echo", "fiber", "chi", "aspnet", "spring"},
		SupportedTransports: []string{"stdio", "http", "both"},
	}, nil
}

// ---------------------------------------------------------------------------
// scan_api
// ---------------------------------------------------------------------------

type scanInput struct {
	HTTP     string            `json:"http,omitempty" jsonschema:"Base URL of a live HTTP API for OpenAPI/Swagger auto-discovery"`
	Spec     string            `json:"spec,omitempty" jsonschema:"Local file path or direct URL to an OpenAPI 3.x or Swagger 2.0 spec (JSON or YAML)"`
	Local    string            `json:"local,omitempty" jsonschema:"Local directory path of JS/TS (NestJS, Express, Fastify, Hono), Go (net/http, Gin, Echo, Fiber, Chi), C# (ASP.NET Core), or Java (Spring Boot) source code"`
	Out      string            `json:"out,omitempty" jsonschema:"Output file path for the canonical IR JSON (default: ./mcp-anything.ir.json)"`
	BaseURL  string            `json:"base_url,omitempty" jsonschema:"Override detected api.baseUrl"`
	Name     string            `json:"name,omitempty" jsonschema:"Override api.name (normalized to kebab-case)"`
	ReadOnly bool              `json:"read_only,omitempty" jsonschema:"Keep only read-only operations (GET/HEAD/OPTIONS)"`
	Include  []string          `json:"include,omitempty" jsonschema:"Glob patterns of paths, groups, or tool names to include"`
	Exclude  []string          `json:"exclude,omitempty" jsonschema:"Glob patterns of paths, groups, or tool names to exclude (takes precedence over include)"`
	Headers  map[string]string `json:"headers,omitempty" jsonschema:"Extra HTTP headers sent during remote --http or --spec discovery"`
}

type apiSummary struct {
	Name               string                    `json:"name"`
	Title              string                    `json:"title"`
	Version            string                    `json:"version"`
	BaseURL            string                    `json:"baseUrl"`
	Description        string                    `json:"description,omitempty"`
	WebsiteURL         string                    `json:"websiteUrl,omitempty"`
	InstructionsSource shared.InstructionsSource `json:"instructionsSource"`
}

type scanOutput struct {
	Out                     string             `json:"out"`
	DiscoveredFrom          string             `json:"discoveredFrom,omitempty"`
	Source                  shared.SourceInfo  `json:"source"`
	API                     apiSummary         `json:"api"`
	Groups                  []string           `json:"groups"`
	ToolCount               int                `json:"toolCount"`
	SynthesizedDescriptions int                `json:"synthesizedDescriptions"`
	Warnings                shared.Diagnostics `json:"warnings"`
}

func (h *handlers) handleScan(ctx context.Context, _ *mcp.CallToolRequest, in scanInput) (*mcp.CallToolResult, scanOutput, error) {
	discovered, err := h.discoverSource(ctx, "mcp.scan_api", in.HTTP, in.Spec, in.Local, in.BaseURL, in.Headers)
	if err != nil {
		return nil, scanOutput{}, formatDomainError(err)
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        in.ReadOnly,
		Include:         curationdomain.ParsePatternList(in.Include),
		Exclude:         curationdomain.ParsePatternList(in.Exclude),
		BaseURLOverride: in.BaseURL,
		NameOverride:    in.Name,
	}
	curated, diags, err := h.deps.CurateIR.Execute(ctx, discovered.IR, filterOpts)
	if err != nil {
		return nil, scanOutput{}, formatDomainError(err)
	}

	outPath := strings.TrimSpace(in.Out)
	if outPath == "" {
		outPath = "./mcp-anything.ir.json"
	}
	saveDiags, err := h.deps.SaveIR.Execute(ctx, outPath, curated)
	if err != nil {
		return nil, scanOutput{}, formatDomainError(err)
	}

	return nil, scanOutput{
		Out:                     outPath,
		DiscoveredFrom:          discovered.DiscoveredFrom,
		Source:                  curated.Source,
		API:                     summarizeAPI(curated.API),
		Groups:                  nonNilStrings(curated.Groups()),
		ToolCount:               len(curated.Tools),
		SynthesizedDescriptions: countSynthesized(curated.Tools),
		Warnings:                mergeWarnings(curated.Warnings, diags, saveDiags),
	}, nil
}

// ---------------------------------------------------------------------------
// inspect_ir
// ---------------------------------------------------------------------------

type inspectIRInput struct {
	IRPath          string `json:"ir_path" jsonschema:"Path to the mcp-anything.ir.json file to inspect"`
	OnlySynthesized bool   `json:"only_synthesized,omitempty" jsonschema:"If true, return only tools whose descriptionSource is 'synthesized'"`
	Group           string `json:"group,omitempty" jsonschema:"Optional module/group name to filter returned tools"`
}

type toolSummary struct {
	Name              string                   `json:"name"`
	Group             string                   `json:"group"`
	Method            shared.HTTPMethod        `json:"method"`
	Path              string                   `json:"path"`
	Summary           string                   `json:"summary"`
	Description       string                   `json:"description"`
	DescriptionSource shared.DescriptionSource `json:"descriptionSource"`
	AuthIDs           []string                 `json:"authIds"`
	Annotations       shared.ToolAnnotations   `json:"annotations"`
	Deprecated        bool                     `json:"deprecated"`
}

type inspectIROutput struct {
	IRPath                  string              `json:"irPath"`
	IRVersion               string              `json:"irVersion"`
	Source                  shared.SourceInfo   `json:"source"`
	API                     shared.APIInfo      `json:"api"`
	Auth                    []shared.AuthScheme `json:"auth"`
	Groups                  []string            `json:"groups"`
	TotalToolCount          int                 `json:"totalToolCount"`
	SynthesizedDescriptions int                 `json:"synthesizedDescriptions"`
	Tools                   []toolSummary       `json:"tools"`
	Warnings                shared.Diagnostics  `json:"warnings"`
}

func (h *handlers) handleInspectIR(ctx context.Context, _ *mcp.CallToolRequest, in inspectIRInput) (*mcp.CallToolResult, inspectIROutput, error) {
	irPath := strings.TrimSpace(in.IRPath)
	if irPath == "" {
		return nil, inspectIROutput{}, fmt.Errorf("ir_path is required")
	}

	ir, loadDiags, err := h.deps.LoadIR.Execute(ctx, irPath)
	if err != nil {
		return nil, inspectIROutput{}, formatDomainError(err)
	}

	groupFilter := strings.TrimSpace(in.Group)
	tools := make([]toolSummary, 0, len(ir.Tools))
	for _, t := range ir.Tools {
		if in.OnlySynthesized && t.DescriptionSource != shared.DescriptionSynthesized {
			continue
		}
		if groupFilter != "" && !strings.EqualFold(t.Group, groupFilter) {
			continue
		}
		tools = append(tools, toolSummary{
			Name:              t.Name,
			Group:             t.Group,
			Method:            t.HTTP.Method,
			Path:              t.HTTP.Path,
			Summary:           t.Summary,
			Description:       t.Description,
			DescriptionSource: t.DescriptionSource,
			AuthIDs:           nonNilStrings(t.AuthIDs),
			Annotations:       t.Annotations,
			Deprecated:        t.Deprecated,
		})
	}

	auth := ir.Auth
	if auth == nil {
		auth = []shared.AuthScheme{}
	}

	return nil, inspectIROutput{
		IRPath:                  irPath,
		IRVersion:               ir.IRVersion,
		Source:                  ir.Source,
		API:                     ir.API,
		Auth:                    auth,
		Groups:                  nonNilStrings(ir.Groups()),
		TotalToolCount:          len(ir.Tools),
		SynthesizedDescriptions: countSynthesized(ir.Tools),
		Tools:                   tools,
		Warnings:                mergeWarnings(ir.Warnings, loadDiags),
	}, nil
}

// ---------------------------------------------------------------------------
// curate_ir
// ---------------------------------------------------------------------------

type apiPatch struct {
	Title        *string `json:"title,omitempty" jsonschema:"Human-friendly MCP server title"`
	Description  *string `json:"description,omitempty" jsonschema:"One-paragraph MCP server description"`
	WebsiteURL   *string `json:"website_url,omitempty" jsonschema:"Absolute http(s) URL for the API or docs (empty string clears it)"`
	BaseURL      *string `json:"base_url,omitempty" jsonschema:"Override api.baseUrl"`
	Instructions *string `json:"instructions,omitempty" jsonschema:"Global MCP server instructions sent on initialize (automatically sets instructionsSource='curated')"`
}

type toolAnnotationsPatch struct {
	ReadOnlyHint    *bool `json:"read_only_hint,omitempty" jsonschema:"True if the tool does not modify remote state"`
	DestructiveHint *bool `json:"destructive_hint,omitempty" jsonschema:"True if the tool performs destructive/irreversible changes"`
	IdempotentHint  *bool `json:"idempotent_hint,omitempty" jsonschema:"True if repeated calls with same args have no additional effect"`
	OpenWorldHint   *bool `json:"open_world_hint,omitempty" jsonschema:"True if the tool interacts with external/open-world systems"`
}

type toolPatch struct {
	Name        string                `json:"name" jsonschema:"Exact snake_case tool name in the IR to update"`
	Summary     *string               `json:"summary,omitempty" jsonschema:"Short human-friendly title emitted as the MCP tool's visible 'title' (replace raw 'METHOD /path' fallbacks like 'DELETE /api/v1/brands/{id}' with concise titles like 'Delete brand')"`
	Description *string               `json:"description,omitempty" jsonschema:"Agent-facing tool description (automatically sets descriptionSource='curated')"`
	Deprecated  *bool                 `json:"deprecated,omitempty" jsonschema:"Whether this tool is deprecated"`
	Annotations *toolAnnotationsPatch `json:"annotations,omitempty" jsonschema:"Optional MCP annotation overrides"`
}

type curateIRInput struct {
	IRPath      string            `json:"ir_path" jsonschema:"Path to the mcp-anything.ir.json file to curate"`
	API         *apiPatch         `json:"api,omitempty" jsonschema:"Optional API metadata and global instructions updates"`
	AuthEnvVars map[string]string `json:"auth_env_vars,omitempty" jsonschema:"Optional map of auth scheme ID to SCREAMING_SNAKE_CASE environment variable name"`
	Tools       []toolPatch       `json:"tools,omitempty" jsonschema:"Optional list of tool patches matched by exact tool name"`
}

type curateIROutput struct {
	IRPath               string             `json:"irPath"`
	InstructionsCurated  bool               `json:"instructionsCurated"`
	UpdatedTools         []string           `json:"updatedTools"`
	UpdatedAuthEnvVars   []string           `json:"updatedAuthEnvVars"`
	SynthesizedRemaining int                `json:"synthesizedRemaining"`
	API                  apiSummary         `json:"api"`
	Warnings             shared.Diagnostics `json:"warnings"`
}

func (h *handlers) handleCurateIR(ctx context.Context, _ *mcp.CallToolRequest, in curateIRInput) (*mcp.CallToolResult, curateIROutput, error) {
	irPath := strings.TrimSpace(in.IRPath)
	if irPath == "" {
		return nil, curateIROutput{}, fmt.Errorf("ir_path is required")
	}

	ir, loadDiags, err := h.deps.LoadIR.Execute(ctx, irPath)
	if err != nil {
		return nil, curateIROutput{}, formatDomainError(err)
	}

	instructionsCurated := false
	if in.API != nil {
		if in.API.Title != nil {
			ir.API.Title = strings.TrimSpace(*in.API.Title)
		}
		if in.API.Description != nil {
			ir.API.Description = strings.TrimSpace(*in.API.Description)
		}
		if in.API.WebsiteURL != nil {
			ir.API.WebsiteURL = strings.TrimSpace(*in.API.WebsiteURL)
		}
		if in.API.BaseURL != nil {
			ir.API.BaseURL = strings.TrimSpace(*in.API.BaseURL)
		}
		if in.API.Instructions != nil {
			ir.API.Instructions = strings.TrimSpace(*in.API.Instructions)
			ir.API.InstructionsSource = shared.InstructionsCurated
			instructionsCurated = true
		}
	}

	updatedAuth := []string{}
	if len(in.AuthEnvVars) > 0 {
		authIndex := make(map[string]int, len(ir.Auth))
		for i, a := range ir.Auth {
			authIndex[a.ID] = i
		}
		for authID, envVar := range in.AuthEnvVars {
			idx, ok := authIndex[authID]
			if !ok {
				return nil, curateIROutput{}, fmt.Errorf("auth scheme %q not found in IR", authID)
			}
			ir.Auth[idx].EnvVar = strings.TrimSpace(envVar)
			updatedAuth = append(updatedAuth, authID)
		}
	}

	updatedTools := []string{}
	if len(in.Tools) > 0 {
		toolIndex := make(map[string]int, len(ir.Tools))
		for i, t := range ir.Tools {
			toolIndex[t.Name] = i
		}
		for _, patch := range in.Tools {
			idx, ok := toolIndex[patch.Name]
			if !ok {
				return nil, curateIROutput{}, fmt.Errorf("tool %q not found in IR", patch.Name)
			}
			t := &ir.Tools[idx]
			if patch.Summary != nil {
				t.Summary = strings.TrimSpace(*patch.Summary)
				t.DescriptionSource = shared.DescriptionCurated
			}
			if patch.Description != nil {
				t.Description = strings.TrimSpace(*patch.Description)
				t.DescriptionSource = shared.DescriptionCurated
			}
			if patch.Deprecated != nil {
				t.Deprecated = *patch.Deprecated
			}
			if patch.Annotations != nil {
				if patch.Annotations.ReadOnlyHint != nil {
					t.Annotations.ReadOnlyHint = *patch.Annotations.ReadOnlyHint
				}
				if patch.Annotations.DestructiveHint != nil {
					t.Annotations.DestructiveHint = *patch.Annotations.DestructiveHint
				}
				if patch.Annotations.IdempotentHint != nil {
					t.Annotations.IdempotentHint = *patch.Annotations.IdempotentHint
				}
				if patch.Annotations.OpenWorldHint != nil {
					t.Annotations.OpenWorldHint = *patch.Annotations.OpenWorldHint
				}
			}
			updatedTools = append(updatedTools, patch.Name)
		}
	}

	saveDiags, err := h.deps.SaveIR.Execute(ctx, irPath, ir)
	if err != nil {
		return nil, curateIROutput{}, formatDomainError(err)
	}

	return nil, curateIROutput{
		IRPath:               irPath,
		InstructionsCurated:  instructionsCurated,
		UpdatedTools:         updatedTools,
		UpdatedAuthEnvVars:   updatedAuth,
		SynthesizedRemaining: countSynthesized(ir.Tools),
		API:                  summarizeAPI(ir.API),
		Warnings:             mergeWarnings(ir.Warnings, loadDiags, saveDiags),
	}, nil
}

// ---------------------------------------------------------------------------
// generate_mcp
// ---------------------------------------------------------------------------

type generateInput struct {
	FromIR    string            `json:"from_ir,omitempty" jsonschema:"Path to an existing curated mcp-anything.ir.json file"`
	HTTP      string            `json:"http,omitempty" jsonschema:"Base URL of a live HTTP API for OpenAPI/Swagger auto-discovery"`
	Spec      string            `json:"spec,omitempty" jsonschema:"Local file path or direct URL to an OpenAPI/Swagger spec"`
	Local     string            `json:"local,omitempty" jsonschema:"Local directory path of JS/TS, Go, C# (ASP.NET Core), or Java (Spring Boot) source code"`
	Out       string            `json:"out,omitempty" jsonschema:"Output directory for the generated TypeScript MCP project (default: ./<api-name>-mcp)"`
	BaseURL   string            `json:"base_url,omitempty" jsonschema:"Override api.baseUrl"`
	Name      string            `json:"name,omitempty" jsonschema:"Override api.name (kebab-case)"`
	Transport string            `json:"transport,omitempty" jsonschema:"Target MCP transport: stdio, http, or both (default: both)"`
	ReadOnly  bool              `json:"read_only,omitempty" jsonschema:"Keep only read-only operations (GET/HEAD/OPTIONS)"`
	Include   []string          `json:"include,omitempty" jsonschema:"Glob patterns of paths, groups, or tool names to include"`
	Exclude   []string          `json:"exclude,omitempty" jsonschema:"Glob patterns of paths, groups, or tool names to exclude"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"Extra HTTP headers sent during remote --http or --spec discovery"`
	SaveIR    *bool             `json:"save_ir,omitempty" jsonschema:"Persist mcp-anything.ir.json inside the generated project (default: true)"`
	Overwrite *bool             `json:"overwrite,omitempty" jsonschema:"Allow overwriting existing files in out (default: true)"`
}

type generateOutput struct {
	OutDir         string                  `json:"outDir"`
	Transport      gendomain.TransportMode `json:"transport"`
	DiscoveredFrom string                  `json:"discoveredFrom,omitempty"`
	API            apiSummary              `json:"api"`
	Groups         []string                `json:"groups"`
	ToolCount      int                     `json:"toolCount"`
	Files          []string                `json:"files"`
	IRSaved        bool                    `json:"irSaved"`
	Warnings       shared.Diagnostics      `json:"warnings"`
}

func (h *handlers) handleGenerate(ctx context.Context, _ *mcp.CallToolRequest, in generateInput) (*mcp.CallToolResult, generateOutput, error) {
	transportStr := strings.ToLower(strings.TrimSpace(in.Transport))
	if transportStr == "" {
		transportStr = string(gendomain.TransportBoth)
	}
	mode := gendomain.TransportMode(transportStr)
	if !mode.Valid() {
		return nil, generateOutput{}, fmt.Errorf("invalid transport %q (allowed: stdio, http, both)", in.Transport)
	}

	sources := countNonEmpty(in.HTTP, in.Spec, in.Local, in.FromIR)
	if sources == 0 {
		return nil, generateOutput{}, fmt.Errorf("provide one source: from_ir, http, spec, or local")
	}
	if sources > 1 {
		return nil, generateOutput{}, fmt.Errorf("provide only one source at a time (from_ir, http, spec, or local)")
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        in.ReadOnly,
		Include:         curationdomain.ParsePatternList(in.Include),
		Exclude:         curationdomain.ParsePatternList(in.Exclude),
		BaseURLOverride: in.BaseURL,
		NameOverride:    in.Name,
	}

	var (
		ir             *shared.IR
		discoveredFrom string
		extraDiags     shared.Diagnostics
	)

	if strings.TrimSpace(in.FromIR) != "" {
		loaded, loadDiags, err := h.deps.LoadIR.Execute(ctx, strings.TrimSpace(in.FromIR))
		if err != nil {
			return nil, generateOutput{}, formatDomainError(err)
		}
		discoveredFrom = strings.TrimSpace(in.FromIR)
		extraDiags = append(extraDiags, loadDiags...)
		if hasCurationOverrides(filterOpts) {
			curated, curDiags, err := h.deps.CurateIR.Execute(ctx, loaded, filterOpts)
			if err != nil {
				return nil, generateOutput{}, formatDomainError(err)
			}
			ir = curated
			extraDiags = append(extraDiags, curDiags...)
		} else {
			ir = loaded
		}
	} else {
		discovered, err := h.discoverSource(ctx, "mcp.generate_mcp", in.HTTP, in.Spec, in.Local, in.BaseURL, in.Headers)
		if err != nil {
			return nil, generateOutput{}, formatDomainError(err)
		}
		discoveredFrom = discovered.DiscoveredFrom
		curated, curDiags, err := h.deps.CurateIR.Execute(ctx, discovered.IR, filterOpts)
		if err != nil {
			return nil, generateOutput{}, formatDomainError(err)
		}
		ir = curated
		extraDiags = append(extraDiags, curDiags...)
	}

	targetOut := strings.TrimSpace(in.Out)
	if targetOut == "" {
		targetOut = defaultOutDir(ir.API.Name)
	}
	saveIR := true
	if in.SaveIR != nil {
		saveIR = *in.SaveIR
	}
	overwrite := true
	if in.Overwrite != nil {
		overwrite = *in.Overwrite
	}

	genUC := genapp.NewGenerateProjectUseCase(h.deps.Generator, h.deps.NewWriter(overwrite))
	genRes, err := genUC.Execute(ctx, ir, gendomain.GenerateOptions{
		OutDir:    targetOut,
		Transport: mode,
		SaveIR:    saveIR,
		Overwrite: overwrite,
	})
	if err != nil {
		return nil, generateOutput{}, formatDomainError(err)
	}

	return nil, generateOutput{
		OutDir:         genRes.OutDir,
		Transport:      genRes.Transport,
		DiscoveredFrom: discoveredFrom,
		API:            summarizeAPI(ir.API),
		Groups:         nonNilStrings(genRes.Groups),
		ToolCount:      genRes.ToolCount,
		Files:          nonNilStrings(genRes.Files),
		IRSaved:        saveIR,
		Warnings:       mergeWarnings(ir.Warnings, extraDiags),
	}, nil
}

// ---------------------------------------------------------------------------
// sync_api
// ---------------------------------------------------------------------------

type syncInput struct {
	IRPath    string            `json:"ir_path,omitempty" jsonschema:"Path to the existing mcp-anything.ir.json (defaults to <out>/mcp-anything.ir.json if out is set)"`
	HTTP      string            `json:"http,omitempty" jsonschema:"Base URL of a live HTTP API"`
	Spec      string            `json:"spec,omitempty" jsonschema:"Local file path or direct URL to an OpenAPI/Swagger spec"`
	Local     string            `json:"local,omitempty" jsonschema:"Local directory path of JS/TS, Go, C# (ASP.NET Core), or Java (Spring Boot) source code"`
	Out       string            `json:"out,omitempty" jsonschema:"Optional generated MCP project directory to regenerate after updating the IR"`
	Transport string            `json:"transport,omitempty" jsonschema:"Transport mode when regenerating: stdio, http, or both (default: both)"`
	BaseURL   string            `json:"base_url,omitempty" jsonschema:"Override detected api.baseUrl"`
	Name      string            `json:"name,omitempty" jsonschema:"Override api.name (kebab-case)"`
	ReadOnly  bool              `json:"read_only,omitempty" jsonschema:"Keep only read-only operations (GET/HEAD/OPTIONS)"`
	Include   []string          `json:"include,omitempty" jsonschema:"Glob patterns to include"`
	Exclude   []string          `json:"exclude,omitempty" jsonschema:"Glob patterns to exclude"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"Extra HTTP headers sent during remote discovery"`
	DryRun    bool              `json:"dry_run,omitempty" jsonschema:"Compute and return the diff without writing files to disk"`
}

type syncOutput struct {
	IRPath         string                  `json:"irPath"`
	OutDir         string                  `json:"outDir,omitempty"`
	DryRun         bool                    `json:"dryRun"`
	Regenerated    bool                    `json:"regenerated"`
	DiscoveredFrom string                  `json:"discoveredFrom,omitempty"`
	Source         shared.SourceInfo       `json:"source"`
	API            apiSummary              `json:"api"`
	ToolCount      int                     `json:"toolCount"`
	Diff           curationdomain.SyncDiff `json:"diff"`
	Files          []string                `json:"files,omitempty"`
	Warnings       shared.Diagnostics      `json:"warnings"`
}

func (h *handlers) handleSync(ctx context.Context, _ *mcp.CallToolRequest, in syncInput) (*mcp.CallToolResult, syncOutput, error) {
	transportStr := strings.ToLower(strings.TrimSpace(in.Transport))
	if transportStr == "" {
		transportStr = string(gendomain.TransportBoth)
	}
	mode := gendomain.TransportMode(transportStr)
	if !mode.Valid() {
		return nil, syncOutput{}, fmt.Errorf("invalid transport %q (allowed: stdio, http, both)", in.Transport)
	}

	irPath := strings.TrimSpace(in.IRPath)
	targetOut := strings.TrimSpace(in.Out)
	if irPath == "" && targetOut != "" {
		irPath = filepath.Join(targetOut, "mcp-anything.ir.json")
	}
	if irPath == "" {
		return nil, syncOutput{}, fmt.Errorf("ir_path (or out containing mcp-anything.ir.json) is required")
	}

	existingIR, loadDiags, err := h.deps.LoadIR.Execute(ctx, irPath)
	if err != nil {
		return nil, syncOutput{}, formatDomainError(err)
	}

	discovered, err := h.discoverSource(ctx, "mcp.sync_api", in.HTTP, in.Spec, in.Local, in.BaseURL, in.Headers)
	if err != nil {
		return nil, syncOutput{}, formatDomainError(err)
	}

	filterOpts := curationdomain.FilterOptions{
		ReadOnly:        in.ReadOnly,
		Include:         curationdomain.ParsePatternList(in.Include),
		Exclude:         curationdomain.ParsePatternList(in.Exclude),
		BaseURLOverride: in.BaseURL,
		NameOverride:    in.Name,
	}

	syncUC := h.deps.SyncIR
	if syncUC == nil {
		syncUC = curationapp.NewSyncIRUseCase(h.deps.CurateIR)
	}
	syncRes, err := syncUC.Execute(ctx, existingIR, discovered.IR, filterOpts)
	if err != nil {
		return nil, syncOutput{}, formatDomainError(err)
	}

	var saveDiags shared.Diagnostics
	var genFiles []string
	regenerated := false

	if !in.DryRun {
		saveDiags, err = h.deps.SaveIR.Execute(ctx, irPath, syncRes.IR)
		if err != nil {
			return nil, syncOutput{}, formatDomainError(err)
		}
		if targetOut != "" {
			genUC := genapp.NewGenerateProjectUseCase(h.deps.Generator, h.deps.NewWriter(true))
			genRes, err := genUC.Execute(ctx, syncRes.IR, gendomain.GenerateOptions{
				OutDir:    targetOut,
				Transport: mode,
				SaveIR:    true,
				Overwrite: true,
			})
			if err != nil {
				return nil, syncOutput{}, formatDomainError(err)
			}
			genFiles = nonNilStrings(genRes.Files)
			regenerated = true
		}
	}

	return nil, syncOutput{
		IRPath:         irPath,
		OutDir:         targetOut,
		DryRun:         in.DryRun,
		Regenerated:    regenerated,
		DiscoveredFrom: discovered.DiscoveredFrom,
		Source:         syncRes.IR.Source,
		API:            summarizeAPI(syncRes.IR.API),
		ToolCount:      len(syncRes.IR.Tools),
		Diff:           syncRes.Diff,
		Files:          genFiles,
		Warnings:       mergeWarnings(syncRes.IR.Warnings, loadDiags, syncRes.Diagnostics, saveDiags),
	}, nil
}

// ---------------------------------------------------------------------------
// verify_mcp
// ---------------------------------------------------------------------------

type verifyInput struct {
	ProjectDir     string `json:"project_dir" jsonschema:"Directory path of the generated TypeScript MCP project to verify"`
	SkipInstall    bool   `json:"skip_install,omitempty" jsonschema:"Skip npm install when node_modules already exists"`
	Transport      string `json:"transport,omitempty" jsonschema:"Transports to test: stdio, http, or both (omit to auto-detect)"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"Optional global timeout in seconds"`
	BaseURL        string `json:"base_url,omitempty" jsonschema:"Optional API_BASE_URL injected during handshake tests"`
}

type verifyOutput struct {
	Passed bool                            `json:"passed"`
	Report verifydomain.VerificationReport `json:"report"`
	Error  string                          `json:"error,omitempty"`
}

func (h *handlers) handleVerify(ctx context.Context, _ *mcp.CallToolRequest, in verifyInput) (*mcp.CallToolResult, verifyOutput, error) {
	projectDir := strings.TrimSpace(in.ProjectDir)
	if projectDir == "" {
		return nil, verifyOutput{}, fmt.Errorf("project_dir is required")
	}

	var transports []string
	if t := strings.ToLower(strings.TrimSpace(in.Transport)); t != "" {
		switch gendomain.TransportMode(t) {
		case gendomain.TransportStdio:
			transports = []string{"stdio"}
		case gendomain.TransportHTTP:
			transports = []string{"http"}
		case gendomain.TransportBoth:
			transports = []string{"stdio", "http"}
		default:
			return nil, verifyOutput{}, fmt.Errorf("invalid transport %q (allowed: stdio, http, both)", in.Transport)
		}
	}

	var timeout time.Duration
	if in.TimeoutSeconds > 0 {
		timeout = time.Duration(in.TimeoutSeconds) * time.Second
	}

	report, err := h.deps.VerifyProject.Execute(ctx, verifydomain.VerifyOptions{
		ProjectDir:  filepath.Clean(projectDir),
		SkipInstall: in.SkipInstall,
		Transports:  transports,
		Timeout:     timeout,
		APIBaseURL:  strings.TrimSpace(in.BaseURL),
	})
	if report.Handshakes == nil {
		report.Handshakes = []verifydomain.HandshakeResult{}
	}
	for i := range report.Handshakes {
		if report.Handshakes[i].Tools == nil {
			report.Handshakes[i].Tools = []string{}
		}
	}
	if report.Diagnostics == nil {
		report.Diagnostics = shared.Diagnostics{}
	}

	out := verifyOutput{
		Passed: err == nil && report.Passed,
		Report: report,
	}
	if err != nil {
		out.Error = err.Error()
		raw, _ := json.MarshalIndent(out, "", "  ")
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{
				&mcp.TextContent{Text: string(raw)},
			},
		}, out, nil
	}
	return nil, out, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (h *handlers) discoverSource(
	ctx context.Context,
	op string,
	httpURL, specPath, localDir, baseURL string,
	headers map[string]string,
) (discoverydomain.DiscoveryResult, error) {
	n := countNonEmpty(httpURL, specPath, localDir)
	if n == 0 {
		return discoverydomain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op,
			"provide one source: http, spec, or local")
	}
	if n > 1 {
		return discoverydomain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op,
			"provide only one source at a time (http, spec, or local)")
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
		return h.deps.DiscoverHTTP.Execute(ctx, target)
	case target.FilePath != "":
		return h.deps.ParseSpec.Execute(ctx, target)
	default:
		return h.deps.AnalyzeLocal.Execute(ctx, target)
	}
}

func summarizeAPI(api shared.APIInfo) apiSummary {
	return apiSummary{
		Name:               api.Name,
		Title:              api.Title,
		Version:            api.Version,
		BaseURL:            api.BaseURL,
		Description:        api.Description,
		WebsiteURL:         api.WebsiteURL,
		InstructionsSource: api.InstructionsSource,
	}
}

func formatDomainError(err error) error {
	if err == nil {
		return nil
	}
	diags := shared.DiagnosticsOf(err)
	if len(diags) == 0 {
		return err
	}
	var b strings.Builder
	b.WriteString(err.Error())
	for _, d := range diags {
		b.WriteString("\n- ")
		b.WriteString(d.String())
	}
	return fmt.Errorf("%s", b.String())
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

func boolPtr(v bool) *bool { return &v }
