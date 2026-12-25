import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { RudderStackProvider } from './provider';
import type { RudderStackConfig } from './config';
import { MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES } from './config';
import { startServer } from './testing/servers';
import type { RecordedRequest, TestServer } from './testing/servers';

const WRITE_KEY = 'write-key-secret-1';
const wireTime = new Date('2026-01-01T12:00:00.123Z');
// DATA_PLANE is a data plane URL for tests that send nothing to it.
const DATA_PLANE = 'https://example.dataplane.rudderstack.com';

const servers: TestServer[] = [];
const providers: RudderStackProvider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => undefined)));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

// rudderstack starts a local RudderStack stand-in that answers with the queued statuses,
// then with success.
async function rudderstack(...statuses: number[]): Promise<TestServer> {
  const s = await startServer((_req, res) => {
    const status = statuses.shift() ?? 200;
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    res.writeHead(status).end(status === 200 ? '{"success":true}' : '');
  });
  servers.push(s);
  return s;
}

function provider(config: Partial<RudderStackConfig>): RudderStackProvider {
  const p = new RudderStackProvider({
    apiKey: WRITE_KEY,
    dataPlaneUrl: DATA_PLANE,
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
    timestamp: wireTime,
    eventName: name,
    userId: 'u1',
    anonymousId: '',
    properties: {},
    context: {},
  };
}

// sized returns a track call whose message is exactly size bytes as JSON.
function sized(i: number, size: number): TrackMessage {
  const base =
    '{"type":"track","messageId":"m-00","channel":"server","originalTimestamp":"2026-01-01T12:00:00.123Z","sentAt":"2026-01-01T12:00:05.000Z","userId":"u1","event":"A","properties":{"s":""},"context":{}}'
      .length;
  return {
    ...track('A'),
    messageId: `m-${String(i).padStart(2, '0')}`,
    eventName: 'A',
    properties: { s: 'x'.repeat(size - base) },
  };
}

// 17 messages of 30,116 bytes, with the commas between them and the body around them,
// make exactly MAX_REQUEST_BYTES.
const FILL = 30_116;
const PER_REQUEST = 17;

function batchOf(r: RecordedRequest): Record<string, unknown>[] {
  return (JSON.parse(r.body) as { batch: Record<string, unknown>[] }).batch;
}

async function failure(p: RudderStackProvider): Promise<Error> {
  return (await p.flush().then(
    () => new Error('flush succeeded'),
    (e: Error) => e,
  )) as Error;
}

describe('configuration', () => {
  it.each([
    [{ apiKey: '' }, 'apiKey is required'],
    [{ dataPlaneUrl: '' }, 'dataPlaneUrl is required'],
    [{ dataPlaneUrl: ' ' }, 'dataPlaneUrl is required'],
    [
      { dataPlaneUrl: 'example.dataplane.rudderstack.com' },
      'dataPlaneUrl: want an http or https URL',
    ],
    [{ dataPlaneUrl: 'https://rs.example?x=1' }, 'dataPlaneUrl: want a URL without a query'],
    [{ dataPlaneUrl: 'https://u:p@rs.example' }, "credentials don't go in the URL"],
  ] as [Partial<RudderStackConfig>, string][])('rejects %j', (edit, want) => {
    let err: Error | undefined;
    try {
      new RudderStackProvider({ apiKey: WRITE_KEY, dataPlaneUrl: DATA_PLANE, ...edit });
    } catch (e) {
      err = e as Error;
    }
    expect(err?.message).toContain(want);
    expect(err?.message).not.toContain('u:p');
  });

  it('reports its capabilities', () => {
    expect(provider({}).metadata()).toMatchObject({
      name: 'rudderstack',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    });
  });

  it('redacts the secrets from its string forms', () => {
    const p = provider({
      proxyUrl: 'https://user:proxy-pass@proxy.example',
      proxyMode: 'reverse_proxy',
    });
    for (const s of [String(p), JSON.stringify(p), inspect(p), `${p}`]) {
      for (const secret of [WRITE_KEY, 'proxy-pass']) expect(s).not.toContain(secret);
      expect(s).toContain('RudderStackProvider{');
    }
  });
});

describe('sending', () => {
  it('authenticates with the write key as the Basic username', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests[0].path).toBe('/v1/batch');
    expect(s.requests[0].headers.authorization).toBe(`Basic ${btoa(`${WRITE_KEY}:`)}`);
    expect(s.requests[0].headers['content-type']).toBe('application/json');
  });

  it.each([
    [
      'track',
      (p: RudderStackProvider) => p.track({ ...track('A'), userId: '' }),
      'neither a user ID',
    ],
    [
      'identify',
      (p: RudderStackProvider) =>
        p.identify({ ...track('A'), userId: '', anonymousId: '', traits: {} }),
      'neither a user ID',
    ],
    [
      'page',
      (p: RudderStackProvider) => p.page({ ...track('A'), userId: '', name: 'Home' }),
      'neither a user ID',
    ],
    [
      'group',
      (p: RudderStackProvider) => p.group({ ...track('A'), groupId: '', traits: {} }),
      'group needs a group ID',
    ],
    [
      'group without IDs',
      (p: RudderStackProvider) => p.group({ ...track('A'), userId: '', groupId: 'g1', traits: {} }),
      'neither a user ID',
    ],
    [
      'alias',
      (p: RudderStackProvider) =>
        p.alias({ messageId: 'm', timestamp: wireTime, userId: 'u1', previousId: '', context: {} }),
      'alias needs a user ID and a previous ID',
    ],
    [
      'unencodable',
      (p: RudderStackProvider) => p.track({ ...track('A'), properties: { n: 1n } }),
      'rudderstack: encode',
    ],
  ])('rejects a %s call RudderStack would reject', async (_name, call, want) => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    await expect(call(p)).rejects.toThrow(want);
    await p.flush();
    expect(s.requests).toHaveLength(0);
  });

  it('rejects a message over the limit', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    await expect(p.track(sized(0, MAX_MESSAGE_BYTES + 1))).rejects.toThrow(
      'the track call is 32769 bytes as JSON; the most a message may be is 32768',
    );
    await p.track(sized(0, MAX_MESSAGE_BYTES));
    await p.flush();
    expect(s.requests).toHaveLength(1);
  });

  it('measures a message in UTF-8 bytes', async () => {
    const p = provider({});
    // 'é' is 2 bytes: a string of MAX_MESSAGE_BYTES/2 of them is over the limit.
    await expect(
      p.track({ ...track('A'), properties: { s: 'é'.repeat(MAX_MESSAGE_BYTES / 2) } }),
    ).rejects.toThrow('the most a message may be is 32768');
  });

  it('fills a request to the limit exactly', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, batchSize: 1000 });
    for (let i = 0; i < 2 * PER_REQUEST; i++) await p.track(sized(i, FILL));
    await p.flush();
    expect(s.requests.map((r) => Buffer.byteLength(r.body))).toEqual([
      MAX_REQUEST_BYTES,
      MAX_REQUEST_BYTES,
    ]);
  });

  it('splits a request one byte over the limit', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, batchSize: 1000 });
    for (let i = 0; i < PER_REQUEST; i++) {
      await p.track(sized(i, i === PER_REQUEST - 1 ? FILL + 1 : FILL));
    }
    await p.flush();
    expect(s.requests.map((r) => batchOf(r).length)).toEqual([PER_REQUEST - 1, 1]);
  });

  it('splits batches by size and keeps the call order', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, batchSize: 1000 });
    for (let i = 0; i < 40; i++) await p.track(sized(i, 30_000));
    await p.flush();
    const ids = s.requests.flatMap((r) => batchOf(r).map((m) => m.messageId));
    expect(ids).toEqual(Array.from({ length: 40 }, (_, i) => `m-${String(i).padStart(2, '0')}`));
    expect(s.requests).toHaveLength(3);
    for (const r of s.requests)
      expect(Buffer.byteLength(r.body)).toBeLessThanOrEqual(MAX_REQUEST_BYTES);
  });

  it('sends in batches of batchSize', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, batchSize: 2 });
    for (const name of ['A', 'B', 'C', 'D', 'E']) await p.track(track(name));
    await p.flush();
    expect(s.requests.map((r) => batchOf(r).length)).toEqual([2, 2, 1]);
  });

  it('sends missing traits and properties as empty objects, and leaves out empty context', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    const context = { app: {}, os: { name: 'iOS' }, locale: '' };
    await p.identify({ ...track('A'), traits: undefined as never, context });
    await p.track({ ...track('B'), properties: undefined as never, context });
    await p.flush();
    const [identify, tr] = batchOf(s.requests[0]);
    expect(identify.traits).toEqual({});
    expect(tr.properties).toEqual({});
    expect(identify.context).toEqual({ os: { name: 'iOS' } });
  });

  it('gives a call without a message ID a random one', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    await p.track({ ...track('A'), messageId: '', timestamp: new Date(Number.NaN) });
    await p.track({ ...track('B'), messageId: '' });
    await p.flush();
    const [a, b] = batchOf(s.requests[0]);
    const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
    expect(a.messageId).toMatch(uuid);
    expect(b.messageId).toMatch(uuid);
    expect(a.messageId).not.toBe(b.messageId);
    expect(Date.now() - Date.parse(a.originalTimestamp as string)).toBeLessThan(60_000);
  });

  it.each([
    [undefined, 'server'],
    [' ', 'server'],
    ['web', 'web'],
  ])('sends the channel %j as %s', async (channel, want) => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, channel });
    await p.track(track('A'));
    await p.flush();
    expect(batchOf(s.requests[0])[0].channel).toBe(want);
  });

  it('stamps every message with the send time and no timestamp', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url });
    p.now = () => new Date('2026-01-01T12:00:05.000Z');
    await p.track(track('A'));
    await p.track(track('B'));
    await p.flush();
    for (const m of batchOf(s.requests[0])) {
      expect(m.sentAt).toBe('2026-01-01T12:00:05.000Z');
      expect(m.originalTimestamp).toBe('2026-01-01T12:00:00.123Z');
      expect(m).not.toHaveProperty('timestamp');
    }
  });

  it('sends through a reverse proxy', async () => {
    const s = await rudderstack();
    const p = provider({ proxyUrl: `${s.url}/rs`, proxyMode: 'reverse_proxy' });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests.map((r) => r.path)).toEqual(['/rs/v1/batch']);
  });

  it('sends every request to a custom proxy', async () => {
    const s = await rudderstack();
    const p = provider({ proxyUrl: `${s.url}/collect`, proxyMode: 'custom' });
    await p.track(track('A'));
    await p.flush();
    await p.identify({ ...track('B'), traits: {} });
    await p.flush();
    expect(s.requests.map((r) => r.path)).toEqual(['/collect', '/collect']);
  });

  it('retries rate limits and server errors with the same body', async () => {
    const s = await rudderstack(429, 500, 502, 503);
    const p = provider({
      dataPlaneUrl: s.url,
      retryConfig: { maxRetries: 4, initialBackoffMs: 1, maxBackoffMs: 1, jitter: false },
    });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests).toHaveLength(5);
    for (const r of s.requests) expect(r.body).toBe(s.requests[0].body);
  });

  it('gives up after the retries', async () => {
    const s = await rudderstack(503, 503, 503, 503);
    const p = provider({ dataPlaneUrl: s.url });
    await p.track(track('A'));
    expect((await failure(p)).message).toContain('HTTP 503');
    expect(s.requests).toHaveLength(4);
  });

  it.each([
    [400, 'HTTP 400: RudderStack rejected the batch as malformed'],
    [401, 'HTTP 401: RudderStack rejected the write key'],
    [403, 'HTTP 403'],
    [404, 'HTTP 404: the source is disabled, or the URL is not a RudderStack data plane'],
    [413, 'HTTP 413: the request is too large; lower batchSize'],
    [422, 'HTTP 422'],
    [501, 'HTTP 501'],
    [302, 'HTTP 302: redirects are not followed'],
  ])('fails on %d without a retry', async (status, want) => {
    const s = await rudderstack(status);
    const p = provider({ dataPlaneUrl: s.url });
    await p.track(track('A'));
    const err = await failure(p);
    expect(err.message).toContain(`rudderstack: batch to ${s.url}: ${want}`);
    expect(err.message).not.toContain(WRITE_KEY);
    expect(s.requests).toHaveLength(1);
  });

  it('sends every batch and joins the errors', async () => {
    const s = await rudderstack(401, 200, 400);
    const p = provider({ dataPlaneUrl: s.url });
    for (let i = 0; i < 40; i++) await p.track(sized(i, 30_000));
    const err = await failure(p);
    expect(err.message).toContain('rudderstack: 2 requests failed');
    expect(err.message).toContain('HTTP 401');
    expect(err.message).toContain('HTTP 400');
    expect(s.requests).toHaveLength(3);
  });

  it('flushes on the interval and on shutdown', async () => {
    const s = await rudderstack();
    const p = provider({ dataPlaneUrl: s.url, flushIntervalMs: 20 });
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
