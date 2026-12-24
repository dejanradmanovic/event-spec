import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { PostHogProvider } from './provider';
import type { PostHogConfig } from './config';
import { startServer } from './testing/servers';
import type { RecordedRequest, TestServer } from './testing/servers';
import { eventUuid, sha1 } from './uuid';

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

// A reply is a status, or a status with the result for each event in order ("retry",
// "drop:events_over_quota", …); events past the list are ok. A plain 200 answers ok for all.
type Reply = number | { status?: number; results?: string[]; body?: string };

const servers: TestServer[] = [];
const providers: PostHogProvider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => undefined)));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

async function posthog(...replies: Reply[]): Promise<TestServer> {
  const s = await startServer((req, res) => {
    const r = replies.shift() ?? 200;
    const reply = typeof r === 'number' ? { status: r } : r;
    const status = reply.status ?? 200;
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    if (reply.body !== undefined) {
      res.writeHead(status).end(reply.body);
      return;
    }
    if (status !== 200 || req.path.endsWith('/batch/')) {
      res.writeHead(status).end();
      return;
    }
    const batch = (JSON.parse(req.body) as { batch: { uuid: string }[] }).batch;
    const results = Object.fromEntries(
      batch.map((e, i) => {
        const [result, details] = (reply.results?.[i] ?? 'ok').split(':');
        return [e.uuid, details ? { result, details } : { result }];
      }),
    );
    res.writeHead(200).end(JSON.stringify({ results }));
  });
  servers.push(s);
  return s;
}

function provider(config: Partial<PostHogConfig>): PostHogProvider {
  const p = new PostHogProvider({
    apiKey: 'phc_secret_key',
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

function events(r: RecordedRequest): Record<string, unknown>[] {
  return (JSON.parse(r.body) as { batch: Record<string, unknown>[] }).batch;
}

function names(r: RecordedRequest): string {
  return events(r)
    .map((e) => e.event)
    .join(' ');
}

describe('configuration', () => {
  it.each([
    ['no api key', { apiKey: '' }, 'apiKey is required'],
    ['relative host', { host: 'us.i.posthog.com' }, 'host: want an http or https URL'],
    ['host with query', { host: 'https://ph.example?x=1' }, 'host: want a URL without a query'],
    ['host with user', { host: 'https://u:p@ph.example' }, "credentials don't go in the host"],
    ['unknown api', { api: 'v2' as 'batch' }, 'api: want capture_v1 or batch'],
  ])('rejects %s', (_name, edit, want) => {
    let err: unknown;
    try {
      provider(edit);
    } catch (e) {
      err = e;
    }
    expect(String(err)).toContain(want);
    expect(String(err)).not.toContain('u:p');
  });

  it('reports every operation', () => {
    const m = provider({}).metadata();
    expect(m.name).toBe('posthog');
    expect(m.capabilities).toEqual({
      track: true,
      identify: true,
      group: true,
      page: true,
      alias: true,
    });
  });

  it('redacts the API key and proxy URL', () => {
    const p = provider({
      proxyUrl: 'https://user:proxy-pass@proxy.example',
      proxyMode: 'reverse_proxy',
    });
    for (const s of [String(p), JSON.stringify(p), inspect(p)]) {
      expect(s).not.toContain('phc_secret_key');
      expect(s).not.toContain('proxy-pass');
      expect(s).toContain('[redacted]');
    }
  });
});

describe('sending', () => {
  it('sends to the default host through a reverse proxy', async () => {
    const s = await posthog();
    const p = provider({ proxyUrl: `${s.url}/ph`, proxyMode: 'reverse_proxy' });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests[0].path).toBe('/ph/i/v1/analytics/events');
    expect(s.requests[0].headers.authorization).toBe('Bearer phc_secret_key');
  });

  it('sends calls in order in one batch', async () => {
    const s = await posthog();
    const p = provider({ host: s.url });
    const base = {
      messageId: '',
      timestamp: new Date(),
      userId: 'u1',
      anonymousId: '',
      context: {},
    };
    await p.identify({ ...base, traits: { plan: 'pro' } });
    await p.track(track('A'));
    await p.group({ ...base, groupId: 'acme', traits: {} });
    await p.page({ ...base, name: 'Home', properties: {} });
    await p.alias({
      messageId: '',
      timestamp: new Date(),
      userId: 'u1',
      previousId: 'anon',
      context: {},
    });
    await p.flush();
    expect(s.requests).toHaveLength(1);
    expect(names(s.requests[0])).toBe('$identify A $groupidentify $pageview $create_alias');
    for (const e of events(s.requests[0])) expect(e.uuid).toMatch(UUID);
  });

  it('rejects a call PostHog would drop', async () => {
    const p = provider({});
    const base = { messageId: '', timestamp: new Date(), userId: '', anonymousId: '', context: {} };
    await expect(p.track({ ...base, eventName: 'A', properties: {} })).rejects.toThrow(
      'neither a user ID nor an anonymous ID',
    );
    await expect(p.page({ ...base, name: 'Home', properties: {} })).rejects.toThrow();
    await expect(p.identify({ ...base, anonymousId: 'anon', traits: {} })).rejects.toThrow(
      'identify needs a user ID',
    );
    await expect(p.group({ ...base, userId: 'u1', groupId: '', traits: {} })).rejects.toThrow(
      'group needs a group ID',
    );
    await expect(
      p.alias({ messageId: '', timestamp: new Date(), userId: 'u1', previousId: '', context: {} }),
    ).rejects.toThrow('alias needs');
  });

  it('retries server errors with the same request ID, UUIDs and a higher attempt', async () => {
    const s = await posthog(503, 404);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await p.flush();
    expect(s.requests).toHaveLength(3);
    s.requests.forEach((r, i) => {
      expect(r.headers['posthog-attempt']).toBe(String(i + 1));
      expect(r.headers['posthog-request-id']).toBe(s.requests[0].headers['posthog-request-id']);
      expect(events(r)[0].uuid).toBe(events(s.requests[0])[0].uuid);
    });
  });

  it('gives each batch its own request ID', async () => {
    const s = await posthog();
    const p = provider({ host: s.url });
    for (const n of ['A', 'B']) {
      await p.track(track(n));
      await p.flush();
    }
    expect(s.requests).toHaveLength(2);
    expect(s.requests[0].headers['posthog-request-id']).not.toBe(
      s.requests[1].headers['posthog-request-id'],
    );
  });

  it.each([
    [400, 'HTTP 400'],
    [401, 'HTTP 401: PostHog rejected the project API key'],
    [402, 'HTTP 402: the PostHog project is over its billing quota'],
    [413, 'HTTP 413: the request is too large'],
    [302, 'HTTP 302: redirects are not followed'],
  ])('fails on %i without a retry', async (status, want) => {
    const s = await posthog(status);
    const p = provider({ host: s.url });
    await p.track(track('A'));
    const err = await p.flush().catch((e: unknown) => e);
    expect(String(err)).toContain(want);
    expect(String(err)).not.toContain('phc_secret_key');
    expect(s.requests).toHaveLength(1);
  });

  it('resends only the events PostHog asks to retry', async () => {
    const s = await posthog({ results: ['ok', 'retry:not_persisted', 'ok'] });
    const p = provider({ host: s.url });
    for (const n of ['A', 'B', 'C']) await p.track(track(n));
    await p.flush();
    expect(s.requests).toHaveLength(2);
    expect(names(s.requests[1])).toBe('B');
    expect(s.requests[1].headers['posthog-request-id']).toBe(
      s.requests[0].headers['posthog-request-id'],
    );
    expect(s.requests[1].headers['posthog-attempt']).toBe('2');
  });

  it('reports dropped events', async () => {
    const s = await posthog({
      results: ['drop:events_over_quota', 'ok', 'warning:person_processing_disabled'],
    });
    const p = provider({ host: s.url });
    for (const n of ['A', 'B', 'C']) await p.track(track(n));
    await expect(p.flush()).rejects.toThrow('dropped 1 of 3 events: events_over_quota');
    expect(s.requests).toHaveLength(1);
  });

  it('gives up on events still to retry', async () => {
    const s = await posthog(...Array.from({ length: 5 }, () => ({ results: ['retry'] })));
    const p = provider({
      host: s.url,
      retryConfig: { maxRetries: 2, initialBackoffMs: 1, maxBackoffMs: 1, jitter: false },
    });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow('1 events were still not stored after 3 attempts');
    expect(s.requests).toHaveLength(3);
  });

  it('fails a success without per-event results, without a retry', async () => {
    const s = await posthog({ body: '{"status":1}' });
    const p = provider({ host: s.url });
    await p.track(track('A'));
    await expect(p.flush()).rejects.toThrow('no per-event results');
    expect(s.requests).toHaveLength(1);
  });

  it('sends the key in the body with the legacy batch API', async () => {
    const s = await posthog(200, 503);
    const p = provider({ host: s.url, api: 'batch' });
    await p.track(track('A'));
    await p.flush();
    await p.track(track('B'));
    await p.flush();
    expect(s.requests).toHaveLength(3);
    const r = s.requests[0];
    expect(r.path).toBe('/batch/');
    expect(r.headers.authorization).toBeUndefined();
    expect(r.body).toContain('"api_key":"phc_secret_key"');
  });
});

describe('event UUIDs', () => {
  it('derives them as the other SDKs do', () => {
    expect(eventUuid('ABCDEF01-2345-6789-ABCD-EF0123456789')).toBe(
      'abcdef01-2345-6789-abcd-ef0123456789',
    );
    expect(eventUuid('msg-1')).toBe('688f4877-4ce3-5a23-9833-f56cc57e134a');
    const a = eventUuid('');
    expect(a).toMatch(UUID);
    expect(eventUuid('')).not.toBe(a);
  });

  it('hashes with SHA-1 across block boundaries', () => {
    const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
    const enc = (s: string) => new TextEncoder().encode(s);
    expect(hex(sha1(enc('')))).toBe('da39a3ee5e6b4b0d3255bfef95601890afd80709');
    expect(hex(sha1(enc('abc')))).toBe('a9993e364706816aba3e25717850c26c9cd0d89d');
    expect(hex(sha1(enc('a'.repeat(1000))))).toBe('291e9a6c66994949b57ba5e650361e98fc36b1ba');
  });
});
