import { z } from 'zod';

export const findPetsByStatusSchema = z.object({
  status: z
    .enum(['available', 'pending', 'sold'])
    .default('available')
    .optional()
    .describe('Status values that need to be considered for filter'),
});
export type FindPetsByStatusInput = z.infer<typeof findPetsByStatusSchema>;

export const getPetByIdSchema = z.object({
  pet_id: z.number().int().min(1).describe('ID of pet to return'),
});
export type GetPetByIdInput = z.infer<typeof getPetByIdSchema>;

export const addPetSchema = z.object({
  body: z
    .object({
      id: z.number().int().optional(),
      name: z.string().min(1),
      photoUrls: z.array(z.string()),
      status: z.enum(['available', 'pending', 'sold']).optional().describe('pet status in the store'),
    })
    .describe('Create a new pet in the store'),
});
export type AddPetInput = z.infer<typeof addPetSchema>;

export const deletePetSchema = z.object({
  pet_id: z.number().int().describe('Pet id to delete'),
  api_key: z.string().optional(),
});
export type DeletePetInput = z.infer<typeof deletePetSchema>;
