import { PetUseCases } from './modules/pet/application/pet.use-cases.js';
import { PetHttpRepository } from './modules/pet/infrastructure/pet.http.repository.js';
import { PetMcpTools } from './modules/pet/infrastructure/pet.mcp.tools.js';
import { StoreUseCases } from './modules/store/application/store.use-cases.js';
import { StoreHttpRepository } from './modules/store/infrastructure/store.http.repository.js';
import { StoreMcpTools } from './modules/store/infrastructure/store.mcp.tools.js';
import { loadConfig } from './shared/infrastructure/config.js';
import { FetchHttpClient, type AuthSchemeConfig } from './shared/infrastructure/fetch-http.client.js';
import { startHttpServer } from './shared/infrastructure/mcp/http.transport.js';
import { createMcpServer } from './shared/infrastructure/mcp/server.factory.js';
import { startStdioServer } from './shared/infrastructure/mcp/stdio.transport.js';

const AUTH_SCHEMES: readonly AuthSchemeConfig[] = [
  {
    id: 'api_key',
    type: 'apiKey',
    in: 'header',
    paramName: 'api_key',
    envVar: 'PETSTORE_API_KEY',
  },
];

async function main(): Promise<void> {
  const config = loadConfig();

  const httpClient = new FetchHttpClient({
    baseUrl: config.apiBaseUrl,
    timeoutMs: config.apiTimeoutMs,
    authSchemes: AUTH_SCHEMES,
    authEnv: config.authEnv,
  });

  // Composition root: cablea módulos Clean Architecture (domain -> application -> infrastructure).
  const petModule = new PetMcpTools(new PetUseCases(new PetHttpRepository(httpClient)));
  const storeModule = new StoreMcpTools(new StoreUseCases(new StoreHttpRepository(httpClient)));
  const modules = [petModule, storeModule] as const;

  const buildServer = () => createMcpServer(modules);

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
