import { serve } from '@hono/node-server';
import { Hono } from 'hono';
import notes from './routes/notes';

const app = new Hono();

app.get('/health', (c) => c.json({ ok: true }));

const api = app.basePath('/api/v1');

api.route('/notes', notes);

serve({ fetch: app.fetch, port: 8787 });
