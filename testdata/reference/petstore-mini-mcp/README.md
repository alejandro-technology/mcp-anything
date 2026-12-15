# Petstore Mini MCP (Plantilla de Referencia — Fase 0)

Servidor MCP de referencia en TypeScript con **Clean Architecture modular**, correspondiente al IR `mcp-anything.ir.json` (subconjunto de Swagger Petstore v3 en 2 módulos: `pet` y `store`).

## Requisitos
- Node.js `>= 20`

## Instalación y compilación
```bash
npm install
npm run typecheck   # tsc --noEmit (modo strict)
npm run build       # compila a dist/
```

## Ejecución

### Modo desarrollo con MCP Inspector
```bash
npm run dev:inspect
```

### Modo local (`stdio`, por defecto)
```bash
API_BASE_URL=https://petstore3.swagger.io/api/v3 npm start
```

### Modo remoto (`Streamable HTTP` en `/mcp`)
```bash
MCP_TRANSPORT=http MCP_PORT=3001 API_BASE_URL=https://petstore3.swagger.io/api/v3 npm start
```

## Configuración en `mcp_config.json` (`stdio`)
```json
{
  "mcpServers": {
    "petstore-mini-mcp": {
      "command": "node",
      "args": ["/ruta/a/petstore-mini-mcp/dist/index.js"],
      "env": {
        "API_BASE_URL": "https://petstore3.swagger.io/api/v3",
        "PETSTORE_API_KEY": ""
      }
    }
  }
}
```
