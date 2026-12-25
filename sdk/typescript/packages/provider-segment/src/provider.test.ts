import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { SegmentProvider } from './provider';
import type { SegmentConfig } from './config';
import { EU_HOST, MAX_MESSAGE_BYTES, MAX_REQUEST_BYTES, US_HOST } from './config';
import { startServer } from './testing/servers';
import type { RecordedRequest, TestServer } from './testing/servers';

const WRITE_KEY = 'write-key-secret-1';
const wireTime = new Date('2026-01-01T12:00:00.123Z');

const servers: TestServer[] = [];
const providers: SegmentProvider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => undefined)));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

// segment starts a local Segment stand-in that answers with the queued statuses, then
// with success.
async function segment(...statuses: number[]): Promise<TestServer> {
  const s = await startServer((_req, res) => {
    const status = statuses.shift() ?? 200;
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    res.writeHead(status).end(status === 200 ? '{"success":true}' : '');
  });
  servers.push(s);
  return s;
}

function provider(config: Partial<SegmentConfig>): SegmentProvider {
  const p = new SegmentProvider({
    apiKey: WRITE_KEY,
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
    '{"type":"track","messageId":"m-00","timestamp":"2026-01-01T12:00:00.123Z","userId":"u1","event":"A","properties":{"s":""},"context":{}}'
      .length;
  return {
    ...track('A'),
    messageId: `m-${String(i).padStart(2, '0')}`,
    eventName: 'A',
    properties: { s: 'x'.repeat(size - base) },
  };
}

// 17 messages of 29,408 bytes, with the commas between them and the body around them,
// make exactly MAX_REQUEST_BYTES.
const FILL = 29_408;
const PER_REQUEST = 17;

function batchOf(r: RecordedRequest): Record<string, unknown>[] {
  return (JSON.parse(r.body) as { batch: Record<string, unknown>[] }).batch;
}

async function failure(p: SegmentProvider): Promise<Error> {
  return (await p.flush().then(
    () => new Error('flush succeeded'),
    (e: Error) => e,
  )) as Error;
}

describe('configuration', () => {
  it.each([
    [{ apiKey: '' }, 'apiKey is required'],
    [{ host: 'api.segment.io' }, 'host: want an http or https URL'],
    [{ host: 'https://sg.example?x=1' }, 'host: want a URL without a query'],
    [{ host: 'https://u:p@sg.example' }, "credentials don't go in the host"],
  ] as [Partial<SegmentConfig>, string][])('rejects %j', (edit, want) => {
    let err: Error | undefined;
    try {
      new SegmentProvider({ apiKey: WRITE_KEY, host: US_HOST, ...edit });
    } catch (e) {
      err = e as Error;
    }
    expect(err?.message).toContain(want);
    expect(err?.message).not.toContain('u:p');
  });

  it('reports its capabilities', () => {
    expect(provider({}).metadata()).toMatchObject({
      name: 'segment',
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
      expect(s).toContain('SegmentProvider{');
    }
  });
});

describe('sending', () => {
  it('authenticates with the write key as the Basic username', async () => {
    const s = await segment();
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests[0].path).toBe('/v1/batch');
    expect(s.requests[0].headers.authorization).toBe(`Basic ${btoa(`${WRITE_KEY}:`)}`);
    expect(s.requests[0].headers['content-type']).toBe('application/json');
  });

  it.each([
    ['track', (p: SegmentProvider) => p.track({ ...track('A'), userId: '' }), 'neither a user ID'],
    [
      'identify',
      (p: SegmentProvider) =>
        p.identify({ ...track('A'), userId: '', anonymousId: '', traits: {} }),
      'neither a user ID',
    ],
    [
      'page',
      (p: SegmentProvider) => p.page({ ...track('A'), userId: '', name: 'Home' }),
      'neither a user ID',
    ],
    [
      'group',
      (p: SegmentProvider) => p.group({ ...track('A'), groupId: '', traits: {} }),
      'group needs a group ID',
    ],
    [
      'group without IDs',
      (p: SegmentProvider) => p.group({ ...track('A'), userId: '', groupId: 'g1', traits: {} }),
      'neither a user ID',
    ],
    [
      'alias',
      (p: SegmentProvider) =>
        p.alias({ messageId: 'm', timestamp: wireTime, userId: 'u1', previousId: '', context: {} }),
      'alias needs a user ID and a previous ID',
    ],
    [
      'unencodable',
      (p: SegmentProvider) => p.track({ ...track('A'), properties: { n: 1n } }),
      'segment: encode',
    ],
  ])('rejects a %s call Segment would reject', async (_name, call, want) => {
    const s = await segment();
    const p = provider({ host: s.url });
    await expect(call(p)).rejects.toThrow(want);
    await p.flush();
    expect(s.requests).toHaveLength(0);
  });

  it("rejects a message over Segment's limit", async () => {
    const s = await segment();
    const p = provider({ host: s.url });
    await expect(p.track(sized(0, MAX_MESSAGE_BYTES + 1))).rejects.toThrow(
      'the track call is 32769 bytes as JSON; Segment takes at most 32768',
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
    ).rejects.toThrow('Segment takes at most 32768');
  });

  it("fills a request to Segment's limit exactly", async () => {
    const s = await segment();
    const p = provider({ host: s.url, batchSize: 1000 });
    for (let i = 0; i < 2 * PER_REQUEST; i++) await p.track(sized(i, FILL));
    await p.flush();
    expect(s.requests.map((r) => Buffer.byteLength(r.body))).toEqual([
      MAX_REQUEST_BYTES,
      MAX_REQUEST_BYTES,
    ]);
  });

  it("splits a request one byte over Segment's limit", async () => {
    const s = await segment();
    const p = provider({ host: s.url, batchSize: 1000 });
    for (let i = 0; i < PER_REQUEST; i++) {
      await p.track(sized(i, i === PER_REQUEST - 1 ? FILL + 1 : FILL));
    }
    await p.flush();
    expect(s.requests.map((r) => batchOf(r).length)).toEqual([PER_REQUEST - 1, 1]);
  });

  it('splits batches by size and keeps the call order', async () => {
    const s = await segment();
    const p = provider({ host: s.url, batchSize: 1000 });
    for (let i = 0; i < 40; i++) await p.track(sized(i, 30_000));
    await p.flush();
    const ids = s.requests.flatMap((r) => batchOf(r).map((m) => m.messageId));
    expect(ids).toEqual(Array.from({ length: 40 }, (_, i) => `m-${String(i).padStart(2, '0')}`));
    expect(s.requests).toHaveLength(3);
    for (const r of s.requests)
      expect(Buffer.byteLength(r.body)).toBeLessThanOrEqual(MAX_REQUEST_BYTES);
  });

  it('sends in batches of batchSize', async () => {
    const s = await segment();
    const p = provider({ host: s.url, batchSize: 2 });
    for (const name of ['A', 'B', 'C', 'D', 'E']) await p.track(track(name));
    await p.flush();
    expect(s.requests.map((r) => batchOf(r).length)).toEqual([2, 2, 1]);
  });

  it('sends missing traits and properties as empty objects, and leaves out empty context', async () => {
    const s = await segment();
    const p = provider({ host: s.url });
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
    const s = await segment();
    const p = provider({ host: s.url });
    await p.track({ ...track('A'), messageId: '', timestamp: new Date(Number.NaN) });
    await p.track({ ...track('B'), messageId: '' });
    await p.flush();
    const [a, b] = batchOf(s.requests[0]);
    const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
    expect(a.messageId).toMatch(uuid);
    expect(b.messageId).toMatch(uuid);
    expect(a.messageId).not.toBe(b.messageId);
    expect(Date.now() - Date.parse(a.timestamp as string)).toBeLessThan(60_000);
  });

  it('sends to the US host by default', async () => {
    const s = await segment(401);
    const p = provider({ proxyUrl: s.url, proxyMode: 'custom' });
    await p.track(track('A'));
    expect((await failure(p)).message).toContain('batch to https://api.segment.io: HTTP 401');
  });

  it('sends through a reverse proxy', async () => {
    const s = await segment();
    const p = provider({ host: EU_HOST, proxyUrl: `${s.url}/sg`, proxyMode: 'reverse_proxy' });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests.map((r) => r.path)).toEqual(['/sg/v1/batch']);
  });

  it('sends every request to a custom proxy', async () => {
    const s = await segment();
    const p = provider({ proxyUrl: `${s.url}/collect`, proxyMode: 'custom' });
    await p.track(track('A'));
    await p.flush();
    await p.identify({ ...track('B'), traits: {} });
    await p.flush();
    expect(s.requests.map((r) => r.path)).toEqual(['/collect', '/collect']);
  });

  it('retries what Segment retries with the same body', async () => {
    const s = await segment(429, 503, 408, 460);
    const p = provider({
      host: s.url,
      retryConfig: { maxRetries: 4, initialBackoffMs: 1, maxBackoffMs: 1, jitter: false },
    });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests).toHaveLength(5);
    for (const r of s.requests) expect(r.body).toBe(s.requests[0].body);
  });

  it('gives up after the retries', async () => {
    const s = await segment(503, 503, 503, 503);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    expect((await failure(p)).message).toContain('HTTP 503');
    expect(s.requests).toHaveLength(4);
  });

  it.each([
    [400, 'HTTP 400: Segment rejected the batch as malformed or too large'],
    [401, 'HTTP 401: Segment rejected the write key'],
    [403, 'HTTP 403: Segment rejected the write key'],
    [413, 'HTTP 413: the request is too large; lower batchSize'],
    [422, 'HTTP 422'],
    [501, 'HTTP 501'],
    [302, 'HTTP 302: redirects are not followed'],
  ])('fails on %d without a retry', async (status, want) => {
    const s = await segment(status);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    const err = await failure(p);
    expect(err.message).toContain(`segment: batch to ${s.url}: ${want}`);
    expect(err.message).not.toContain(WRITE_KEY);
    expect(s.requests).toHaveLength(1);
  });

  it('sends every batch and joins the errors', async () => {
    const s = await segment(401, 200, 400);
    const p = provider({ host: s.url });
    for (let i = 0; i < 40; i++) await p.track(sized(i, 30_000));
    const err = await failure(p);
    expect(err.message).toContain('segment: 2 requests failed');
    expect(err.message).toContain('HTTP 401');
    expect(err.message).toContain('HTTP 400');
    expect(s.requests).toHaveLength(3);
  });

  it('flushes on the interval and on shutdown', async () => {
    const s = await segment();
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
