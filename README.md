# Mcp-Anything

**Turn any HTTP API into a production-ready TypeScript MCP server in seconds — with Clean Architecture, dual transport (`stdio` + Streamable HTTP), and zero vendor lock-in.**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/CLI-Go%201.23+-00ADD8.svg)](go.mod)
[![Output](https://img.shields.io/badge/Output-TypeScript%20%2B%20MCP%20SDK-3178C6.svg)](testdata/reference/petstore-mini-mcp)

---

## Why Mcp-Anything?

Connecting existing REST APIs to AI agents (Antigravity, Cursor, Claude Desktop, or remote agent platforms) usually means writing repetitive boilerplate — or settling for fragile, single-file auto-generated wrappers that dump raw endpoints into the LLM context.

**Mcp-Anything** is a 100% Open Source (**MIT**), deterministic CLI built in Go that compiles any HTTP API — from a **live URL**, an **OpenAPI / Swagger spec (JSON or YAML)**, or **local source code** — into a clean, maintainable, strongly-typed **Model Context Protocol (MCP)** server in TypeScript.

### Built for Teams & AI Agents Alike

- **Production Clean Architecture Out of the Box** — No monolithic dumps. Every generated MCP server is organized into feature modules (`domain/`, `application/`, `infrastructure/`) with strict TypeScript, Zod validation, and native Node `>= 20` `fetch`.
- **Dual Transport from Day 1 (`stdio` + Streamable HTTP)** — Run locally in your IDE over `stdio`, or deploy remotely in containers over **Streamable HTTP** (`/mcp`) by flipping a single environment variable (`MCP_TRANSPORT=http`).
- **LLM-First Tool Design** — Normalized `snake_case` tool names, explicit MCP safety annotations (`readOnlyHint`, `destructiveHint`, `idempotentHint`), route filtering (`--read-only`, `--include`, `--exclude`), and global **`McpServer` `instructions`** that guide models on how to use your API safely.
- **Agent-First Workflow (Zero LLM API Keys in the CLI)** — Fully deterministic with `--json` output and a canonical Intermediate Representation (`mcp-anything.ir.json`). Pair it with our official Agent Skill so your coding agent can `scan → enrich descriptions & instructions → generate → verify` with 100% structural accuracy and zero hallucinated routes.
- **Built-in Verification & Inspector DX** — Validate every generated server end-to-end (`tsc --noEmit` + live `stdio` & Streamable HTTP handshakes) and test interactively with `npm run dev:inspect` using the official MCP Inspector.
- **Zero Embedded Secrets** — All authentication (`Bearer`, `API Key`, `Basic`, custom headers) is wired through environment variables documented in `.env.example`.
- **Minimal Dependencies, Maximum Extensibility** — The Go CLI uses only the standard library plus `gopkg.in/yaml.v3`. Adding future `--local` frameworks (Django, .NET, FastAPI, Spring Boot) requires implementing a single pluggable adapter.

---

## How It Works

```text
  API Source (--http / --spec / --local)
        │
        ▼
  [ discovery ]   Auto-discovers OpenAPI/Swagger (JSON/YAML/HTML) or parses source AST
        │
        ▼
  mcp-anything.ir.json   Canonical, human- & agent-editable IR (v1.0)
        │
        ▼
  [ curation ]    Filters routes, normalizes snake_case names, infers safety annotations
        │
        ▼
  [ generation ]  Emits strict TypeScript MCP server (Clean Architecture + Zod + fetch)
        │
        ▼
  [ verification ] Runs tsc --noEmit + real MCP handshake (stdio & Streamable HTTP)
```

---

## Usage Preview

> **Project Status:** Active development. **Phase 0** (repository bootstrap, canonical IR v1.0 contract, and verified TypeScript MCP reference template) is complete. **Phase 1** (`--http` / `--spec` MVP) is next.

```bash
# 1. Generate directly from a live API (auto-discovers OpenAPI / Swagger JSON or YAML)
mcp-anything generate --http https://petstore3.swagger.io/api/v3 --out ./petstore-mcp

# 2. Generate from a local OpenAPI / Swagger file
mcp-anything generate --spec ./openapi.yaml --base-url https://api.example.com --out ./my-mcp

# 3. Generate from local source code without needing Swagger (Phase 2: NestJS first)
mcp-anything generate --local ./my-nestjs-api --base-url http://localhost:3000 --out ./nestjs-mcp

# 4. Agent-First 2-step workflow (scan -> curate IR -> generate -> verify)
mcp-anything scan --http https://petstore3.swagger.io/api/v3 --out ./mcp-anything.ir.json --json
mcp-anything generate --from-ir ./mcp-anything.ir.json --out ./petstore-mcp --json
mcp-anything verify ./petstore-mcp --json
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
├── package.json                       # @modelcontextprotocol/sdk, zod, tsx, dev:inspect
├── tsconfig.json                      # strict: true, ESM (NodeNext)
├── .env.example                       # API_BASE_URL, MCP_TRANSPORT, auth env vars
├── mcp-anything.ir.json               # Snapshot of the IR used to generate the project
├── README.md                          # Ready-to-paste mcp_config.json snippets
└── src/
    ├── index.ts                       # Composition root (wires modules + transport)
    ├── shared/
    │   ├── domain/                    # HttpClientPort, McpToolModule, ApiError
    │   └── infrastructure/            # Zod env config, native fetch client, stdio & HTTP transports, instructions.ts
    └── modules/
        └── <group>/                   # One isolated Clean Architecture module per OpenAPI tag / controller
            ├── domain/                # Zod input schemas + repository port
            ├── application/           # Pure use cases (decoupled from fetch & MCP SDK)
            └── infrastructure/        # HTTP repository adapter + MCP tool registrations
```

---

## Key Flags

| Flag | Description | Default |
| :--- | :--- | :--- |
| `--out <dir>` | Output directory for the generated MCP server | `./<api-name>-mcp` |
| `--base-url <url>` | Override detected API base URL | From spec or `http://localhost:3000` |
| `--transport <mode>` | Included transports: `stdio`, `http`, or `both` | `both` |
| `--read-only` | Expose only safe read operations (`GET` / `HEAD`) | `false` |
| `--include <pattern>` | Include matching paths or tags | All |
| `--exclude <pattern>` | Exclude paths or tags (e.g. `/health,/metrics`) | None |
| `--json` | Deterministic JSON output for AI agents and CI | `false` |
| `--header "K: V"` | Extra HTTP header for authenticated `--http` discovery | None |

---

## Roadmap

- [x] **Phase 0 — Foundation:** Repository bootstrap, canonical IR v1.0 (`internal/shared/domain`), and verified TypeScript Clean Architecture MCP reference (`stdio` + Streamable HTTP).
- [ ] **Phase 1 — OpenAPI MVP (`--http` / `--spec`):** Remote OpenAPI/Swagger auto-discovery (JSON, YAML, Swagger UI/Redoc/Scalar), curation, TypeScript generator, end-to-end `verify`, and official Agent Skill (`skills/mcp-anything/SKILL.md`).
- [ ] **Phase 2 — Static Source Analysis (`--local`):** Pure-Go NestJS analyzer (controllers, DTOs, `class-validator`, `@nestjs/swagger`, JSDoc) on a pluggable `FrameworkAnalyzer` registry.
- [ ] **Phase 3 — Multi-Framework & Sync:** Django/DRF, ASP.NET Core (.NET), FastAPI, Express, Spring Boot, incremental `sync`, and Postman/HAR ingestion.
- [ ] **v2:** GraphQL introspection & generation, plus additional target languages (Python, Go).

---

## Development & Contributing

Contributions are welcome! Check [AGENTS.md](AGENTS.md) for the Clean Architecture dependency rules, verification commands, and Conventional Commits standard.

```bash
# Run Go checks & tests
go vet ./...
go test -count=1 -race -cover ./...

# Typecheck the TypeScript reference server
cd testdata/reference/petstore-mini-mcp && npm install && npm run typecheck
```

## License

Released under the [MIT License](LICENSE).
