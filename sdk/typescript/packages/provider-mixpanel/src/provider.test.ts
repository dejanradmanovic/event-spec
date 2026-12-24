import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import { ErrUnsupportedOperation } from '@dejanradmanovic/event-spec-api';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { MixpanelProvider } from './provider';
import type { MixpanelConfig } from './config';
import { EU_HOST, US_HOST } from './config';
import { startServer } from './testing/servers';
import type { RecordedRequest, TestServer } from './testing/servers';

const TOKEN = 'token-secret-1';

// A reply is a status, or a status with a body; anything else answers as Mixpanel does on
// success.
type Reply = number | { status?: number; body: string };

const servers: TestServer[] = [];
const providers: MixpanelProvider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => undefined)));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

async function mixpanel(...replies: Reply[]): Promise<TestServer> {
  const s = await startServer((req, res) => {
    const r = replies.shift() ?? 200;
    const reply = typeof r === 'number' ? { status: r } : r;
    const status = reply.status ?? 200;
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    if ('body' in reply) {
      res.writeHead(status).end(reply.body);
    } else if (status !== 200) {
      res.writeHead(status).end();
    } else if (req.path.endsWith('/import')) {
      const n = (JSON.parse(req.body) as unknown[]).length;
      res.writeHead(200).end(JSON.stringify({ code: 200, num_records_imported: n }));
    } else {
      res.writeHead(200).end('{"status":1,"error":null}');
    }
  });
  servers.push(s);
  return s;
}

function provider(config: Partial<MixpanelConfig>): MixpanelProvider {
  const p = new MixpanelProvider({
    apiKey: TOKEN,
    flushIntervalMs: 0,
    retryConfig: { initialBackoffMs: 1, maxBackoffMs: 1, jitter: false },
    ...config,
  });
  providers.push(p);
  return p;
}

function track(name: string): TrackMessage {
  return {
    messageId: `m-${name}`,
    timestamp: new Date(),
    eventName: name,
    userId: 'u1',
    anonymousId: '',
    properties: {},
    context: {},
  };
}

const base = { messageId: 'm-1', timestamp: new Date() };
const identify = { ...base, userId: 'u1', anonymousId: '', traits: {}, context: {} };

// payload returns a request's JSON: the body, or for the track API the form's data field.
function payload(r: RecordedRequest): string {
  return r.headers['content-type'] === 'application/x-www-form-urlencoded'
    ? new URLSearchParams(r.body).get('data')!
    : r.body;
}

function events(r: RecordedRequest): Record<string, unknown>[] {
  return JSON.parse(payload(r)) as Record<string, unknown>[];
}

describe('configuration', () => {
  it.each([
    [{ apiKey: '' }, 'apiKey is required'],
    [{ host: 'api.mixpanel.com' }, 'host: want an http or https URL'],
    [{ host: 'https://mp.example?x=1' }, 'host: want a URL without a query'],
    [{ host: 'https://u:p@mp.example' }, "credentials don't go in the host"],
    [{ serviceAccount: { username: '', secret: 's', projectId: '1' } }, 'the username is required'],
    [{ serviceAccount: { username: 'u', secret: '', projectId: '1' } }, 'the secret is required'],
    [
      { serviceAccount: { username: 'u', secret: 's', projectId: '' } },
      'the project ID is required',
    ],
    [{ api: 'batch' as 'track' }, 'api: want track or import, got "batch"'],
    [
      { api: 'track', serviceAccount: { username: 'u', secret: 's', projectId: '1' } },
      'service account: it authenticates /import; set api to import',
    ],
  ] as [Partial<MixpanelConfig>, string][])('rejects %j', (edit, want) => {
    let err: Error | undefined;
    try {
      new MixpanelProvider({ apiKey: TOKEN, host: US_HOST, ...edit });
    } catch (e) {
      err = e as Error;
    }
    expect(err?.message).toContain(want);
    expect(err?.message).not.toContain('u:p');
  });

  it('reports its capabilities', () => {
    expect(provider({}).metadata()).toMatchObject({
      name: 'mixpanel',
      capabilities: { track: true, identify: true, group: true, page: false, alias: false },
    });
  });

  it('redacts the secrets from its string forms', () => {
    const p = provider({
      serviceAccount: { username: 'sa', secret: 'sa-secret-1', projectId: '1' },
      proxyUrl: 'https://user:proxy-pass@proxy.example',
      proxyMode: 'reverse_proxy',
    });
    for (const s of [String(p), JSON.stringify(p), inspect(p), `${p}`]) {
      for (const secret of [TOKEN, 'sa-secret-1', 'proxy-pass']) expect(s).not.toContain(secret);
      expect(s).toContain('MixpanelProvider{');
    }
  });
});

describe('sending', () => {
  it('rejects page and alias, and sends nothing', async () => {
    const s = await mixpanel();
    const p = provider({ host: s.url });
    await expect(
      p.page({ ...base, userId: 'u1', anonymousId: '', name: 'Home', properties: {}, context: {} }),
    ).rejects.toBe(ErrUnsupportedOperation);
    await expect(p.alias({ ...base, userId: 'u1', previousId: 'a', context: {} })).rejects.toBe(
      ErrUnsupportedOperation,
    );
    await p.flush();
    expect(s.requests).toHaveLength(0);
  });

  it('rejects a call Mixpanel would reject', async () => {
    const p = provider({});
    await expect(p.identify({ ...identify, userId: '', anonymousId: 'a' })).rejects.toThrow(
      'identify needs a user ID',
    );
    await expect(p.group({ ...identify, groupId: '' })).rejects.toThrow('group needs a group ID');
  });

  it('sends through a reverse proxy', async () => {
    const s = await mixpanel();
    const p = provider({ host: EU_HOST, proxyUrl: `${s.url}/mp`, proxyMode: 'reverse_proxy' });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests.map((r) => `${r.path}?${r.query}`)).toEqual(['/mp/track?ip=1&verbose=1']);
  });

  it('sends every request to a custom proxy', async () => {
    const s = await mixpanel();
    const p = provider({ host: US_HOST, proxyUrl: `${s.url}/collect`, proxyMode: 'custom' });
    await p.track(track('A'));
    await p.identify(identify);
    await p.flush();
    expect(s.requests.map((r) => r.path)).toEqual(['/collect', '/collect']);
  });

  it("caps batches at Mixpanel's limit", async () => {
    const s = await mixpanel();
    const p = provider({ host: s.url, batchSize: 5000, maxQueueSize: 10_000 });
    for (let i = 0; i < 2001; i++) await p.track(track(String(i)));
    await p.flush();
    expect(s.requests.map((r) => events(r).length)).toEqual([2000, 1]);
  });

  it('retries rate limits and server errors with the same body', async () => {
    const s = await mixpanel(429, 503);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests).toHaveLength(3);
    expect(new Set(s.requests.map((r) => r.body)).size).toBe(1);
  });

  it.each([
    [401, 'HTTP 401: Mixpanel rejected the credentials'],
    [403, "HTTP 403: Mixpanel refused the request; check that host is the project's region"],
    [413, 'HTTP 413: the request is too large; lower batchSize'],
    [302, 'HTTP 302: redirects are not followed'],
    [400, 'HTTP 400'],
  ])('fails a %i without a retry', async (status, want) => {
    const s = await mixpanel(status);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    const err = await p.flush().then(
      () => undefined,
      (e: Error) => e,
    );
    expect(err?.message).toContain(want);
    expect(err?.message).not.toContain(TOKEN);
    expect(s.requests).toHaveLength(1);
  });

  it('reports the events Mixpanel rejected', async () => {
    const s = await mixpanel({
      status: 400,
      body: JSON.stringify({
        code: 400,
        error: 'some data points in the request failed validation',
        failed_records: [
          {
            index: 0,
            $insert_id: 'm-A',
            field: 'properties.time',
            message: "'properties.time' is invalid",
          },
          {
            index: 2,
            $insert_id: 'm-C',
            field: 'properties.time',
            message: "'properties.time' is invalid",
          },
        ],
        num_records_imported: 1,
        status: 'Bad Request',
      }),
    });
    const p = provider({ host: s.url, api: 'import' });
    for (const n of ['A', 'B', 'C']) await p.track(track(n));
    await expect(p.flush()).rejects.toThrow(
      "mixpanel: Mixpanel rejected 2 of 3 events: properties.time: 'properties.time' is invalid",
    );
    expect(s.requests).toHaveLength(1);
  });

  it.each([
    [
      '{"status":0,"error":"$set must be an object"}',
      'Mixpanel rejected the updates: $set must be an object',
    ],
    ['0', 'unexpected response'],
    ['<html>', 'unexpected response'],
  ])('reports a rejected profile update: %s', async (body, want) => {
    const s = await mixpanel({ body });
    const p = provider({ host: s.url });
    await p.identify(identify);
    await expect(p.flush()).rejects.toThrow(`user profiles to ${s.url}: ${want}`);
  });

  it('reports a rejected group update', async () => {
    const s = await mixpanel({ body: '{"status":0,"error":"bad"}' });
    const p = provider({ host: s.url });
    await p.group({ ...identify, userId: '', groupId: 'g1' });
    await expect(p.flush()).rejects.toThrow(
      `group profiles to ${s.url}: Mixpanel rejected the updates: bad`,
    );
  });

  it('sends every request and joins the errors', async () => {
    const s = await mixpanel(401, { body: '{"status":0,"error":"bad"}' });
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await p.group({ ...identify, userId: '', groupId: 'g1' });
    await p.identify(identify);
    const err = (await p.flush().catch((e: Error) => e)) as Error;
    expect(err.message).toContain('mixpanel: 2 requests failed');
    expect(err.message).toContain('HTTP 401');
    expect(err.message).toContain('rejected the updates: bad');
    expect(s.requests).toHaveLength(3);
  });

  it('flushes on the interval and on shutdown', async () => {
    const s = await mixpanel();
    const p = provider({ host: s.url, flushIntervalMs: 20 });
    await p.track(track('A'));
    for (let i = 0; i < 250 && s.requests.length === 0; i++) {
      await new Promise((r) => setTimeout(r, 20));
    }
    expect(s.requests).toHaveLength(1);
    await p.track(track('B'));
    await p.shutdown();
    expect(s.requests).toHaveLength(2);
  });
});

describe('the track API', () => {
  it('sends what a browser can send without a preflight', async () => {
    const s = await mixpanel();
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await p.identify(identify);
    await p.flush();
    expect(s.requests.map((r) => `${r.path}?${r.query}`)).toEqual([
      '/track?ip=1&verbose=1',
      '/engage?ip=1&verbose=1',
    ]);
    for (const r of s.requests) {
      expect(r.headers.authorization).toBeUndefined();
      expect(r.headers['content-type']).toBe('application/x-www-form-urlencoded');
    }
    const props = events(s.requests[0])[0].properties as Record<string, unknown>;
    expect(props.token).toBe(TOKEN);
    // /track places the event at the request's address.
    expect(props).not.toHaveProperty('ip');
  });

  it('reports the events Mixpanel rejected', async () => {
    const s = await mixpanel({ body: '{"status":0,"error":"event name is required"}' });
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow(
      `events to ${s.url}: Mixpanel rejected the events: event name is required`,
    );
  });

  it('gives way to the import API when a service account is set', async () => {
    const s = await mixpanel();
    const p = provider({
      host: s.url,
      serviceAccount: { username: 'sa', secret: 'sa-secret-1', projectId: '7' },
    });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests.map((r) => `${r.path}?${r.query}`)).toEqual([
      '/import?strict=1&project_id=7',
    ]);
  });
});
