# Petstore Mini MCP (MCP)

MCP server de referencia sobre un subconjunto de Swagger Petstore v3.

Servidor MCP TypeScript generado por `mcp-anything` a partir de `https://petstore3.swagger.io/api/v3/openapi.json`, con Clean Architecture modular (`src/shared` + `src/modules/<grupo>`).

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

## Tools

### Módulo `pet`

- `find_pets_by_status` — `GET /pet/findByStatus`
- `get_pet_by_id` — `GET /pet/{petId}`
- `add_pet` — `POST /pet`
- `delete_pet` — `DELETE /pet/{petId}`

### Módulo `store`

- `get_inventory` — `GET /store/inventory`

## Autenticación

- `api_key` (apiKey en header "api_key"): variable de entorno `PETSTORE_API_KEY` — usado por: get_inventory
