import type {
  FindPetsByStatusInput,
  GetPetByIdInput,
  AddPetInput,
  DeletePetInput,
} from './pet.schemas.js';

export interface PetRepositoryPort {
  findPetsByStatus(input: FindPetsByStatusInput): Promise<unknown>;
  getPetById(input: GetPetByIdInput): Promise<unknown>;
  addPet(input: AddPetInput): Promise<unknown>;
  deletePet(input: DeletePetInput): Promise<unknown>;
}
