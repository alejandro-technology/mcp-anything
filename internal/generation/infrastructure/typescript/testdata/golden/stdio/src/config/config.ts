import { z } from 'zod';

const envSchema = z.object({
  API_BASE_URL: z.url().default('https://petstore3.swagger.io/api/v3'),
  API_TIMEOUT_MS: z.coerce.number().int().positive().default(30_000),
  // Credencial de autenticación inyectada por entorno (nunca embebida).
  PETSTORE_API_KEY: z.string().optional(),
});

export interface AppConfig {
  readonly apiBaseUrl: string;
  readonly apiTimeoutMs: number;
  readonly authEnv: Readonly<Record<string, string | undefined>>;
}

export function loadConfig(env: NodeJS.ProcessEnv = process.env): AppConfig {
  const parsed = envSchema.parse(env);
  return {
    apiBaseUrl: parsed.API_BASE_URL.replace(/\/+$/, ''),
    apiTimeoutMs: parsed.API_TIMEOUT_MS,
    authEnv: {
      PETSTORE_API_KEY: parsed.PETSTORE_API_KEY || undefined,
    },
  };
}
