import { runUseCase } from '@shared/application/run-use-case.js';
import type { ToolOutput } from '@shared/domain/tool-module.port.js';
import type { StoreRepositoryPort } from '../domain/store.repository.port.js';
import type {
  GetInventoryInput,
} from '../domain/store.schemas.js';

/**
 * Casos de uso del módulo `store`.
 * Desacoplados de `fetch` y de `@modelcontextprotocol/sdk`.
 */
export class StoreUseCases {
  constructor(private readonly repository: StoreRepositoryPort) {}

  getInventory(input: GetInventoryInput): Promise<ToolOutput> {
    return runUseCase(() => this.repository.getInventory(input));
  }
}
