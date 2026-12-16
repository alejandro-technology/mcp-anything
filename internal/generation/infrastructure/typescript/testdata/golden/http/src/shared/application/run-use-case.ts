import { ApiError } from '@shared/domain/http-client.port.js';
import type { ToolOutput } from '@shared/domain/tool-module.port.js';

/** Límite de caracteres devueltos al LLM por llamada (evita payloads excesivos). */
export const MAX_OUTPUT_CHARS = 25_000;

export function truncate(text: string, max: number = MAX_OUTPUT_CHARS): string {
  if (text.length <= max) return text;
  return `${text.slice(0, max)}\n… [truncado: ${text.length - max} caracteres omitidos]`;
}

export function formatData(data: unknown): string {
  if (data === undefined || data === null || data === '') return 'OK (sin contenido)';
  if (typeof data === 'string') return truncate(data);
  return truncate(JSON.stringify(data, null, 2));
}

/** Ejecuta una operación y normaliza su resultado/errores como ToolOutput. */
export async function runUseCase(operation: () => Promise<unknown>): Promise<ToolOutput> {
  try {
    return { isError: false, text: formatData(await operation()) };
  } catch (err) {
    if (err instanceof ApiError) {
      const status = err.status !== undefined ? ` (HTTP ${err.status})` : '';
      const detail = err.detail ? `\n${truncate(err.detail, 2_000)}` : '';
      return { isError: true, text: `Error ${err.kind}${status}: ${err.message}${detail}` };
    }
    const message = err instanceof Error ? err.message : String(err);
    return { isError: true, text: `Error inesperado: ${truncate(message, 2_000)}` };
  }
}
