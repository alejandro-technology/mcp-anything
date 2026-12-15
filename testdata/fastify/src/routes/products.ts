import type { FastifyInstance } from 'fastify';
import { createProductBodySchema, listProductsQuerySchema } from '../schemas/product.schema';

export async function productsRoutes(fastify: FastifyInstance) {
  /** List products available in the catalog. */
  fastify.get('/', { schema: { querystring: listProductsQuerySchema } }, async (request) => {
    return { products: [], limit: request.query.limit };
  });

  /** Fetch a single product by its identifier. */
  fastify.get('/:id', {
    schema: {
      params: {
        type: 'object',
        properties: { id: { type: 'string', description: 'Product identifier' } },
        required: ['id'],
      },
    },
  }, async (request) => ({ id: request.params.id }));

  /** Create a product in the catalog. */
  fastify.post('/', {
    schema: { body: createProductBodySchema },
    preHandler: [fastify.authenticate],
  }, async (request) => ({ product: request.body }));

  /** Remove a product from the catalog. */
  fastify.route({
    method: 'DELETE',
    url: '/:id',
    preHandler: fastify.authenticate,
    handler: async (request) => ({ deleted: request.params.id }),
  });
}
