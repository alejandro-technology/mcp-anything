import type { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import type { CallToolResult } from '@modelcontextprotocol/sdk/types.js';
import type { McpToolModule, ToolOutput } from '../../../shared/domain/tool-module.port.js';
import type { StoreUseCases } from '../application/store.use-cases.js';
import {
  getInventorySchema,
} from '../domain/store.schemas.js';

function toCallToolResult(output: ToolOutput): CallToolResult {
  return {
    content: [{ type: 'text', text: output.text }],
    ...(output.isError ? { isError: true } : {}),
  };
}

export class StoreMcpTools implements McpToolModule<McpServer> {
  readonly group = 'store';
  readonly toolNames = ['get_inventory'] as const;

  constructor(private readonly useCases: StoreUseCases) {}

  register(server: McpServer): void {
    server.registerTool(
      'get_inventory',
      {
        title: 'Returns pet inventories by status.',
        description: 'GET /store/inventory — Returns a map of status codes to quantities.',
        inputSchema: getInventorySchema,
        annotations: {
          readOnlyHint: true,
          destructiveHint: false,
          idempotentHint: true,
          openWorldHint: true,
        },
      },
      async (args) => toCallToolResult(await this.useCases.getInventory(args)),
    );
  }
}
