# AGENTS.md — `mcp-anything`

Guía operativa para agentes de IA y contribuidores en `github.com/alejandro-technology/mcp-anything`.

---

## 1. Contexto

- **Qué es:** CLI determinista en Go (*Agent-First*, sin API keys de LLM) que genera servidores MCP en TypeScript con Clean Architecture modular desde `--http <url>`, `--spec <file|url>`, `--local <dir>` o `--from-ir <ir.json>`. Comandos: `scan`, `generate`, `sync`, `verify`, `mcp`, `setup`, `version`.
- **Estado:** Fases 0–3 completas (v1) según `../PLAN.md` y `README.md`.
- **Fuentes de diseño (no rehacer la arquitectura):**
  - `../PLAN.md` — fases y decisiones cerradas.
  - `../docs/01-vision-y-alcance.md` — UX/flags y alcance v1 vs v2.
  - `../docs/02-arquitectura.md` — Clean Architecture y puertos.
  - `../docs/03-modelo-de-datos.md` — contrato IR v1.0 y naming.
  - `../docs/04-casos-de-prueba.md` — fixtures y pirámide de tests.
- **Skill oficial:** `skills/mcp-anything/SKILL.md` (mantenerla sincronizada si cambian flags/flujos).

## 2. Arquitectura CLI Go (`cmd/`, `internal/`)

- Módulos: `internal/{discovery,curation,generation,verification}/{domain,application,infrastructure}` + `internal/shared/domain` + `internal/mcpserver` (servidor MCP oficial sobre `github.com/modelcontextprotocol/go-sdk/mcp`) + `internal/setup` (`setup skill` con `skills/embed.go` y `setup mcp` para clientes soportados).
- Regla de dependencias: `domain/` solo stdlib e `internal/shared/domain`; `application/` solo puertos de `domain/` y `shared/domain`; `infrastructure/` implementa adaptadores; `internal/mcpserver/` actúa como adaptador de entrada sobre los casos de uso.
- **Dependencias externas:** stdlib + `gopkg.in/yaml.v3` + `github.com/modelcontextprotocol/go-sdk` (SDK oficial de MCP en Go para `mcp-anything mcp`). No añadir dependencias innecesarias a `go.mod`.
- **Composition root:** `cmd/mcp-anything/main.go` (`newDefaultApp`, `run`). Ahí se registran adaptadores y se definen los códigos de salida deterministas 0–7 (`exitOK`…`exitVerification`).
- **`--local` v1:** JS/TS `nestjs`, `express`, `fastify`, `hono`; Go `go-stdlib`, `gin`, `echo`, `fiber`, `chi`; C# `aspnet` (ASP.NET Core); Java `spring` (Spring Boot / MVC). Analizadores en `internal/discovery/infrastructure/frameworks/<fw>/` sobre helpers compartidos `jscommon/`, `gocommon/` e `irbuilder/`.
- **Orden del registry es crítico** (`newDefaultApp`): `nestjs` antes de `fastify`/`hono`/`express`; `gin`/`echo`/`fiber`/`chi` antes de `stdlib` (fallback `net/http`). Nuevo framework = puerto `FrameworkAnalyzer`, paquete propio, fixture en `testdata/<framework>/` y registro en `main.go`.
- **IR:** `mcp-anything.ir.json` v1.0 en `internal/shared/domain/{ir,validate,codec}.go`; el codec rechaza campos desconocidos. Los cambios de contrato deben ser retrocompatibles y actualizar `../docs/03-modelo-de-datos.md`.
- **Curaciones:** `curation/domain/sync.go` preserva descripciones `descriptionSource=curated`, `api.instructions` (`instructionsSource=curated`) y `auth[].envVar`. No editar el TS generado a mano: editar el IR y regenerar.
- **Filtros:** `--include`/`--exclude` son glob sobre path, group y name; `--exclude` gana sobre `--include`; `--read-only` admite GET/HEAD/OPTIONS.
- **Exit codes / JSON:** `--json` emite sobres deterministas (`ok`, `command`, `exitCode`, `error`/`warnings`) y los errores llevan diagnósticos tipados (`shared.Diagnostic`). `reorderFlagsFirst` (flags.go) permite flags tras posicionales (`verify ./dir --json`).

## 3. Servidor MCP generado en TypeScript

- **Plantilla de referencia:** `testdata/reference/petstore-mini-mcp/` (debe seguir compilando y estar alineada con la salida del generador).
- **Generador:** `internal/generation/infrastructure/typescript/` con plantillas en `templates/` y estáticos en `templates/static/`. Golden files en `internal/generation/infrastructure/typescript/testdata/golden/{both,http,stdio}`.
- **Stack:** ESM (`"type": "module"`), Node `>= 20`, `NodeNext`, `strict: true` + `noUncheckedIndexedAccess`, `verbatimModuleSyntax` (imports relativos con sufijo `.js`), `@modelcontextprotocol/sdk`, `zod` v4 y `fetch` nativo (sin axios/express).
- **Sin DOM lib:** `lib: ["ES2023"]`, `types: ["node"]` — no usar tipos DOM como `BodyInit`; tipar bodies como `string | undefined`.
- **Clean Architecture:** `src/shared/{domain,infrastructure}` + `src/modules/<group>/{domain,application,infrastructure}`. `application/` no importa `fetch` ni `@modelcontextprotocol/sdk`.
- **Transportes:** `stdio` y Streamable HTTP (`/mcp` sobre `node:http`), `--transport stdio|http|both` (default `both`), runtime vía `MCP_TRANSPORT=stdio|http`; `MCP_PORT=0` elige puerto efímero.
- **Metadata/instructions:** `server.factory.ts` pasa `{ name, version, title, description, websiteUrl }` e `{ instructions }` a `new McpServer(...)`; `instructions.ts` es dedicado.
- **Scripts obligatorios en `package.json` generado:** `build` (`tsc -p tsconfig.json`), `typecheck` (`tsc -p tsconfig.json --noEmit`), `start`, `start:http` (`MCP_TRANSPORT=http node dist/index.js`), `dev` (`tsx src/index.ts`), `dev:inspect`.
- **Secretos:** cero credenciales embebidas; auth solo por `auth[].envVar` (`SCREAMING_SNAKE_CASE`) documentada en `.env.example`; los valores se leen de entorno en runtime.

## 4. Verificación y Tests

```bash
# Go: vet + suite completa (incluye E2E offline que compilan/ejecutan el TS generado con Node)
go vet ./...
go test -count=1 -race -cover ./...
go build ./...

# Un test concreto
go test ./internal/generation/infrastructure/typescript -run TestGolden_Petstore -v

# Regenerar golden files tras cambios intencionales en el generador
go test ./internal/generation/infrastructure/typescript -run TestGolden -update

# Plantilla TS de referencia
cd testdata/reference/petstore-mini-mcp && npm install && npm run typecheck && npm run build

# Smoke tests contra APIs públicas reales (tag live, no bloquean CI)
go test -tags=live ./cmd/mcp-anything -run TestLive_PublicAPIs -v
```

- Los tests E2E offline requieren `node` en PATH (si falta, muchos hacen `t.Skip`) y `npm` si no hay `node_modules`. Para evitar red, `linkOrInstallNodeModules` reutiliza por symlink `testdata/reference/petstore-mini-mcp/node_modules`; instálalo con `npm install` en la referencia.
- `internal/verification/infrastructure/handshake_integration_test.go` se salta si faltan `node_modules` **y** `dist/index.js` de la referencia: ejecuta `npm run build` en la plantilla si lo tocas.
- Fixtures: `testdata/openapi/*` (specs congeladas) y `testdata/{nestjs,express,fastify,hono,go-*}/`; el `--local` se testea offline por fixture + integración E2E.

## 5. Commits

Conventional Commits v1.0, atómicos, asunto imperativo en minúsculas ≤72 chars sin punto final. Tipos: `feat`, `fix`, `refactor`, `test`, `docs`, `chore`, `build`, `ci`, `perf`. Scopes recomendados: `repo`, `ir`, `discovery`, `curation`, `generation`, `verification`, `cli`, `skill`, `reference`, `nestjs` (usar el nombre del framework si aplica).

Antes de commitear: `go vet ./...` y `go test -count=1 -race ./...` verdes (y `npm run typecheck` si se toca la plantilla TS). Nunca commitear `.env`, `.codegraph/`, `node_modules/`, `dist/`, binarios, ni lockfiles de la plantilla de referencia (ya ignorados en `.gitignore`). No usar `git push --force` sobre `main`.
