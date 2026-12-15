import express from 'express';

const router = express.Router();

/** Check whether the service is ready to receive requests. */
router.get('/health', (_req, res) => res.json({ status: 'ok' }));

export default router;
