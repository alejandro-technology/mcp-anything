---
name: mcp-anything
description: Use this skill when turning an HTTP API, an OpenAPI/Swagger JSON or YAML spec, or local JS/TS (NestJS, Express, Fastify, Hono) or Go (net/http, Gin, Echo, Fiber, Chi) source code into a production-ready TypeScript MCP server with mcp-anything — either via its built-in official MCP server (`mcp-anything mcp` tools: scan_api, inspect_ir, curate_ir, generate_mcp, sync_api, verify_mcp, version) or via the CLI with `--json`. Covers choosing --http, --spec, or --local; running the Agent-First scan -> inspect/curate IR -> generate -> verify workflow; incremental sync; enriching tool descriptions and global api.instructions; filtering routes with --read-only, --include, and --exclude; and connecting clients over stdio or Streamable HTTP.
---

# mcp-anything

`mcp-anything` is a deterministic, Agent-First Go tool that generates TypeScript MCP servers with modular Clean Architecture from an API source. It never calls an LLM and never requires API keys. It emits a canonical Intermediate Representation (`mcp-anything.ir.json`, IR v1.0) that you curate in a separate step, then generates and verifies the server.

`mcp-anything` can be driven in two complementary ways:
1. **Built-in MCP server (`mcp-anything mcp`, preferred when connected):** Exposes typed MCP tools (`scan_api`, `inspect_ir`, `curate_ir`, `generate_mcp`, `sync_api`, `verify_mcp`, `version`) built with the official Go MCP SDK (`stdio` and Streamable HTTP) and sends workflow guidance in `initialize.instructions`.
2. **CLI with `--json`:** Deterministic shell commands (`scan`, `generate`, `sync`, `verify`, `version`) with structured JSON output and deterministic exit codes.

## When to use this skill

Use this skill whenever the user wants to expose an existing HTTP API as an MCP server, regenerate or enrich an MCP server from an IR, or validate a generated MCP project.

### Choose the right source flag

| Flag | Use it when | Notes |
| :--- | :--- | :--- |
| `--http <url>` | The API is reachable and may expose OpenAPI/Swagger (JSON, YAML, Swagger UI, Redoc, or Scalar). | Auto-discovers the spec. Pass `--header "Authorization: Bearer ..."` only when discovery itself needs auth; prefer an env var read by your shell, never commit the value. |
| `--spec <file>` | You have a local OpenAPI 3.x or Swagger 2.0 file (JSON or YAML). | Use `--base-url <url>` when the spec has no usable `servers`/`host` value. |
| `--local <dir>` | You only have source code and no spec. | Supports static AST analysis for **JS/TS** (`nestjs`, `express`, `fastify`, `hono`), **Go** (`go-stdlib`, `gin`, `echo`, `fiber`, `chi`), **C#** (`aspnet`), and **Java** (`spring`); supply `--base-url` for the runtime API. |

## Using the `mcp-anything` MCP server (preferred when connected)

If the `mcp-anything` MCP server is connected in your client, prefer its tools over shelling out — they invoke the same Go use cases in-process, return structured JSON, and validate IR edits strictly on save:

| MCP Tool | Purpose |
| :--- | :--- |
| `scan_api` | Scan `http`, `spec`, or `local` into `mcp-anything.ir.json` (supports `read_only`, `include`, `exclude`, `headers`). |
| `inspect_ir` | Load and validate `mcp-anything.ir.json`; pass `only_synthesized: true` to focus on tools that need curation. |
| `curate_ir` | Deterministic IR patching tool: applies the curated `api` metadata/`instructions`, tool descriptions/annotations, and `auth_env_vars` **authored by the agent** into `mcp-anything.ir.json`, marks them `"curated"`, and validates IR v1.0 (never calls an LLM). |
| `generate_mcp` | Generate the TypeScript MCP server from `from_ir` (or directly from `http`/`spec`/`local`) with `transport: "both" \| "stdio" \| "http"`. |
| `sync_api` | Re-scan an evolved API into an existing IR while preserving curated fields (`dry_run: true` to preview diff, `out` to regenerate). |
| `verify_mcp` | Run `npm install` (unless `skip_install`), `tsc --noEmit`, build, and real `stdio`/HTTP MCP handshakes. |
| `version` | Inspect `mcp-anything` version, IR contract version, and supported frameworks/transports. |

Recommended MCP tool sequence: `scan_api` → `inspect_ir(only_synthesized=true)` → `curate_ir` → `generate_mcp(from_ir=...)` → `verify_mcp`. For API updates, run `sync_api(dry_run=true)` → `sync_api` → curate any newly added tools with `curate_ir` → `verify_mcp`.

### Configure the `mcp-anything` MCP server

Run the built-in setup command to register `mcp-anything` in your client with a non-destructive merge (then restart or reload your client to activate it):

```bash
# Supported clients: antigravity | claude-code | claude-desktop | codex | opencode | vscode
mcp-anything setup mcp --client antigravity
mcp-anything setup mcp --client claude-code --local   # or --global
mcp-anything setup mcp --client vscode                # writes .vscode/mcp.json by default
mcp-anything setup mcp --client codex --dry-run       # preview without writing

# Install the official skill offline (local project or global HOME)
mcp-anything setup skill --local
mcp-anything setup skill --global
```

Or configure manually over `stdio` (e.g. `mcp_config.json`):

```json
{
  "mcpServers": {
    "mcp-anything": {
      "command": "mcp-anything",
      "args": ["mcp"]
    }
  }
}
```

Or over Streamable HTTP (endpoint `/mcp`, health check `/health`):

```bash
mcp-anything mcp --transport http --host 127.0.0.1 --port 3001
# Also configurable via MCP_TRANSPORT=http MCP_HOST=127.0.0.1 MCP_PORT=3001 MCP_PATH=/mcp
```

## Agent-First CLI workflow (always use `--json`)

Use the 2-step workflow when you need to improve descriptions, metadata, or instructions. Pass `--json` to every command so you can parse structured output, diagnostics, and deterministic exit codes.

### 1. Scan into the canonical IR

```bash
mcp-anything scan --http https://petstore3.swagger.io/api/v3 \
  --out ./mcp-anything.ir.json --json
```

```bash
mcp-anything scan --spec ./openapi.yaml --base-url https://api.example.com \
  --out ./mcp-anything.ir.json --json
```

```bash
mcp-anything scan --local ./my-nestjs-api --base-url http://localhost:3000 \
  --out ./mcp-anything.ir.json --json
```

Read the JSON result and its diagnostics before editing. Fix discovery problems (auth headers, base URL, spec format, filtering) by re-running `scan` instead of hand-writing routes.

### 2. Curate the IR, then generate and verify

You (the agent) decide and author the improved descriptions, MCP annotations, and global `api.instructions`. To persist those edits safely into `mcp-anything.ir.json`, prefer the deterministic `curate_ir` MCP tool when the `mcp-anything` MCP server is connected (it applies your exact patch, sets `"curated"`, and validates IR v1.0—it never calls an LLM itself), or edit `mcp-anything.ir.json` conservatively by hand. The IR codec rejects unknown fields and invalid v1.0 values, so preserve the existing structure and every valid HTTP binding/schema. Never invent endpoints that are not in the source.

```bash
mcp-anything generate --from-ir ./mcp-anything.ir.json \
  --out ./my-api-mcp --json
mcp-anything verify ./my-api-mcp --json
```

Repeat `curate IR -> generate --from-ir -> verify` until `verify --json` passes. Do not patch the generated TypeScript by hand for changes that belong in the IR; fix the IR and regenerate.

### 3. Incremental updates (`mcp-anything sync`)

When the upstream API or local source code evolves after you have already curated `mcp-anything.ir.json`, use `sync` instead of re-running `scan` from scratch:

```bash
# Preview changes without modifying files
mcp-anything sync --local ./my-api --ir ./mcp-anything.ir.json --dry-run --json

# Update the IR in place and regenerate the MCP project while preserving curated fields
mcp-anything sync --local ./my-api --ir ./mcp-anything.ir.json --out ./my-api-mcp --json
```

`sync` preserves:
- Tool `description`, `summary`, and `annotations` where `descriptionSource == "curated"`.
- Global `api.instructions` (and curated `api.title`/`api.description`/`api.websiteUrl`) where `instructionsSource == "curated"`.
- Custom `auth[].envVar` names.

It reports a deterministic diff (`added`, `updated`, `removed`, `preservedCurated`, `preservedInstructions`) so you only need to curate newly added tools and re-run `mcp-anything verify`.

## Enriching the IR

### Tool descriptions and `descriptionSource`

Each tool has `summary`, `description`, and `descriptionSource`. The source values are `spec`, `jsdoc`, `synthesized`, and `curated`.

- `synthesized` means the CLI inferred a description (and often a raw `METHOD /path` `summary` like `DELETE /api/v1/brands/{id}`) from route/method/schema data. Improve both `summary` (which is emitted as the MCP tool's visible `title` in clients like MCP Inspector — use a concise human-friendly title like `"Delete brand"`) and `description` (a concise agent-facing explanation of what the tool does, when to use it, important constraints, and side effects).
- When you author or materially rewrite a tool's `summary` or `description`, change `"descriptionSource": "synthesized"` to `"descriptionSource": "curated"` (automatic when using `curate_ir`).
- Keep the tool `name` in snake_case and unchanged unless you are intentionally curating a collision; preserve `group`, `http`, `inputSchema`, and `paramBindings` so the generated Zod/HTTP layer stays valid.
- Make destructive or side-effecting behavior explicit in the description and in `annotations`.

Example tool field change:

```json
{
  "name": "delete_pet",
  "description": "Elimina una mascota por petId. Operación destructiva e irreversible; confirma con el usuario antes de invocarla.",
  "descriptionSource": "curated"
}
```

### Global `api.instructions` and metadata

`api.instructions` is emitted as the MCP server's `instructions` field in `initialize`, so it is the first place an LLM learns how to operate the server.

- Author global guidance in `api.instructions`: what the API covers, module/tool groups, recommended discovery order, required authentication environment variables, and confirmation rules for destructive tools.
- Set `"instructionsSource": "curated"` after authoring it.
- Curate the metadata passed to `new McpServer(...)`: `api.title` (human-friendly name), `api.description` (one-paragraph server summary), and `api.websiteUrl` (absolute `http(s)` URL; omit if unknown). Keep `api.name` as kebab-case and `api.version` non-empty.

Example:

```json
{
  "api": {
    "title": "Petstore Mini MCP",
    "description": "MCP server for the Petstore catalog: find, inspect, create, and delete pets plus read store inventory.",
    "websiteUrl": "https://petstore3.swagger.io",
    "instructions": "Use find_pets_by_status to discover valid pet IDs before get_pet_by_id or delete_pet. get_inventory requires PETSTORE_API_KEY. Always ask the user for confirmation before delete_pet.",
    "instructionsSource": "curated"
  }
}
```

### Filtering routes

Filter which routes become tools while scanning or generating directly:

- `--read-only` keeps only safe read operations (`GET` / `HEAD`, plus safe `OPTIONS` where applicable). Use it for read-only assistants.
- `--include <pattern>` keeps matching paths or tags (comma-separated patterns such as `pet,store` or `/users/*`).
- `--exclude <pattern>` drops matching paths or tags (for example `/health,/metrics`).

```bash
mcp-anything scan --http https://api.example.com \
  --read-only --exclude "/health,/metrics" --include "orders,users" \
  --out ./mcp-anything.ir.json --json
```

Filtering removes tools from the IR; do not rely on annotations alone to hide risky operations. After filtering, set accurate MCP `annotations` on each remaining tool: `readOnlyHint`, `destructiveHint`, `idempotentHint`, and `openWorldHint`. Mark deprecated operations with `"deprecated": true`.

### Zero-secrets rule

Never embed API keys, tokens, passwords, or client secrets in the IR, generated source, README, or `.env.example` values. Authentication is expressed only as `auth` schemes with an environment variable name (`auth[].envVar`, `SCREAMING_SNAKE_CASE`) and referenced from tools via `authIds`. Generated servers read credentials from the environment at runtime and document the variable names in `.env.example`. Keep real values in the user's local environment or secret manager.

## Verify before finishing

```bash
mcp-anything verify ./my-api-mcp --json
```

Verification checks `package.json`, installs dependencies when needed, runs `npm run typecheck` and `npm run build`, performs real MCP handshakes for the applicable transports (`stdio` and/or Streamable HTTP), confirms `serverInfo.name` and `instructions` are non-empty, and cross-checks exposed tools against `mcp-anything.ir.json` when present. Treat any non-zero exit or error diagnostic as blocking; fix the IR, regenerate, and verify again.

## Inspect and connect

From the generated project:

```bash
cd ./my-api-mcp
npm install
npm run build
npm run dev:inspect   # opens MCP Inspector against the TypeScript source
```

Run the server over stdio:

```bash
npm start
```

Connect a stdio MCP client (for example `mcp_config.json`) to the built entry point, providing secrets through environment variables:

```json
{
  "mcpServers": {
    "my-api-mcp": {
      "command": "node",
      "args": ["/absolute/path/to/my-api-mcp/dist/index.js"],
      "env": {
        "API_BASE_URL": "https://api.example.com",
        "MY_API_KEY": "set-this-in-your-local-environment"
      }
    }
  }
}
```

Run the server over Streamable HTTP (endpoint `/mcp`, health check `/health`):

```bash
MCP_TRANSPORT=http MCP_HOST=127.0.0.1 MCP_PORT=3001 npm start
# or directly:
MCP_TRANSPORT=http MCP_HOST=127.0.0.1 MCP_PORT=3001 node dist/index.js
```

Point a remote MCP client at `http://127.0.0.1:3001/mcp` (or the deployed host and port). Keep `MCP_HOST`/`MCP_PORT` configurable and ensure auth environment variables are injected by the deployment, never committed.
