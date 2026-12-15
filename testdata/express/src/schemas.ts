import { z } from 'zod';

export const CreateTaskSchema = z.object({
  title: z.string().min(3).max(120),
  description: z.string().max(500).optional(),
  priority: z.enum(['low', 'normal', 'high']).default('normal'),
});

export const ListTasksQuerySchema = z.object({
  page: z.coerce.number().int().min(1).default(1),
  limit: z.coerce.number().int().min(1).max(100).default(20),
  status: z.enum(['open', 'done']).optional(),
});

export interface UpdateTaskDto {
  title?: string;
  description?: string;
  completed?: boolean;
}
