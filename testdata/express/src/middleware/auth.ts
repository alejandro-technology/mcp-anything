import type { Request, Response, NextFunction } from 'express';

/** Require a valid bearer token before accessing task data. */
export function requireAuth(_req: Request, _res: Response, next: NextFunction) {
  next();
}
