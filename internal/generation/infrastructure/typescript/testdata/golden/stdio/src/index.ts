import { createApp } from '@config/composition.js';
import { loadConfig } from '@config/config.js';
import { startStdioServer } from '@mcp/stdio.transport.js';

async function main(): Promise<void> {
  const config = loadConfig();
  const { buildServer } = createApp(config);

  await startStdioServer(buildServer);
}

main().catch((err: unknown) => {
  const message = err instanceof Error ? err.stack ?? err.message : String(err);
  process.stderr.write(`Fatal error starting MCP server: ${message}\n`);
  process.exit(1);
});
