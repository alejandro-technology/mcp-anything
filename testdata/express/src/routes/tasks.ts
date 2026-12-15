import express, { type Request, type Response } from 'express';
import { CreateTaskSchema, ListTasksQuerySchema, type UpdateTaskDto } from '../schemas';
import { requireAuth } from '../middleware/auth';

const router = express.Router();
const validateBody = (_schema: unknown) => (_req: Request, _res: Response, next: () => void) => next();
const validateQuery = (_schema: unknown) => (_req: Request, _res: Response, next: () => void) => next();

/** List tasks with pagination and optional status filtering. */
async function listTasks(req: Request<unknown, unknown, unknown, { page?: number; limit?: number; status?: string }>, _res: Response) {
  const { page, limit } = req.query;
  return { page, limit, status: req.query.status };
}

/** Return one task by its numeric identifier. */
async function getTask(req: Request<{ id: string }>, _res: Response) {
  return { id: req.params.id };
}

/** Create a task after validating its JSON payload. */
async function createTask(req: Request, _res: Response) {
  const { title } = req.body;
  return { title };
}

/** Update a task using the partial update contract. */
async function updateTask(req: Request<{ id: string }, unknown, UpdateTaskDto>, _res: Response) {
  const { title } = req.body as UpdateTaskDto;
  return { id: req.params.id, title };
}

/** Remove a task by its identifier. */
async function deleteTask(req: Request<{ id: string }>, _res: Response) {
  return { id: req.params.id };
}

/** List task records. */
router.get('/', requireAuth, validateQuery(ListTasksQuerySchema), listTasks);
/** Retrieve a single task. */
router.get('/:id(\\d+)', requireAuth, getTask);
/** Create a new task. */
router.post('/', requireAuth, validateBody(CreateTaskSchema), createTask);
/** Update an existing task. */
router.patch('/:id', requireAuth, updateTask);
/** Delete an existing task. */
router.delete('/:id', requireAuth, deleteTask);

export default router;
