// Package mcpserver expone las capacidades de mcp-anything como servidor MCP
// oficial usando github.com/modelcontextprotocol/go-sdk/mcp sobre stdio y
// Streamable HTTP.
package mcpserver

// ServerInstructions orienta a cualquier agente conectado al servidor MCP de
// mcp-anything sobre el flujo Agent-First recomendado.
const ServerInstructions = `mcp-anything is a deterministic, Agent-First generator that turns an HTTP API (--http), an OpenAPI/Swagger spec (--spec), or local JS/TS (NestJS, Express, Fastify, Hono) or Go (net/http, Gin, Echo, Fiber, Chi) source code (--local) into a production-ready TypeScript MCP server with modular Clean Architecture.

Recommended Agent-First workflow:
1. Scan: Call scan_api with exactly one source (http, spec, or local) to produce a canonical mcp-anything.ir.json (IR v1.0). Use read_only, include, or exclude to avoid tool bloat.
2. Inspect: Call inspect_ir (optionally with only_synthesized=true) to review API metadata, auth schemes, and tools whose descriptionSource is "synthesized".
3. Curate: You (the agent) author clear, concise agent-facing tool descriptions, human-friendly tool summaries (tool.summary is emitted as the MCP tool's visible 'title'—always replace raw 'METHOD /path' fallbacks like 'DELETE /api/v1/brands/{id}' with concise titles like 'Delete brand'), accurate MCP annotations, and global api.instructions, then pass them to curate_ir (a deterministic IR patching tool—it never calls an LLM; it applies your exact edits, marks them descriptionSource="curated" / instructionsSource="curated", and validates IR v1.0 before saving). Never invent endpoints that are not in the source.
4. Generate: Call generate_mcp with from_ir pointing to the curated mcp-anything.ir.json (choose transport: "both", "stdio", or "http"). Do not hand-edit generated TypeScript for changes that belong in the IR.
5. Verify: Call verify_mcp on the generated project directory to run TypeScript typecheck/build and real MCP handshakes (stdio and/or Streamable HTTP). Fix any diagnostics in the IR, regenerate, and verify again until passed=true.

Incremental updates:
- When an upstream API or local codebase evolves after curation, call sync_api (first with dry_run=true to preview the diff) instead of scan_api from scratch. sync_api preserves curated tool descriptions, curated api.instructions, and custom auth envVar names.

Zero-secrets rule:
- Never embed API keys, tokens, passwords, or secrets in IR fields, tool descriptions, or api.instructions. Authentication must only reference environment variable names in SCREAMING_SNAKE_CASE via auth_env_vars.`
