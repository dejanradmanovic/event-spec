import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { GenericHttpProvider } from './provider';
import type { GenericHttpConfig } from './config';
import { refreshTime, TokenCache } from './tokens';
import { recorder, startServer, tokenServer } from './testing/servers';
import type { TestServer } from './testing/servers';

const ts = new Date('2026-01-01T12:00:00.123Z');
const servers: TestServer[] = [];
const providers: GenericHttpProvider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => {})));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

async function serve(s: Promise<TestServer>): Promise<TestServer> {
  const server = await s;
  servers.push(server);
  return server;
}

function provider(config: GenericHttpConfig): GenericHttpProvider {
  const p = new GenericHttpProvider({
    flushIntervalMs: 0,
    retryConfig: { initialBackoffMs: 1, maxBackoffMs: 1 },
    ...config,
  });
  providers.push(p);
  return p;
}

function track(name: string): TrackMessage {
  return {
    messageId: `m-${name}`,
    timestamp: ts,
    eventName: name,
    properties: {},
    userId: 'u1',
    anonymousId: '',
    context: {},
  };
}

const auths = (s: TestServer) => s.requests.map((r) => r.headers.authorization ?? '');

describe('configuration', () => {
  const auth = { tokenUrl: 'https://auth.example.com/token', clientId: 'id' };
  const cases: [string, Partial<GenericHttpConfig>, string][] = [
    ['no baseUrl', { baseUrl: '' }, 'baseUrl is required'],
    ['relative baseUrl', { baseUrl: 'collector/api' }, 'baseUrl: want an absolute'],
    ['ftp baseUrl', { baseUrl: 'ftp://example.com' }, 'baseUrl: want an absolute'],
    ['bad endpoint', { endpoints: { track: 'ftp://x/y' } }, 'endpoints.track'],
    ['bad absolute endpoint', { endpoints: { page: 'https://' } }, 'endpoints.page'],
    ['method', { method: 'PATCH' as 'POST' }, 'method: want POST or PUT'],
    ['header name', { headers: { 'X Bad': '1' } }, 'not a valid header name'],
    ['header value', { headers: { 'X-A': 'a\r\nb' } }, 'line break'],
    ['content-type header', { headers: { 'content-type': 'text/plain' } }, 'Content-Type'],
    [
      'authorization with apiKey',
      { apiKey: 'k', headers: { Authorization: 'Basic x' } },
      "Authorization can't be set",
    ],
    ['apiKey with auth', { apiKey: 'k', auth }, 'only one of'],
    [
      'auth with tokenSource',
      { auth, tokenSource: async () => ({ accessToken: 'x' }) },
      'only one of',
    ],
    ['no tokenUrl', { auth: { ...auth, tokenUrl: '' } }, 'auth.tokenUrl is required'],
    ['no clientId', { auth: { ...auth, clientId: '' } }, 'auth.clientId is required'],
    ['grant', { auth: { ...auth, grantType: 'password' as 'refresh_token' } }, 'auth.grantType'],
    ['clientAuth', { auth: { ...auth, clientAuth: 'jwt' as 'post' } }, 'auth.clientAuth'],
    [
      'refresh grant without token',
      { auth: { ...auth, grantType: 'refresh_token' } },
      'refreshToken is required',
    ],
  ];
  it.each(cases)('rejects %s', (_name, edit, want) => {
    expect(() => provider({ baseUrl: 'https://collector.example.com', ...edit })).toThrow(want);
  });
});

describe('requests', () => {
  it('resolves endpoints: defaults, paths under the base path, queries and absolute URLs', async () => {
    const rec = await serve(recorder());
    const other = await serve(recorder());
    const p = provider({
      baseUrl: `${rec.url}/api?tenant=acme`,
      endpoints: { track: '/v1/track/custom', identify: 'people?v=2', alias: `${other.url}/merge` },
    });
    await p.track(track('A'));
    await p.identify({
      messageId: '',
      timestamp: ts,
      userId: 'u1',
      anonymousId: '',
      traits: {},
      context: {},
    });
    await p.group({
      messageId: '',
      timestamp: ts,
      userId: 'u1',
      anonymousId: '',
      groupId: 'g1',
      traits: {},
      context: {},
    });
    await p.page({
      messageId: '',
      timestamp: ts,
      userId: 'u1',
      anonymousId: '',
      name: 'Home',
      properties: {},
      context: {},
    });
    await p.alias({ messageId: '', timestamp: ts, userId: 'u2', previousId: 'u1', context: {} });
    await p.flush();
    expect(rec.requests.map((r) => `${r.path}?${r.query}`)).toEqual([
      '/api/v1/track/custom?tenant=acme',
      '/api/people?tenant=acme&v=2',
      '/api/group?tenant=acme',
      '/api/page?tenant=acme',
    ]);
    expect(other.requests.map((r) => r.path)).toEqual(['/merge']);
  });

  it('sends one request per operation, each holding only its own events', async () => {
    const rec = await serve(recorder());
    const p = provider({ baseUrl: rec.url, batchSize: 10 });
    const identify = { messageId: '', timestamp: ts, anonymousId: '', traits: {}, context: {} };
    await p.identify({ ...identify, userId: 'u1' });
    for (const n of ['A', 'B', 'C']) await p.track(track(n));
    await p.identify({ ...identify, userId: 'u2' });
    await p.flush();
    const summary = rec.requests.map((r) => {
      const batch = (JSON.parse(r.body) as { batch: { type: string }[] }).batch;
      for (const ev of batch) expect(`/${ev.type}`).toBe(r.path);
      return `${r.path}:${batch.length}`;
    });
    expect(summary).toEqual(['/track:3', '/identify:2']);
  });

  it('sends bare event objects in single-event mode', async () => {
    const rec = await serve(recorder());
    const p = provider({ baseUrl: rec.url, singleEvent: true });
    await p.track(track('A'));
    await p.track(track('B'));
    await p.flush();
    const bodies = rec.requests.map((r) => JSON.parse(r.body) as Record<string, unknown>);
    expect(bodies.map((b) => [b.type, b.event_name, b.batch])).toEqual([
      ['track', 'A', undefined],
      ['track', 'B', undefined],
    ]);
  });

  it('uses the method, the headers and the API key as given', async () => {
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      method: 'PUT',
      apiKey: 's3cret',
      headers: { 'X-Tenant': 'acme' },
    });
    await p.track(track('A'));
    await p.flush();
    const r = rec.requests[0];
    expect(r.method).toBe('PUT');
    expect([r.headers.authorization, r.headers['x-tenant'], r.headers['content-type']]).toEqual([
      's3cret',
      'acme',
      'application/json',
    ]);
  });

  it('retries 429 and 5xx with the same body', async () => {
    const rec = await serve(recorder(503, 429));
    const p = provider({ baseUrl: rec.url });
    await p.track(track('A'));
    await p.flush();
    expect(rec.requests).toHaveLength(3);
    expect(new Set(rec.requests.map((r) => r.body)).size).toBe(1);
  });

  it.each([400, 302])('fails on %i without retry or redirect', async (status) => {
    const rec = await serve(recorder(status));
    const p = provider({ baseUrl: rec.url });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow(`HTTP ${status}`);
    expect(rec.requests).toHaveLength(1);
  });

  it('flushes on shutdown', async () => {
    const rec = await serve(recorder());
    const p = provider({ baseUrl: rec.url });
    await p.track(track('A'));
    await p.shutdown();
    expect(rec.requests).toHaveLength(1);
  });

  it('routes the endpoints and the token endpoint through a reverse proxy', async () => {
    const proxy = await serve(
      startServer((req, res) => {
        if (req.path.endsWith('/oauth/token')) {
          res.writeHead(200, { 'Content-Type': 'application/json' }).end('{"access_token":"t"}');
        } else res.writeHead(200).end();
      }),
    );
    const p = provider({
      baseUrl: 'https://collector.invalid/api',
      proxyMode: 'reverse_proxy',
      proxyUrl: `${proxy.url}/relay`,
      auth: { tokenUrl: 'https://auth.invalid/oauth/token', clientId: 'id' },
    });
    await p.track(track('A'));
    await p.flush();
    expect(proxy.requests.map((r) => r.path)).toEqual(['/relay/oauth/token', '/relay/api/track']);
  });
});

describe('OAuth 2.0', () => {
  it('caches a client credentials token and sends Basic credentials, form-encoded first', async () => {
    const tok = await serve(tokenServer({ expiresIn: 3600 }));
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      auth: {
        tokenUrl: tok.url,
        clientId: 'my id',
        clientSecret: 'sec&ret',
        scopes: ['events:write', 'events:read'],
        params: { audience: 'collector' },
      },
    });
    for (const n of ['A', 'B']) {
      await p.track(track(n));
      await p.flush();
    }
    expect(tok.requests).toHaveLength(1);
    const form = new URLSearchParams(tok.requests[0].body);
    expect([
      form.get('grant_type'),
      form.get('scope'),
      form.get('audience'),
      form.has('client_secret'),
    ]).toEqual(['client_credentials', 'events:write events:read', 'collector', false]);
    expect(atob(tok.requests[0].headers.authorization.replace('Basic ', ''))).toBe(
      'my+id:sec%26ret',
    );
    expect(auths(rec)).toEqual(['Bearer tok-1', 'Bearer tok-1']);
  });

  it('sends the credentials as form fields with clientAuth post', async () => {
    const tok = await serve(tokenServer({ expiresIn: 3600 }));
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      auth: { tokenUrl: tok.url, clientId: 'id', clientSecret: 'secret', clientAuth: 'post' },
    });
    await p.track(track('A'));
    await p.flush();
    const form = new URLSearchParams(tok.requests[0].body);
    expect([
      form.get('client_id'),
      form.get('client_secret'),
      tok.requests[0].headers.authorization,
    ]).toEqual(['id', 'secret', undefined]);
  });

  it('refreshes and resends once on 401, and drops a token rejected twice', async () => {
    const tok = await serve(tokenServer());
    const rec = await serve(recorder(401, 401, 401));
    const p = provider({
      baseUrl: rec.url,
      auth: { tokenUrl: tok.url, clientId: 'id', clientSecret: 's' },
    });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow('HTTP 401');
    expect(auths(rec)).toEqual(['Bearer tok-1', 'Bearer tok-2']);
    await p.track(track('B'));
    await p.flush();
    expect(auths(rec)).toEqual(['Bearer tok-1', 'Bearer tok-2', 'Bearer tok-3', 'Bearer tok-4']);
  });

  it('refreshes a token shortly before it expires', async () => {
    const tok = await serve(tokenServer({ expiresIn: 1 }));
    const rec = await serve(recorder());
    const p = provider({ baseUrl: rec.url, auth: { tokenUrl: tok.url, clientId: 'id' } });
    await p.track(track('A'));
    await p.flush();
    await new Promise((r) => setTimeout(r, 950));
    await p.track(track('B'));
    await p.flush();
    expect(auths(rec)).toEqual(['Bearer tok-1', 'Bearer tok-2']);
    expect(new URLSearchParams(tok.requests[0].body).get('client_id')).toBe('id');
  });

  it('uses a rotated refresh token from then on and reports it', async () => {
    const tok = await serve(tokenServer({ rotate: true }));
    const rec = await serve(recorder(401));
    const stored: string[] = [];
    const p = provider({
      baseUrl: rec.url,
      auth: {
        tokenUrl: tok.url,
        grantType: 'refresh_token',
        clientId: 'id',
        refreshToken: 'rt-0',
        onRefreshToken: (rt) => stored.push(rt),
      },
    });
    await p.track(track('A'));
    await p.flush();
    expect(tok.requests.map((r) => new URLSearchParams(r.body).get('refresh_token'))).toEqual([
      'rt-0',
      'rt-1',
    ]);
    expect(stored).toEqual(['rt-1', 'rt-2']);
  });

  it('retries a 5xx from the token endpoint', async () => {
    const tok = await serve(tokenServer({ expiresIn: 3600, replies: [503] }));
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      auth: { tokenUrl: tok.url, clientId: 'id', clientSecret: 's' },
    });
    await p.track(track('A'));
    await p.flush();
    expect(tok.requests).toHaveLength(2);
    expect(rec.requests).toHaveLength(1);
  });

  it('fails the request on a 4xx from the token endpoint, without the secret', async () => {
    const tok = await serve(tokenServer({ replies: [400] }));
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      auth: { tokenUrl: tok.url, clientId: 'id', clientSecret: 'very-secret' },
    });
    await p.track(track('A'));
    const err = await p.flush().catch((e: Error) => e);
    expect(String(err)).toContain('invalid_grant');
    expect(String(err)).not.toContain('very-secret');
    expect(rec.requests).toHaveLength(0);
  });
});

describe('token source', () => {
  it('is cached and called again after a 401', async () => {
    const rec = await serve(recorder(401));
    let calls = 0;
    const p = provider({
      baseUrl: rec.url,
      tokenSource: async () => ({
        accessToken: `src-${++calls}`,
        expiresAt: new Date(Date.now() + 3_600_000),
      }),
    });
    for (const n of ['A', 'B']) {
      await p.track(track(n));
      await p.flush();
    }
    expect(auths(rec)).toEqual(['Bearer src-1', 'Bearer src-2', 'Bearer src-2']);
  });

  it("fails the request with the source's error", async () => {
    const rec = await serve(recorder());
    const p = provider({
      baseUrl: rec.url,
      tokenSource: async () => {
        throw new Error('vault down');
      },
    });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow('vault down');
  });
});

describe('token cache', () => {
  it('runs one fetch at a time', async () => {
    let calls = 0;
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const cache = new TokenCache(async () => {
      calls++;
      await gate;
      return { accessToken: 't' };
    });
    const waiting = Array.from({ length: 20 }, () => cache.get());
    release();
    expect(await Promise.all(waiting)).toEqual(Array(20).fill('t'));
    expect(calls).toBe(1);

    cache.invalidate('t');
    await cache.get();
    cache.invalidate('t-stale');
    await cache.get();
    expect(calls).toBe(2);
  });

  it('refreshes 60 seconds early, or a tenth of the lifetime when that is shorter', () => {
    const start = Date.UTC(2026, 0, 1);
    expect(refreshTime(start, new Date(start + 3_600_000))).toBe(start + 3_600_000 - 60_000);
    expect(refreshTime(start, new Date(start + 300_000))).toBe(start + 300_000 - 30_000);
    expect(refreshTime(start, undefined)).toBeUndefined();
  });
});

describe('secrets', () => {
  const secrets = [
    'key-secret',
    'url-secret',
    'query-secret',
    'endpoint-secret',
    'header-secret',
    'client-secret',
    'refresh-secret',
  ];

  it('are redacted from the provider’s string forms', () => {
    const p = provider({
      baseUrl: 'https://user:url-secret@collector.example.com/api?token=query-secret',
      endpoints: { track: '/t?sig=endpoint-secret' },
      headers: { 'X-Api-Token': 'header-secret' },
      auth: {
        tokenUrl: 'https://auth.example.com/token',
        clientId: 'id',
        clientSecret: 'client-secret',
        refreshToken: 'refresh-secret',
      },
    });
    const forms = [String(p), JSON.stringify(p), inspect(p), JSON.stringify({ p })].join('\n');
    for (const s of secrets) expect(forms).not.toContain(s);
  });

  it('are kept out of errors', async () => {
    const rec = await serve(recorder(400));
    const host = new URL(rec.url).host;
    const p = provider({
      baseUrl: `http://user:url-secret@${host}/api?token=query-secret`,
      apiKey: 'key-secret',
    });
    await p.track(track('A'));
    const err = String(await p.flush().catch((e: Error) => e));
    for (const s of secrets) expect(err).not.toContain(s);
    expect(() => provider({ baseUrl: 'gopher://user:url-secret@x' })).toThrow(/^(?!.*url-secret)/s);
  });
});

describe('metadata', () => {
  it('supports every operation', () => {
    const p = provider({ baseUrl: 'https://collector.example.com' });
    expect(p.metadata()).toMatchObject({
      name: 'generic-http',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    });
  });
});
