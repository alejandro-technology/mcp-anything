import { randomUUID } from 'node:crypto';
import { createServer as createHttpServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import type { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import { StreamableHTTPServerTransport } from '@modelcontextprotocol/sdk/server/streamableHttp.js';
import { isInitializeRequest } from '@modelcontextprotocol/sdk/types.js';

export interface HttpTransportOptions {
  readonly host: string;
  readonly port: number;
  readonly path?: string;
}

export interface RunningHttpServer {
  readonly server: Server;
  readonly url: string;
  close(): Promise<void>;
}

const MAX_BODY_BYTES = 1024 * 1024; // 1 MiB
const MAX_SESSIONS = 1000;
const SESSION_IDLE_MS = 30 * 60_000;

interface SessionEntry {
  readonly transport: StreamableHTTPServerTransport;
  open: number;
  lastActive: number;
}

function sendJsonError(res: ServerResponse, status: number, code: number, message: string): void {
  if (res.headersSent) return;
  const payload = JSON.stringify({ jsonrpc: '2.0', error: { code, message }, id: null });
  res.writeHead(status, { 'Content-Type': 'application/json' });
  res.end(payload);
}

async function readJsonBody(req: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = [];
  let total = 0;
  for await (const chunk of req) {
    const buf = typeof chunk === 'string' ? Buffer.from(chunk) : (chunk as Buffer);
    total += buf.byteLength;
    if (total > MAX_BODY_BYTES) {
      throw new Error('Request body exceeds limit');
    }
    chunks.push(buf);
  }
  const raw = Buffer.concat(chunks).toString('utf8').trim();
  if (raw.length === 0) return undefined;
  return JSON.parse(raw);
}

/**
 * Adaptador Streamable HTTP sobre node:http nativo (sin Express).
 * Soporta POST/GET/DELETE en `/mcp` con gestión stateful de sesiones.
 */
export async function startHttpServer(
  createMcp: () => McpServer,
  options: HttpTransportOptions,
): Promise<RunningHttpServer> {
  const endpointPath = options.path ?? '/mcp';
  const sessions = new Map<string, SessionEntry>();

  const reaper = setInterval(() => {
    const cutoff = Date.now() - SESSION_IDLE_MS;
    for (const entry of sessions.values()) {
      if (entry.open === 0 && entry.lastActive < cutoff) {
        void entry.transport.close().catch(() => {});
      }
    }
  }, 60_000);
  reaper.unref();

  const handleMcpRequest = async (req: IncomingMessage, res: ServerResponse): Promise<void> => {
    const method = req.method ?? 'GET';
    if (method !== 'POST' && method !== 'GET' && method !== 'DELETE') {
      res.writeHead(405, { Allow: 'GET, POST, DELETE' });
      res.end();
      return;
    }

    let parsedBody: unknown;
    if (method === 'POST') {
      try {
        parsedBody = await readJsonBody(req);
      } catch (err) {
        const message = err instanceof Error ? err.message : 'Invalid JSON';
        sendJsonError(res, 400, -32700, `Parse error: ${message}`);
        return;
      }
    }

    const headerVal = req.headers['mcp-session-id'];
    const sessionId = Array.isArray(headerVal) ? headerVal[0] : headerVal;
    const existing = sessionId ? sessions.get(sessionId) : undefined;

    if (existing) {
      existing.open += 1;
      res.on('close', () => {
        existing.open = Math.max(0, existing.open - 1);
        existing.lastActive = Date.now();
      });
      await existing.transport.handleRequest(req, res, parsedBody);
      return;
    }

    if (!sessionId && method === 'POST' && isInitializeRequest(parsedBody)) {
      if (sessions.size >= MAX_SESSIONS) {
        sendJsonError(res, 503, -32000, 'Too many open sessions');
        return;
      }

      const transport = new StreamableHTTPServerTransport({
        sessionIdGenerator: () => randomUUID(),
        onsessioninitialized: (id) => {
          sessions.set(id, { transport, open: 0, lastActive: Date.now() });
        },
      });

      transport.onclose = () => {
        if (transport.sessionId) {
          sessions.delete(transport.sessionId);
        }
      };

      const mcpServer = createMcp();
      await mcpServer.connect(transport);
      await transport.handleRequest(req, res, parsedBody);
      return;
    }

    if (sessionId) {
      sendJsonError(res, 404, -32001, 'Session not found');
      return;
    }

    sendJsonError(res, 400, -32000, 'Bad Request: Mcp-Session-Id header required');
  };

  const httpServer = createHttpServer((req, res) => {
    const reqUrl = new URL(req.url ?? '/', `http://${req.headers.host ?? 'localhost'}`);

    if (reqUrl.pathname === '/health' && req.method === 'GET') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ status: 'ok' }));
      return;
    }

    if (reqUrl.pathname !== endpointPath) {
      res.writeHead(404, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ error: 'Not Found' }));
      return;
    }

    void handleMcpRequest(req, res).catch((err) => {
      const message = err instanceof Error ? err.message : 'Internal server error';
      sendJsonError(res, 500, -32603, message);
    });
  });

  await new Promise<void>((resolve, reject) => {
    httpServer.once('error', reject);
    httpServer.listen(options.port, options.host, () => {
      httpServer.off('error', reject);
      resolve();
    });
  });

  const addr = httpServer.address() as AddressInfo;
  const hostDisplay = addr.address.includes(':') ? `[${addr.address}]` : addr.address;
  const url = `http://${hostDisplay}:${addr.port}${endpointPath}`;

  // Log en stderr (nunca stdout) para anunciar puerto cuando MCP_PORT=0.
  process.stderr.write(`MCP Streamable HTTP listening on ${url}\n`);

  return {
    server: httpServer,
    url,
    async close(): Promise<void> {
      clearInterval(reaper);
      await Promise.allSettled([...sessions.values()].map((entry) => entry.transport.close()));
      sessions.clear();
      await new Promise<void>((resolve, reject) => {
        httpServer.close((err) => (err ? reject(err) : resolve()));
      });
    },
  };
}
