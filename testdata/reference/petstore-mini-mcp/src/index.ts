import { createApp } from '@config/composition.js';
import { loadConfig } from '@config/config.js';
import { startHttpServer } from '@mcp/http.transport.js';
import { startStdioServer } from '@mcp/stdio.transport.js';

async function main(): Promise<void> {
  const config = loadConfig();
  const { buildServer } = createApp(config);

  if (config.mcpTransport === 'http') {
    const running = await startHttpServer(buildServer, {
      host: config.mcpHost,
      port: config.mcpPort,
    });
    const shutdown = () => {
      void running.close().finally(() => process.exit(0));
    };
    process.once('SIGINT', shutdown);
    process.once('SIGTERM', shutdown);
    return;
  }

  await startStdioServer(buildServer);
}

main().catch((err: unknown) => {
  const message = err instanceof Error ? err.stack ?? err.message : String(err);
  process.stderr.write(`Fatal error starting MCP server: ${message}\n`);
  process.exit(1);
});
