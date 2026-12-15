export const createProductBodySchema = {
  type: 'object',
  properties: {
    name: { type: 'string', minLength: 2, description: 'Product name' },
    price: { type: 'number', minimum: 0 },
    category: { type: 'string' },
  },
  required: ['name', 'price'],
} as const;

export const listProductsQuerySchema = {
  type: 'object',
  properties: {
    limit: { type: 'integer', minimum: 1, maximum: 100 },
    category: { type: 'string' },
  },
  required: ['limit'],
} as const;
