import type { HttpClientPort } from '../../../shared/domain/http-client.port.js';
import type { PetRepositoryPort } from '../domain/pet.repository.port.js';
import type {
  FindPetsByStatusInput,
  GetPetByIdInput,
  AddPetInput,
  DeletePetInput,
} from '../domain/pet.schemas.js';

export class PetHttpRepository implements PetRepositoryPort {
  constructor(private readonly http: HttpClientPort) {}

  async findPetsByStatus(input: FindPetsByStatusInput): Promise<unknown> {
    const res = await this.http.request({
      method: 'GET',
      path: '/pet/findByStatus',
      query: { status: input.status },
      accept: 'application/json',
    });
    return res.data;
  }

  async getPetById(input: GetPetByIdInput): Promise<unknown> {
    const res = await this.http.request({
      method: 'GET',
      path: `/pet/${encodeURIComponent(String(input.pet_id))}`,
      accept: 'application/json',
    });
    return res.data;
  }

  async addPet(input: AddPetInput): Promise<unknown> {
    const res = await this.http.request({
      method: 'POST',
      path: '/pet',
      body: input.body,
      contentType: 'application/json',
      accept: 'application/json',
    });
    return res.data;
  }

  async deletePet(input: DeletePetInput): Promise<unknown> {
    const res = await this.http.request({
      method: 'DELETE',
      path: `/pet/${encodeURIComponent(String(input.pet_id))}`,
      headers: { api_key: input.api_key },
      accept: 'application/json',
    });
    return res.data;
  }
}
