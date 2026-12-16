import {
  ApiError,
  type HttpClientPort,
  type HttpRequest,
  type HttpResponse,
} from '@shared/domain/http-client.port.js';

export interface AuthSchemeConfig {
  readonly id: string;
  readonly type: 'bearer' | 'apiKey' | 'basic' | 'customHeader';
  readonly in?: 'header' | 'query';
  readonly paramName?: string;
  readonly scheme?: string;
  readonly envVar: string;
}

export interface FetchHttpClientOptions {
  readonly baseUrl: string;
  readonly timeoutMs: number;
  readonly authSchemes: readonly AuthSchemeConfig[];
  readonly authEnv: Readonly<Record<string, string | undefined>>;
}

/**
 * Implementación de HttpClientPort sobre fetch nativo de Node >= 20.
 * Aplica credenciales desde variables de entorno sin embeber secretos.
 */
export class FetchHttpClient implements HttpClientPort {
  private readonly baseUrl: string;
  private readonly timeoutMs: number;
  private readonly authById: ReadonlyMap<string, AuthSchemeConfig>;
  private readonly authEnv: Readonly<Record<string, string | undefined>>;

  constructor(options: FetchHttpClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/+$/, '');
    this.timeoutMs = options.timeoutMs;
    this.authById = new Map(options.authSchemes.map((s) => [s.id, s]));
    this.authEnv = options.authEnv;
  }

  async request<T = unknown>(req: HttpRequest): Promise<HttpResponse<T>> {
    const normalizedPath = req.path.startsWith('/') ? req.path : `/${req.path}`;
    const url = new URL(`${this.baseUrl}${normalizedPath}`);

    if (req.query) {
      for (const [key, value] of Object.entries(req.query)) {
        if (value === undefined || value === null) continue;
        if (Array.isArray(value)) {
          for (const item of value) {
            if (item === undefined || item === null) continue;
            url.searchParams.append(key, typeof item === 'object' ? JSON.stringify(item) : String(item));
          }
        } else if (typeof value === 'object') {
          for (const [nestedKey, nestedValue] of Object.entries(value as Record<string, unknown>)) {
            if (nestedValue === undefined || nestedValue === null) continue;
            if (Array.isArray(nestedValue)) {
              for (const item of nestedValue) {
                if (item === undefined || item === null) continue;
                url.searchParams.append(nestedKey, typeof item === 'object' ? JSON.stringify(item) : String(item));
              }
            } else {
              url.searchParams.set(
                nestedKey,
                typeof nestedValue === 'object' ? JSON.stringify(nestedValue) : String(nestedValue),
              );
            }
          }
        } else {
          url.searchParams.set(key, String(value));
        }
      }
    }

    const headers = new Headers();
    if (req.accept) {
      headers.set('Accept', req.accept);
    }
    if (req.headers) {
      for (const [key, value] of Object.entries(req.headers)) {
        if (value === undefined || value === null) continue;
        headers.set(key, typeof value === 'object' ? JSON.stringify(value) : String(value));
      }
    }

    this.applyAuth(req.auth ?? [], url, headers);

    let body: string | undefined;
    if (req.body !== undefined) {
      const contentType = req.contentType ?? 'application/json';
      if (contentType === 'application/json') {
        headers.set('Content-Type', 'application/json');
        body = JSON.stringify(req.body);
      } else if (contentType === 'application/x-www-form-urlencoded') {
        headers.set('Content-Type', 'application/x-www-form-urlencoded');
        const params = new URLSearchParams();
        if (typeof req.body === 'object' && req.body !== null) {
          for (const [k, v] of Object.entries(req.body as Record<string, unknown>)) {
            if (v !== undefined && v !== null) params.set(k, String(v));
          }
        }
        body = params.toString();
      } else {
        headers.set('Content-Type', contentType);
        body = typeof req.body === 'string' ? req.body : JSON.stringify(req.body);
      }
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), this.timeoutMs);

    let response: Response;
    try {
      response = await fetch(url, {
        method: req.method,
        headers,
        body,
        signal: controller.signal,
      });
    } catch (err) {
      if (err instanceof Error && err.name === 'AbortError') {
        throw new ApiError('timeout', `Timeout tras ${this.timeoutMs}ms llamando a ${req.method} ${normalizedPath}`);
      }
      const message = err instanceof Error ? err.message : String(err);
      throw new ApiError('network', `Error de red llamando a ${req.method} ${normalizedPath}: ${message}`);
    } finally {
      clearTimeout(timer);
    }

    const rawText = await response.text();
    const responseHeaders: Record<string, string> = {};
    response.headers.forEach((value, key) => {
      responseHeaders[key] = value;
    });

    if (!response.ok) {
      throw new ApiError(
        'http',
        `${req.method} ${normalizedPath} respondió ${response.status} ${response.statusText}`,
        response.status,
        rawText || undefined,
      );
    }

    let data: unknown = rawText;
    const respType = response.headers.get('content-type') ?? '';
    if (rawText.length === 0) {
      data = undefined;
    } else if (respType.includes('application/json') || respType.includes('+json')) {
      try {
        data = JSON.parse(rawText);
      } catch {
        data = rawText;
      }
    }

    return {
      status: response.status,
      headers: responseHeaders,
      data: data as T,
    };
  }

  private applyAuth(authIds: readonly string[], url: URL, headers: Headers): void {
    for (const id of authIds) {
      const scheme = this.authById.get(id);
      if (!scheme) continue;
      const secret = this.authEnv[scheme.envVar];
      if (!secret) continue;

      switch (scheme.type) {
        case 'bearer': {
          const headerName = scheme.paramName || 'Authorization';
          const prefix = scheme.scheme || 'Bearer';
          headers.set(headerName, `${prefix} ${secret}`);
          break;
        }
        case 'basic': {
          const headerName = scheme.paramName || 'Authorization';
          const encoded = secret.includes(':') ? Buffer.from(secret).toString('base64') : secret;
          headers.set(headerName, `Basic ${encoded}`);
          break;
        }
        case 'apiKey':
        case 'customHeader': {
          const paramName = scheme.paramName;
          if (!paramName) break;
          if (scheme.in === 'query') {
            url.searchParams.set(paramName, secret);
          } else {
            headers.set(paramName, scheme.scheme ? `${scheme.scheme} ${secret}` : secret);
          }
          break;
        }
      }
    }
  }
}
