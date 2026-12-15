import type { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import type { CallToolResult } from '@modelcontextprotocol/sdk/types.js';
import type { McpToolModule, ToolOutput } from '../../../shared/domain/tool-module.port.js';
import type { PetUseCases } from '../application/pet.use-cases.js';
import {
  addPetSchema,
  deletePetSchema,
  findPetsByStatusSchema,
  getPetByIdSchema,
} from '../domain/pet.schemas.js';

function toCallToolResult(output: ToolOutput): CallToolResult {
  return {
    content: [{ type: 'text', text: output.text }],
    ...(output.isError ? { isError: true } : {}),
  };
}

export class PetMcpTools implements McpToolModule<McpServer> {
  readonly group = 'pet';
  readonly toolNames = ['find_pets_by_status', 'get_pet_by_id', 'add_pet', 'delete_pet'] as const;

  constructor(private readonly useCases: PetUseCases) {}

  register(server: McpServer): void {
    server.registerTool(
      'find_pets_by_status',
      {
        title: 'Finds Pets by status.',
        description:
          'GET /pet/findByStatus — Finds Pets by status. Multiple status values can be provided with comma separated strings.',
        inputSchema: findPetsByStatusSchema,
        annotations: {
          readOnlyHint: true,
          destructiveHint: false,
          idempotentHint: true,
          openWorldHint: true,
        },
      },
      async (args) => toCallToolResult(await this.useCases.findPetsByStatus(args)),
    );

    server.registerTool(
      'get_pet_by_id',
      {
        title: 'Find pet by ID.',
        description: 'GET /pet/{petId} — Returns a single pet.',
        inputSchema: getPetByIdSchema,
        annotations: {
          readOnlyHint: true,
          destructiveHint: false,
          idempotentHint: true,
          openWorldHint: true,
        },
      },
      async (args) => toCallToolResult(await this.useCases.getPetById(args)),
    );

    server.registerTool(
      'add_pet',
      {
        title: 'Add a new pet to the store.',
        description: 'POST /pet — Add a new pet to the store.',
        inputSchema: addPetSchema,
        annotations: {
          readOnlyHint: false,
          destructiveHint: false,
          idempotentHint: false,
          openWorldHint: true,
        },
      },
      async (args) => toCallToolResult(await this.useCases.addPet(args)),
    );

    server.registerTool(
      'delete_pet',
      {
        title: 'Deletes a pet.',
        description: 'DELETE /pet/{petId} — Delete a pet.',
        inputSchema: deletePetSchema,
        annotations: {
          readOnlyHint: false,
          destructiveHint: true,
          idempotentHint: true,
          openWorldHint: true,
        },
      },
      async (args) => toCallToolResult(await this.useCases.deletePet(args)),
    );
  }
}
