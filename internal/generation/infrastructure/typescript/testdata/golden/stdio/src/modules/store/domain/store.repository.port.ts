import type {
  GetInventoryInput,
} from './store.schemas.js';

export interface StoreRepositoryPort {
  getInventory(input: GetInventoryInput): Promise<unknown>;
}
