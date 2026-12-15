/**
 * Puerto de salida HTTP compartido por todos los módulos.
 * Dominio puro: sin dependencias de fetch, node:http ni del SDK MCP.
 */

export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE' | 'HEAD' | 'OPTIONS';

export type BodyContentType = 'application/json' | 'multipart/form-data' | 'application/x-www-form-urlencoded';

/**
 * Valor permitido en parámetros de query: primitivos, arrays, objetos/records o unknown
 * (p. ej. esquemas `z.unknown()` o `z.record(z.string(), z.unknown())`).
 */
export type QueryValue = unknown;

export interface HttpRequest {
  readonly method: HttpMethod;
  /** Ruta ya interpolada y escapada (encodeURIComponent) relativa a API_BASE_URL. */
  readonly path: string;
  readonly query?: Readonly<Record<string, QueryValue>>;
  readonly headers?: Readonly<Record<string, unknown>>;
  readonly body?: unknown;
  readonly contentType?: BodyContentType;
  readonly accept?: string;
  /** Ids de AuthScheme (IR `authIds`) que deben aplicarse a la petición. */
  readonly auth?: readonly string[];
}

export interface HttpResponse<T = unknown> {
  readonly status: number;
  readonly headers: Readonly<Record<string, string>>;
  readonly data: T;
}

export type ApiErrorKind = 'http' | 'timeout' | 'network' | 'auth' | 'config';

/** Error normalizado y seguro para devolver al LLM (detalle acotado). */
export class ApiError extends Error {
  override readonly name = 'ApiError';

  constructor(
    readonly kind: ApiErrorKind,
    message: string,
    readonly status?: number,
    readonly detail?: string,
  ) {
    super(message);
  }
}

export interface HttpClientPort {
  request<T = unknown>(req: HttpRequest): Promise<HttpResponse<T>>;
}
