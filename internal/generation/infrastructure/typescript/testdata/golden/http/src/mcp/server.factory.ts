import { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import type { McpToolModule } from '@shared/domain/tool-module.port.js';
import { SERVER_INSTRUCTIONS } from './instructions.js';

export interface ServerMetadata {
  readonly name: string;
  readonly version: string;
  readonly title: string;
  readonly description: string;
  readonly websiteUrl?: string;
}

export const SERVER_METADATA: ServerMetadata = {
  name: 'petstore-mini-mcp',
  version: '1.0.0',
  title: 'Petstore Mini MCP',
  description: 'MCP server de referencia sobre un subconjunto de Swagger Petstore v3.',
  websiteUrl: 'https://swagger.io',
};

/**
 * Crea una nueva instancia de McpServer con metadata, instructions y módulos registrados.
 * En modo Streamable HTTP se invoca una vez por sesión para mantener aislamiento.
 */
export function createMcpServer(modules: readonly McpToolModule<McpServer>[]): McpServer {
  const server = new McpServer(
    {
      name: SERVER_METADATA.name,
      version: SERVER_METADATA.version,
      title: SERVER_METADATA.title,
      description: SERVER_METADATA.description,
      ...(SERVER_METADATA.websiteUrl ? { websiteUrl: SERVER_METADATA.websiteUrl } : {}),
    },
    {
      instructions: SERVER_INSTRUCTIONS,
    },
  );

  for (const mod of modules) {
    mod.register(server);
  }

  return server;
}
