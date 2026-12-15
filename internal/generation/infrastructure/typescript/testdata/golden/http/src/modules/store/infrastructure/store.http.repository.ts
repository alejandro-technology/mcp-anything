import type { HttpClientPort } from '../../../shared/domain/http-client.port.js';
import type { StoreRepositoryPort } from '../domain/store.repository.port.js';
import type {
  GetInventoryInput,
} from '../domain/store.schemas.js';

export class StoreHttpRepository implements StoreRepositoryPort {
  constructor(private readonly http: HttpClientPort) {}

  async getInventory(_input: GetInventoryInput): Promise<unknown> {
    const res = await this.http.request({
      method: 'GET',
      path: '/store/inventory',
      accept: 'application/json',
      auth: ['api_key'],
    });
    return res.data;
  }
}
