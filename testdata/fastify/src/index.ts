import Fastify from 'fastify';
import { productsRoutes } from './routes/products';

const app = Fastify();

/** Basic health status for the service. */
app.get('/health', async () => ({ status: 'ok' }));

app.register(productsRoutes, { prefix: '/api/v1/products' });

app.listen({ port: 3100, host: '0.0.0.0' });
