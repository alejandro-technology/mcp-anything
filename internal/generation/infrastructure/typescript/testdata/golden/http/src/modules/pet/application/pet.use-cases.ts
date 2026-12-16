import { runUseCase } from '@shared/application/run-use-case.js';
import type { ToolOutput } from '@shared/domain/tool-module.port.js';
import type { PetRepositoryPort } from '../domain/pet.repository.port.js';
import type {
  FindPetsByStatusInput,
  GetPetByIdInput,
  AddPetInput,
  DeletePetInput,
} from '../domain/pet.schemas.js';

/**
 * Casos de uso del módulo `pet`.
 * Desacoplados de `fetch` y de `@modelcontextprotocol/sdk`.
 */
export class PetUseCases {
  constructor(private readonly repository: PetRepositoryPort) {}

  findPetsByStatus(input: FindPetsByStatusInput): Promise<ToolOutput> {
    return runUseCase(() => this.repository.findPetsByStatus(input));
  }

  getPetById(input: GetPetByIdInput): Promise<ToolOutput> {
    return runUseCase(() => this.repository.getPetById(input));
  }

  addPet(input: AddPetInput): Promise<ToolOutput> {
    return runUseCase(() => this.repository.addPet(input));
  }

  deletePet(input: DeletePetInput): Promise<ToolOutput> {
    return runUseCase(() => this.repository.deletePet(input));
  }
}
