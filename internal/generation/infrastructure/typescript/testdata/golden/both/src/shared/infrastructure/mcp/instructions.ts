/**
 * Instrucciones globales enviadas en el handshake `initialize` de McpServer.
 * Generado desde `api.instructions` del IR (source: synthesized).
 */
export const SERVER_INSTRUCTIONS = [
  'Este servidor expone un subconjunto de Swagger Petstore v3 agrupado en 2 módulos: pet (find_pets_by_status, get_pet_by_id, add_pet, delete_pet) y store (get_inventory).',
  'Busca primero con find_pets_by_status para obtener IDs reales antes de consultar o eliminar una mascota.',
  'get_inventory requiere la variable de entorno PETSTORE_API_KEY.',
  'Pide confirmación al usuario antes de ejecutar tools destructivas (delete_pet).',
].join('\n');
