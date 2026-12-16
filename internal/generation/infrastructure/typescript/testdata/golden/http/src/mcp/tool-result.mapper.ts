import type { CallToolResult } from '@modelcontextprotocol/sdk/types.js';
import type { ToolOutput } from '@shared/domain/tool-module.port.js';

export function toCallToolResult(output: ToolOutput): CallToolResult {
  return {
    content: [{ type: 'text', text: output.text }],
    ...(output.isError ? { isError: true } : {}),
  };
}
