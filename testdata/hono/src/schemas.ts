import { z } from 'zod';

export const CreateNoteSchema = z.object({
  title: z.string().min(1).max(120),
  content: z.string().min(1),
  tags: z.array(z.string()).optional(),
});

export const UpdateNoteSchema = z.object({
  title: z.string().min(1).max(120).optional(),
  content: z.string().min(1).optional(),
});

export const ListNotesQuerySchema = z.object({
  q: z.string().optional(),
  limit: z.number().int().min(1).max(100).optional(),
  offset: z.number().int().min(0).optional(),
});

export const NoteParamSchema = z.object({
  id: z.string().min(1),
});
