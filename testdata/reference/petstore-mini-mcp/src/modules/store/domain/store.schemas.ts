import { z } from 'zod';

export const getInventorySchema = z.object({});
export type GetInventoryInput = z.infer<typeof getInventorySchema>;
