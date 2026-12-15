import { Hono } from 'hono';
import { bearerAuth } from 'hono/bearer-auth';
import { zValidator } from '@hono/zod-validator';
import {
  CreateNoteSchema,
  UpdateNoteSchema,
  ListNotesQuerySchema,
  NoteParamSchema,
} from '../schemas';

const notes = new Hono();

notes.use('*', bearerAuth({ token: 'notes-secret-token' }));

/**
 * List notes with optional filtering and pagination.
 */
notes.get('/', zValidator('query', ListNotesQuerySchema), (c) => {
  const q = c.req.query('q');
  return c.json({ notes: [], q });
});

/**
 * Retrieve a single note by its identifier.
 */
notes.get('/:id', zValidator('param', NoteParamSchema), (c) => {
  const id = c.req.param('id');
  return c.json({ id });
});

/**
 * Create a new note.
 */
notes.post('/', zValidator('json', CreateNoteSchema), async (c) => {
  const body = await c.req.json();
  return c.json({ created: body }, 201);
});

/**
 * Update an existing note.
 */
notes.patch(
  '/:id',
  zValidator('param', NoteParamSchema),
  zValidator('json', UpdateNoteSchema),
  async (c) => {
    const id = c.req.param('id');
    const body = await c.req.json();
    return c.json({ id, updated: body });
  },
);

/**
 * Delete a note.
 */
notes.delete('/:id', zValidator('param', NoteParamSchema), (c) => {
  const id = c.req.param('id');
  return c.json({ deleted: id });
});

export default notes;
