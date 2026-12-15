# AGENTS.md — `mcp-anything`

Guía operativa para agentes de IA y contribuidores que trabajen en `github.com/alejandro-technology/mcp-anything`.

---

## 1. Contexto y Diseño

- **Repositorio:** `github.com/alejandro-technology/mcp-anything` (Licencia MIT).
- **Qué construimos:** Una CLI en Go determinista y *Agent-First* que genera servidores MCP en TypeScript estructurados con **Clean Architecture modular** a partir de APIs en vivo (`--http`), specs OpenAPI/Swagger JSON/YAML (`--spec`) o código fuente local (`--local`, empezando por NestJS).
- **Documentación de diseño (no rehacer la arquitectura):**
  - `../PLAN.md` — Hoja de ruta por fases y decisiones técnicas cerradas.
  - `../docs/01-vision-y-alcance.md` — Visión, UX de comandos/flags y alcance v1 vs v2.
  - `../docs/02-arquitectura.md` — Clean Architecture modular (CLI Go y MCP TS generado) y puertos.
  - `../docs/03-modelo-de-datos.md` — Contrato IR v1.0 (`mcp-anything.ir.json`), naming y mapeo Zod.
  - `../docs/04-casos-de-prueba.md` — APIs públicas de prueba, fixtures NestJS y pirámide de tests.

---

## 2. Reglas de Arquitectura y Dependencias

### CLI en Go (`cmd/` e `internal/`)
- **Clean Architecture modular por feature:** `internal/<modulo>/{domain,application,infrastructure}` + `internal/shared/domain`.
- **Regla estricta de dependencias:**
  - `domain/` contiene entidades, value objects, errores y puertos (interfaces). **No importa** `application/`, `infrastructure/` ni librerías externas.
  - `application/` contiene casos de uso y solo depende de puertos de `domain/` y `internal/shared/domain`.
  - `infrastructure/` implementa los adaptadores concretos (HTTP, OpenAPI/YAML, frameworks `--local`, generador TS, verificador).
- **Dependencias externas en `go.mod`:** Librería estándar de Go + **`gopkg.in/yaml.v3` como única dependencia externa permitida**. No añadir otros módulos.
- **Determinismo y Agent-First:** La CLI nunca usa API keys de LLMs. Soporta `--json`, códigos de salida deterministas, y preserva `descriptionSource` / `instructionsSource` en el IR.
- **Skill oficial:** Vive en `skills/mcp-anything/SKILL.md` dentro de este repositorio.

### Servidor MCP generado en TypeScript
- **Plantilla de referencia validada:** `testdata/reference/petstore-mini-mcp/`.
- **Stack:** ESM (`"type": "module"`), Node `>= 20`, TypeScript `strict: true`, `@modelcontextprotocol/sdk`, `zod` y `fetch` nativo (sin `axios` ni `express`).
- **Clean Architecture modular:** `src/shared/{domain,infrastructure}` + `src/modules/<grupo>/{domain,application,infrastructure}`.
  - Los casos de uso en `modules/<grupo>/application/` no importan `fetch` ni `@modelcontextprotocol/sdk`.
- **Transportes:** `stdio` y `Streamable HTTP` (`/mcp` sobre `node:http` nativo, default `--transport both` conmutable con `MCP_TRANSPORT=stdio|http`).
- **Metadatos e `instructions`:** Siempre pasar `{ name, version, title, description, websiteUrl }` y `{ instructions }` a `new McpServer(...)` con archivo dedicado `src/shared/infrastructure/mcp/instructions.ts`.
- **Scripts obligatorios en `package.json` generado:**
  - `"build": "tsc -p tsconfig.json"`
  - `"typecheck": "tsc -p tsconfig.json --noEmit"`
  - `"start": "node dist/index.js"`
  - `"start:http": "MCP_TRANSPORT=http node dist/index.js"`
  - `"dev": "tsx src/index.ts"`
  - `"dev:inspect": "npx -y @modelcontextprotocol/inspector npx tsx src/index.ts"`
- **Sin DOM lib:** `tsconfig.json` usa `lib: ["ES2023"]` y `types: ["node"]` — no usar tipos DOM como `BodyInit` (tipar el body como `string | undefined`).
- **Cero secretos embebidos:** Toda autenticación se inyecta vía variables de entorno documentadas en `.env.example`.

---

## 3. Verificación Local

```bash
# Go (CLI y módulos)
go vet ./...
go test -count=1 -race -cover ./...
go build ./...

# Plantilla TS de referencia
cd testdata/reference/petstore-mini-mcp
npm run typecheck
npm run build
```

---

## 4. Estándar de Commits

Este repositorio sigue **Conventional Commits v1.0** con commits atómicos, claros y verificados.

### Formato
```text
<type>(<scope>): <resumen imperativo en minúsculas, máx. 72 caracteres>

<cuerpo opcional: qué cambió y por qué; usar viñetas si agrupa varios puntos>

<footer opcional: Refs: ..., BREAKING CHANGE: ...>
```

### Tipos permitidos (`type`)
| Tipo | Cuándo usarlo |
| :--- | :--- |
| `feat` | Nueva funcionalidad, módulo, comando o capacidad visible |
| `fix` | Corrección de un bug |
| `refactor` | Reestructuración sin cambiar comportamiento externo |
| `test` | Añadir o mejorar tests y fixtures/snapshots |
| `docs` | Cambios de documentación (`README.md`, `AGENTS.md`, `skills/`) |
| `chore` | Mantenimiento del repositorio (`.gitignore`, licencia, tooling) |
| `build` | Cambios de build o dependencias (`go.mod`, `package.json`) |
| `ci` | Pipelines de integración continua |
| `perf` | Mejoras de rendimiento |

### Scopes recomendados (`scope`)
`repo`, `ir`, `discovery`, `curation`, `generation`, `verification`, `cli`, `skill`, `reference`, `nestjs`.

### Reglas obligatorias
1. **Imperativo y conciso:** sin punto final en el asunto (`feat(discovery): add swagger ui html spec extractor`).
2. **Atómicos por unidad lógica:** un commit por módulo, feature o fix completo; no mezclar refactors no relacionados con features.
3. **Siempre verde antes de commitear:** ejecutar `go vet ./...` y `go test -count=1 -race ./...` (y `npm run typecheck` si se modifica la plantilla TS).
4. **Cero basura en Git:** nunca commitear credenciales (`.env`), `node_modules/`, `dist/`, binarios compilados ni lockfiles de prueba no solicitados.
5. **Seguridad de historial:** no usar `git push --force` sobre `main`.

### Ejemplos
```text
feat(repo): bootstrap phase 0 layout, IR v1.0 contract, and TS MCP reference

- Initialize Go module with gopkg.in/yaml.v3 and Clean Architecture layout
- Implement canonical IR v1.0 domain entities, strict codec, and validator
- Add verified TypeScript MCP reference server (stdio + Streamable HTTP)
```

```text
feat(discovery): implement OpenAPI 3.x and Swagger 2.0 JSON/YAML parser
```

```text
fix(generation): escape path parameters with encodeURIComponent
```
