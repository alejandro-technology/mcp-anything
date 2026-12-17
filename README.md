<div align="center">

<img src="docs/assets/logo.svg" alt="Mcp-Anything logo" width="96" />

# Mcp-Anything

### Your backend → a production-ready MCP server. **No Swagger required.**

Point it at a **NestJS, Express, Fastify, Hono or Go** codebase — or any OpenAPI / Swagger spec or live URL —<br/>
and get a strictly-typed **TypeScript MCP server** with Clean Architecture, `stdio` + Streamable HTTP,<br/>
and an end-to-end verification step. One Go binary. MIT.

[![CI](https://github.com/alejandro-technology/mcp-anything/actions/workflows/ci.yml/badge.svg)](https://github.com/alejandro-technology/mcp-anything/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/alejandro-technology/mcp-anything?color=8A2BE2)](https://github.com/alejandro-technology/mcp-anything/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/alejandro-technology/mcp-anything)](https://goreportcard.com/report/github.com/alejandro-technology/mcp-anything)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![MCP](https://img.shields.io/badge/MCP-stdio%20%7C%20Streamable%20HTTP-000)](https://modelcontextprotocol.io)

<!-- Demo GIF: record with `vhs docs/demo.tape` (and docs/demo-light.tape), then uncomment.
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/demo-dark.gif">
  <img alt="mcp-anything generating an MCP server from a NestJS project without Swagger and verifying it" src="docs/assets/demo-light.gif" width="820">
</picture>
-->

[Quick Start](#quick-start) · [Why](#why-mcp-anything) · [Comparison](#how-is-it-different) · [Sources](#supported-sources) · [Commands](#commands--key-flags) · [Roadmap](#roadmap)

</div>

---

## Quick Start

```bash
# Install (macOS / Linux) — Windows & other options: see Installation below
curl -fsSL https://raw.githubusercontent.com/alejandro-technology/mcp-anything/main/install.sh | sh

# From your backend source code — no OpenAPI needed
mcp-anything generate --local ./my-nest-api --out ./my-api-mcp

# …or from any live API (auto-discovers OpenAPI behind Swagger UI / Redoc / Scalar)
mcp-anything generate --http https://petstore3.swagger.io/api/v3 --out ./petstore-mcp

# Type-check, build and run a real MCP handshake over stdio and Streamable HTTP
mcp-anything verify ./my-api-mcp
```

---

## Why Mcp-Anything?

### 1. 🔍 Works from source code, not just specs

Most MCP generators assume you already have a clean OpenAPI document. Most real backends don't.
Mcp-Anything ships **pure-Go static analyzers for 9 frameworks** — **NestJS, Express, Fastify, Hono** (JS/TS) and **`net/http`, Gin, Echo, Fiber, Chi** (Go) — that read routes, DTOs, validators and doc comments directly from your code. No Node, no CGo, no running server. Have a spec instead? `--spec` and `--http` cover OpenAPI 3.0/3.1 and Swagger 2.0 in JSON or YAML.

### 2. 🏗️ Code you'd actually commit

Not a 3,000-line `index.ts`. Every server is split into feature modules (`domain/` · `application/` · `infrastructure/`) with strict TypeScript, Zod validation, native `fetch`, explicit MCP safety annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`) and secrets only via `.env`. Then `mcp-anything verify` proves it compiles **and** answers a real `initialize` + `tools/list` handshake on both transports.

### 3. 🤖 Built for agents to drive — and to evolve

Deterministic `--json` output, a built-in **official MCP server** (`mcp-anything mcp` over `stdio` or Streamable HTTP), a canonical IR (`mcp-anything.ir.json`), and an [official Agent Skill](skills/mcp-anything/SKILL.md): your coding agent scans the API, curates tool descriptions and server-wide `instructions`, and regenerates. When the API changes, `mcp-anything sync` merges new routes **without losing curated text**. No LLM API key required.

---

## From Code to Tool

Real output from [`testdata/nestjs/01-basic-crud`](testdata/nestjs/01-basic-crud) — a NestJS API with **no Swagger setup**:

<table>
<tr><th>Your NestJS controller</th><th>Generated MCP tool</th></tr>
<tr><td>

```ts
@Controller('users')
export class UsersController {
  // ...
  @Delete(':id')
  remove(@Param('id') id: string) {
    return { id };
  }
}
```

</td><td>

```ts
server.registerTool(
  'users_remove',
  {
    title: 'DELETE /users/{id}',
    inputSchema: usersRemoveSchema, // z.object({ id: z.string() })
    annotations: {
      readOnlyHint: false,
      destructiveHint: true,
      idempotentHint: true,
    },
  },
  async (args) => toCallToolResult(await this.useCases.usersRemove(args)),
);
```

</td></tr>
</table>

The generated server also tells the model, in its `initialize` instructions, to ask for confirmation before calling destructive tools like `users_remove`.

---

## How Is It Different?

| | **Mcp-Anything** | OpenAPI → MCP generators¹ | Runtime OpenAPI proxies² | Commercial platforms³ |
| :--- | :---: | :---: | :---: | :---: |
| Works **without** an OpenAPI spec (source analysis) | ✅ 9 frameworks | ❌ | ❌ | ❌ |
| Finds the spec behind Swagger UI / Redoc / Scalar pages | ✅ | ➖ | ➖ | ➖ |
| Generated code you own & extend | ✅ | ✅ | ❌ | ✅ |
| Modular Clean Architecture output | ✅ | ❌ | — | ➖ |
| Incremental `sync` preserving curated descriptions | ✅ | ❌ | — | ✅ |
| Built-in verify (`tsc` + live MCP handshake) | ✅ | ❌ | — | ➖ |
| Agent Skill + deterministic `--json` | ✅ | ❌ | ❌ | ➖ |
| Edge targets (Cloudflare Workers) | 🔜 | ✅ | ➖ | ✅ |
| Open source | ✅ MIT | ✅ | ✅ | ❌ |

<sub>¹ e.g. `openapi-mcp-generator`, `openapi-mcp-codegen` · ² e.g. `FastMCP.from_openapi`, AWS Labs `openapi-mcp-server`, `mcp-openapi-proxy` · ³ e.g. Speakeasy, Stainless. Based on public documentation as of December 2026 — corrections welcome via PR. ✅ yes · ➖ partial / varies · ❌ no · — not applicable · 🔜 on the roadmap</sub>

> **When to pick something else:** if you only need a throw-away bridge to a third-party spec, a runtime proxy is quicker to set up. If you need managed hosting with OAuth and per-tool RBAC, look at the commercial platforms.

---

## How It Works

```mermaid
flowchart TD
    Source["API Source (--http / --spec / --local)"] --> Discovery["discovery — OpenAPI JSON/YAML/HTML & JS/TS + Go AST"]
    Discovery --> IR["mcp-anything.ir.json (Canonical IR v1.0)"]
    IR --> Curation["curation — Filters, snake_case Naming & Safety Annotations"]
    Curation --> AgentCurate["Optional Agent / Human Curation (descriptionSource & instructionsSource: curated)"]
    AgentCurate --> Generation["generation — Strict TypeScript MCP Server (Clean Architecture + Zod + fetch)"]
    Generation --> Verification["verification — tsc --noEmit, Build & Live Handshake (stdio + Streamable HTTP)"]
    Source -. "API evolves (mcp-anything sync)" .-> Sync["curation/sync — Diffs Routes & Preserves Curated Fields"]
    IR -. "existing curated IR" .-> Sync
    Sync --> IR
```

---

## Supported Sources

| Source | Flag | What It Supports |
| :--- | :--- | :--- |
| **Live HTTP API** | `--http <url>` | Auto-discovers OpenAPI 3.0/3.1 & Swagger 2.0 (JSON/YAML) across conventional paths plus Swagger UI, Redoc, and Scalar HTML extraction. |
| **Local / Remote Spec** | `--spec <file\|url>` | Direct OpenAPI 3.0/3.1 and Swagger 2.0 parsing (JSON & YAML via `gopkg.in/yaml.v3`) with local `$ref` resolution and cycle protection. |
| **JS/TS Source Code** | `--local <dir>` | **NestJS** (`@Controller`, DTOs, `class-validator`, `@nestjs/swagger`), **Express** (`Router`, Zod/TS), **Fastify** (`route`, `register`, JSON Schema), **Hono** (`basePath`, `route`, `zValidator`, `bearerAuth`). |
| **Go Source Code** | `--local <dir>` | **`net/http`** (`http.ServeMux` Go 1.22+), **Gin** (`Group`, `ShouldBind*`), **Echo** (`Group`, `Bind`), **Fiber** (`Group`, `BodyParser`/`QueryParser`), **Chi** (`Route`, `Mount`, `URLParam`). |
| **C# Source Code** | `--local <dir>` | **ASP.NET Core** (`[ApiController]`, `[HttpGet]`..`[HttpDelete]`, Minimal APIs `MapGroup`/`Map*`, records, DataAnnotations, `[Authorize]`). |
| **Java Source Code** | `--local <dir>` | **Spring Boot / MVC** (`@RestController`, `@RequestMapping`, `@GetMapping`..`@DeleteMapping`, records/POJOs, Jakarta Validation, `@PreAuthorize`). |

---

## Installation

### Install or Update (Prebuilt Binaries)

The installer downloads the latest [GitHub Release](https://github.com/alejandro-technology/mcp-anything/releases), verifies its SHA-256 checksum, installs the binary, and adds it to your `PATH` (or prints the exact command if it cannot update your shell profile automatically). Re-run the same command anytime to update to the latest version.

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/alejandro-technology/mcp-anything/main/install.sh | sh
```

*(Installs to `~/.local/bin` by default; override with `INSTALL_DIR=/usr/local/bin` or pin a version with `VERSION=v0.3.1`.)*

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/alejandro-technology/mcp-anything/main/install.ps1 | iex
```

*(Installs to `%LOCALAPPDATA%\Programs\mcp-anything` by default and adds it to your User `PATH`.)*

### Install with Go

```bash
go install github.com/alejandro-technology/mcp-anything/cmd/mcp-anything@latest
```

### Build from Source

```bash
git clone https://github.com/alejandro-technology/mcp-anything.git
cd mcp-anything
go build -o mcp-anything ./cmd/mcp-anything
```

### Usage

```bash
# 1. Generate directly from a live API (auto-discovers OpenAPI / Swagger JSON or YAML)
mcp-anything generate --http https://petstore3.swagger.io/api/v3 --out ./petstore-mcp

# 2. Generate from a local OpenAPI / Swagger file
mcp-anything generate --spec ./openapi.yaml --base-url https://api.example.com --out ./my-mcp

# 3. Generate from local source code without Swagger (NestJS, Express, Fastify, Hono, Go)
mcp-anything generate --local ./my-backend-api --base-url http://localhost:3000 --out ./my-api-mcp

# 4. Agent-First workflow (scan -> curate IR -> generate -> verify)
mcp-anything scan --local ./my-backend-api --out ./mcp-anything.ir.json --json
# ... enrich synthesized tool descriptions & api.instructions in mcp-anything.ir.json ...
mcp-anything generate --from-ir ./mcp-anything.ir.json --out ./my-api-mcp --json
mcp-anything verify ./my-api-mcp --json

# 5. Incremental sync when the API changes (preserves curated descriptions & instructions)
mcp-anything sync --local ./my-backend-api --ir ./mcp-anything.ir.json --dry-run --json
mcp-anything sync --local ./my-backend-api --ir ./mcp-anything.ir.json --out ./my-api-mcp --json
```

### Inspect & Run Any Generated MCP Server

```bash
cd ./petstore-mcp
npm install

# Interactive debugging with MCP Inspector
npm run dev:inspect

# Build & run locally (stdio) or remotely (Streamable HTTP on /mcp)
npm run build
npm start
MCP_TRANSPORT=http MCP_PORT=3001 npm start
```

---

## What Gets Generated

Every generated project is ready to own, test, and extend — see the verified reference server in [`testdata/reference/petstore-mini-mcp/`](testdata/reference/petstore-mini-mcp):

```text
my-api-mcp/
├── package.json                       # @modelcontextprotocol/sdk, zod, tsc-alias, tsx, dev:inspect
├── tsconfig.json                      # strict: true, ESM (NodeNext), paths (@/*, @config/*, @mcp/*, @shared/*)
├── .env.example                       # API_BASE_URL, MCP_TRANSPORT, auth env vars
├── mcp-anything.ir.json               # Snapshot of the IR used to generate the project
├── README.md                          # Ready-to-paste mcp_config.json snippets
└── src/
    ├── index.ts                       # Minimal entrypoint (loads config, creates app, starts transport)
    ├── config/                        # Zod env config (config.ts) + composition root (composition.ts)
    ├── mcp/                           # Server factory, instructions.ts, toCallToolResult mapper, stdio & HTTP transports
    ├── shared/
    │   ├── domain/                    # HttpClientPort, McpToolModule, ToolOutput, ApiError
    │   ├── application/               # runUseCase + output formatting/truncation helpers
    │   └── infrastructure/            # Native fetch HTTP client (auth + timeouts)
    └── modules/
        └── <group>/                   # One isolated Clean Architecture module per OpenAPI tag / router / controller
            ├── domain/                # Zod input schemas + repository port
            ├── application/           # Pure use cases (decoupled from fetch & MCP SDK)
            └── infrastructure/        # HTTP repository adapter + MCP tool registrations
```

---

## Commands & Key Flags

| Command | Purpose |
| :--- | :--- |
| `mcp-anything generate` | Discover, curate, and emit a TypeScript Clean Architecture MCP server (`--http`, `--spec`, `--local`, or `--from-ir`). |
| `mcp-anything scan` | Discover and persist the canonical IR (`mcp-anything.ir.json`) for inspection or agent curation. |
| `mcp-anything sync` | Re-scan an evolving API and merge updates into an existing `--ir` while preserving curated fields (optionally regenerating `--out`). |
| `mcp-anything verify <dir>` | Run `tsc --noEmit`, `tsc`, and real MCP `initialize` + `tools/list` handshakes over `stdio` and Streamable HTTP. |
| `mcp-anything mcp` | Start the built-in official MCP server (`stdio` or Streamable HTTP) exposing `scan_api`, `inspect_ir`, `curate_ir`, `generate_mcp`, `sync_api`, `verify_mcp`, and `version`. |
| `mcp-anything setup skill` | Install the embedded official Agent Skill (`SKILL.md`) locally in a project (`--local`) or globally (`--global`). |
| `mcp-anything setup mcp` | Register `mcp-anything` as an MCP server via non-destructive merge for `antigravity`, `claude-code`, `claude-desktop`, `codex`, `opencode`, or `vscode` (`--dry-run` supported). |
| `mcp-anything version` | Print CLI and IR schema versions. |

| Flag | Description | Default |
| :--- | :--- | :--- |
| `--out <dir\|file>` | Output directory (`generate`/`sync`) or IR file path (`scan`) | `./<api-name>-mcp` / `./mcp-anything.ir.json` |
| `--ir <file>` | Existing IR file to update during `sync` | Required for `sync` (or `<out>/mcp-anything.ir.json`) |
| `--dry-run` | Preview `sync` diff (`added`, `updated`, `removed`, `preservedCurated`) without writing files | `false` |
| `--base-url <url>` | Override detected API base URL | From spec or detected port |
| `--transport <mode>` | Included transports: `stdio`, `http`, or `both` | `both` |
| `--read-only` | Expose only safe read operations (`GET` / `HEAD` / `OPTIONS`) | `false` |
| `--include <pattern>` | Include matching paths or tags | All |
| `--exclude <pattern>` | Exclude paths or tags (e.g. `/health,/metrics`) | None |
| `--json` | Deterministic JSON output for AI agents and CI | `false` |
| `--header "K: V"` | Extra HTTP header for authenticated `--http` / `--spec` discovery | None |

---

## Roadmap

- [x] **Phase 0 — Foundation:** Repository bootstrap, canonical IR v1.0 (`internal/shared/domain`), and verified TypeScript Clean Architecture MCP reference (`stdio` + Streamable HTTP).
- [x] **Phase 1 — OpenAPI MVP (`--http` / `--spec`):** Remote OpenAPI/Swagger auto-discovery (JSON, YAML, Swagger UI/Redoc/Scalar), curation, TypeScript generator, end-to-end `verify`, and official Agent Skill (`skills/mcp-anything/SKILL.md`).
- [x] **Phase 2 — Static Source Analysis (`--local` NestJS):** Pure-Go NestJS analyzer (controllers, DTOs, `class-validator`, `@nestjs/swagger`, JSDoc) on a pluggable `FrameworkAnalyzer` registry.
- [x] **Phase 3 — Multi-Framework JS/TS & Go + Incremental `sync`:** Static analyzers for Express, Fastify, Hono, Go `net/http`, Gin, Echo, Fiber, and Chi, offline E2E suite, and `mcp-anything sync` preserving curated IR fields.
- [ ] **v1.x — Additional Ecosystems & Ingestors:** Django/DRF, FastAPI, ASP.NET Core (.NET), Spring Boot, Laravel, Rails, and Postman/HAR ingestion.
- [ ] **v2:** GraphQL introspection & generation, plus additional target languages (Python, Go).

---

## Development & Contributing

Contributions are welcome! Check [AGENTS.md](AGENTS.md) for the Clean Architecture dependency rules, verification commands, and Conventional Commits standard.

```bash
# Run Go checks & full test suite (unit + offline E2E)
go vet ./...
go test -count=1 -race -cover ./...

# Typecheck the TypeScript reference server
cd testdata/reference/petstore-mini-mcp && npm install && npm run typecheck
```

## License

Released under the [MIT License](LICENSE).
