# Mcp-Anything

**Turn any HTTP API into a production-ready TypeScript MCP server in seconds — with Clean Architecture, dual transport (`stdio` + Streamable HTTP), and zero vendor lock-in.**

[![CI](https://github.com/alejandro-technology/mcp-anything/actions/workflows/ci.yml/badge.svg)](https://github.com/alejandro-technology/mcp-anything/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/CLI-Go%201.23+-00ADD8.svg)](go.mod)
[![Output](https://img.shields.io/badge/Output-TypeScript%20%2B%20MCP%20SDK-3178C6.svg)](testdata/reference/petstore-mini-mcp)

---

## Why Mcp-Anything?

Connecting existing REST APIs to AI agents (Antigravity, Cursor, Claude Desktop, or remote agent platforms) usually means writing repetitive boilerplate — or settling for fragile, single-file auto-generated wrappers that dump raw endpoints into the LLM context.

**Mcp-Anything** is a 100% Open Source (**MIT**), deterministic CLI built in Go that compiles any HTTP API — from a **live URL**, an **OpenAPI / Swagger spec (JSON or YAML)**, or **local JS/TS & Go source code** — into a clean, maintainable, strongly-typed **Model Context Protocol (MCP)** server in TypeScript.

### Built for Teams & AI Agents Alike

- **Production Clean Architecture Out of the Box** — No monolithic dumps. Every generated MCP server is organized into feature modules (`domain/`, `application/`, `infrastructure/`) with strict TypeScript, Zod validation, and native Node `>= 20` `fetch`.
- **Dual Transport from Day 1 (`stdio` + Streamable HTTP)** — Run locally in your IDE over `stdio`, or deploy remotely in containers over **Streamable HTTP** (`/mcp`) by flipping a single environment variable (`MCP_TRANSPORT=http`).
- **Static Source Analysis Without Swagger (`--local`)** — Pure-Go AST analyzers for **9 frameworks** across **JS/TS** (`NestJS`, `Express`, `Fastify`, `Hono`) and **Go** (`net/http` Go 1.22+, `Gin`, `Echo`, `Fiber`, `Chi`) — zero Node/CGo runtime required during scanning.
- **LLM-First Tool Design** — Normalized `snake_case` tool names, explicit MCP safety annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`), route filtering (`--read-only`, `--include`, `--exclude`), and global **`McpServer` `instructions`** that guide models on how to use your API safely.
- **Agent-First Workflow & Incremental `sync`** — Fully deterministic with `--json` output, canonical IR (`mcp-anything.ir.json`), official Agent Skill ([`skills/mcp-anything/SKILL.md`](skills/mcp-anything/SKILL.md)), and `mcp-anything sync` to evolve APIs while preserving human/agent-curated descriptions, instructions, annotations, and auth env vars.
- **Built-in Verification & Inspector DX** — Validate every generated server end-to-end (`tsc --noEmit`, `tsc`, plus live `stdio` & Streamable HTTP handshakes) and test interactively with `npm run dev:inspect` using the official MCP Inspector.
- **Zero Embedded Secrets** — All authentication (`Bearer`, `API Key`, `Basic`, custom headers) is wired through environment variables documented in `.env.example`.
- **Minimal Dependencies, Maximum Extensibility** — The Go CLI uses only the standard library plus `gopkg.in/yaml.v3`. Adding future `--local` frameworks (Django, .NET, FastAPI, Spring Boot) requires implementing a single pluggable `FrameworkAnalyzer`.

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

---

## Installation & Quick Start

### Install or Update (Prebuilt Binaries)

The installer downloads the latest [GitHub Release](https://github.com/alejandro-technology/mcp-anything/releases), verifies its SHA-256 checksum, installs the binary, and adds it to your `PATH` (or prints the exact command if it cannot update your shell profile automatically). Re-run the same command anytime to update to the latest version.

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/alejandro-technology/mcp-anything/main/install.sh | sh
```

*(Installs to `~/.local/bin` by default; override with `INSTALL_DIR=/usr/local/bin` or pin a version with `VERSION=v0.1.0`.)*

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
