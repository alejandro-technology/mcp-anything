import { createMcpServer } from '@mcp/server.factory.js';
import { PetUseCases } from '@/modules/pet/application/pet.use-cases.js';
import { PetHttpRepository } from '@/modules/pet/infrastructure/pet.http.repository.js';
import { PetMcpTools } from '@/modules/pet/infrastructure/pet.mcp.tools.js';
import { StoreUseCases } from '@/modules/store/application/store.use-cases.js';
import { StoreHttpRepository } from '@/modules/store/infrastructure/store.http.repository.js';
import { StoreMcpTools } from '@/modules/store/infrastructure/store.mcp.tools.js';
import { FetchHttpClient, type AuthSchemeConfig } from '@shared/infrastructure/fetch-http.client.js';
import type { AppConfig } from './config.js';

const AUTH_SCHEMES: readonly AuthSchemeConfig[] = [
  {
    id: 'api_key',
    type: 'apiKey',
    in: 'header',
    paramName: 'api_key',
    envVar: 'PETSTORE_API_KEY',
  },
];

// Composition root: cablea módulos Clean Architecture (domain -> application -> infrastructure).
export function createApp(config: AppConfig) {
  const httpClient = new FetchHttpClient({
    baseUrl: config.apiBaseUrl,
    timeoutMs: config.apiTimeoutMs,
    authSchemes: AUTH_SCHEMES,
    authEnv: config.authEnv,
  });
  const petModule = new PetMcpTools(new PetUseCases(new PetHttpRepository(httpClient)));
  const storeModule = new StoreMcpTools(new StoreUseCases(new StoreHttpRepository(httpClient)));
  const modules = [petModule, storeModule] as const;

  return {
    modules,
    buildServer: () => createMcpServer(modules),
  };
}
