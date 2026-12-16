/**
 * Resultado de un caso de uso, independiente del transporte/SDK MCP.
 * La capa de infraestructura MCP lo traduce a CallToolResult.
 */
export interface ToolOutput {
  readonly isError: boolean;
  readonly text: string;
}

/**
 * Contrato uniforme de registro de módulos. Genérico sobre el "servidor"
 * para que el dominio no dependa de @modelcontextprotocol/sdk.
 */
export interface McpToolModule<TServer> {
  /** Slug del grupo (IR `group`), coincide con src/modules/<group>/. */
  readonly group: string;
  /** Nombres de las tools que registra el módulo (IR `tools[].name`). */
  readonly toolNames: readonly string[];
  register(server: TServer): void;
}
