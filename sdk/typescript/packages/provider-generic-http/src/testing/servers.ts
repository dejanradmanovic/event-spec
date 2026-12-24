import { createServer } from 'node:http';
import type { IncomingMessage, ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';

// RecordedRequest is one request a local test server received.
export interface RecordedRequest {
  method: string;
  path: string;
  query: string;
  headers: Record<string, string>;
  body: string;
}

export interface TestServer {
  url: string;
  requests: RecordedRequest[];
  close(): Promise<void>;
}

type Handler = (req: RecordedRequest, res: ServerResponse) => void;

// startServer starts a real HTTP server on a free local port that records every request
// and lets handler answer it.
export async function startServer(handler: Handler): Promise<TestServer> {
  const requests: RecordedRequest[] = [];
  const server = createServer((req: IncomingMessage, res: ServerResponse) => {
    const chunks: Buffer[] = [];
    req.on('data', (c: Buffer) => chunks.push(c));
    req.on('end', () => {
      const [path, query = ''] = (req.url ?? '/').split(/\?(.*)/s);
      const headers: Record<string, string> = {};
      for (const [k, v] of Object.entries(req.headers)) {
        headers[k] = Array.isArray(v) ? v.join(', ') : (v ?? '');
      }
      const rec = {
        method: req.method ?? '',
        path,
        query,
        headers,
        body: Buffer.concat(chunks).toString('utf8'),
      };
      requests.push(rec);
      handler(rec, res);
    });
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const { port } = server.address() as AddressInfo;
  return {
    url: `http://127.0.0.1:${port}`,
    requests,
    close: () =>
      new Promise((resolve) => {
        server.closeAllConnections();
        server.close(() => resolve());
      }),
  };
}

// recorder answers with the queued statuses, then 200.
export function recorder(...replies: number[]): Promise<TestServer> {
  return startServer((_req, res) => {
    const status = replies.shift() ?? 200;
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    res.writeHead(status).end();
  });
}

export interface TokenServerOptions {
  expiresIn?: number;
  rotate?: boolean;
  replies?: number[];
}

// tokenServer is a local OAuth 2.0 token endpoint issuing tok-1, tok-2, …
export async function tokenServer(opts: TokenServerOptions = {}): Promise<TestServer> {
  let issued = 0;
  const replies = [...(opts.replies ?? [])];
  return startServer((_req, res) => {
    const status = replies.shift();
    if (status !== undefined) {
      res
        .writeHead(status, { 'Content-Type': 'application/json' })
        .end('{"error":"invalid_grant","error_description":"try again"}');
      return;
    }
    issued++;
    const body: Record<string, unknown> = { access_token: `tok-${issued}`, token_type: 'bearer' };
    if (opts.expiresIn) body.expires_in = opts.expiresIn;
    if (opts.rotate) body.refresh_token = `rt-${issued}`;
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(body));
  });
}
