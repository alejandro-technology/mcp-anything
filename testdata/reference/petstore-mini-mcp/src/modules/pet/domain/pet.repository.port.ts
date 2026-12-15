import type {
  AddPetInput,
  DeletePetInput,
  FindPetsByStatusInput,
  GetPetByIdInput,
} from './pet.schemas.js';

export interface PetRepositoryPort {
  findPetsByStatus(input: FindPetsByStatusInput): Promise<unknown>;
  getPetById(input: GetPetByIdInput): Promise<unknown>;
  addPet(input: AddPetInput): Promise<unknown>;
  deletePet(input: DeletePetInput): Promise<unknown>;
}
