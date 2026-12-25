import { afterEach, describe, expect, it } from 'vitest';
import { inspect } from 'node:util';
import { ErrUnsupportedOperation } from '@dejanradmanovic/event-spec-api';
import type { TrackMessage } from '@dejanradmanovic/event-spec-api';
import { GA4Provider } from './provider';
import type { GA4Config } from './config';
import { MAX_REMEMBERED_USERS, MAX_REQUEST_BYTES } from './config';
import { Users } from './users';
import { startServer } from './testing/servers';
import type { RecordedRequest, TestServer } from './testing/servers';

const SECRET = 'api-secret-1';
const wireTime = new Date('2026-01-01T12:00:00.123Z');

const servers: TestServer[] = [];
const providers: GA4Provider[] = [];

afterEach(async () => {
  await Promise.all(providers.splice(0).map((p) => p.shutdown().catch(() => undefined)));
  await Promise.all(servers.splice(0).map((s) => s.close()));
});

// ga4 starts a local GA4 stand-in that answers with the queued responses, then with 204.
async function ga4(...responses: (number | [number, string])[]): Promise<TestServer> {
  const s = await startServer((_req, res) => {
    const r = responses.shift() ?? 204;
    const [status, body] = Array.isArray(r) ? r : [r, ''];
    if (status >= 300 && status < 400) res.setHeader('Location', '/elsewhere');
    res.writeHead(status).end(body);
  });
  servers.push(s);
  return s;
}

function provider(config: Partial<GA4Config>, server?: TestServer): GA4Provider {
  const p = new GA4Provider({
    apiKey: SECRET,
    measurementId: 'G-TEST',
    flushIntervalMs: 0,
    retryConfig: { initialBackoffMs: 1, maxBackoffMs: 1, jitter: false },
    ...(server ? { proxyMode: 'reverse_proxy' as const, proxyUrl: server.url } : {}),
    ...config,
  });
  providers.push(p);
  return p;
}

function trackMsg(name: string, properties: Record<string, unknown> = {}): TrackMessage {
  return {
    messageId: 'm',
    timestamp: wireTime,
    eventName: name,
    properties,
    userId: '',
    anonymousId: 'client-1',
    context: {},
  };
}

function body(r: RecordedRequest): Record<string, unknown> {
  return JSON.parse(r.body) as Record<string, unknown>;
}

function params(r: RecordedRequest): Record<string, unknown> {
  const events = body(r).events as { params: Record<string, unknown> }[];
  return events[0].params;
}

describe('configuration', () => {
  it.each<[string, Partial<GA4Config>, string]>([
    ['no secret', { apiKey: '' }, 'apiKey is required'],
    ['no stream', { measurementId: '' }, 'measurementId (a web data stream) or firebaseAppId'],
    ['both streams', { firebaseAppId: '1:2:android:3' }, 'not both'],
    ['bad region', { region: 'us' as never }, 'region "us": want "global" or "eu"'],
  ])('rejects %s', (_name, config, message) => {
    expect(() => provider(config)).toThrow(message);
  });

  it('redacts the secret and the proxy URL', () => {
    const p = provider({ proxyUrl: 'https://user:pw@proxy.example', proxyMode: 'custom' });
    for (const s of [String(p), JSON.stringify(p), inspect(p)]) {
      expect(s).toContain('measurementId: G-TEST');
      expect(s).not.toContain(SECRET);
      expect(s).not.toContain('pw@');
    }
  });

  it('reports its capabilities', () => {
    expect(provider({}).metadata()).toEqual({
      name: 'ga4',
      version: '0.1.0',
      capabilities: { track: true, identify: true, group: false, page: true, alias: false },
    });
    expect(provider({ disableIdentifyUserProperties: true }).metadata().capabilities.identify).toBe(
      false,
    );
  });

  it.each<[string, Partial<GA4Config>, string]>([
    [
      'global',
      {},
      'https://www.google-analytics.com/mp/collect?api_secret=api-secret-1&measurement_id=G-TEST',
    ],
    [
      'eu',
      { region: 'eu' },
      'https://region1.google-analytics.com/mp/collect?api_secret=api-secret-1&measurement_id=G-TEST',
    ],
    [
      'debug',
      { debug: true },
      'https://www.google-analytics.com/debug/mp/collect?api_secret=api-secret-1&measurement_id=G-TEST',
    ],
    [
      'custom proxy',
      { proxyMode: 'custom', proxyUrl: 'https://proxy.example/collect?k=v' },
      'https://proxy.example/collect?api_secret=api-secret-1&k=v&measurement_id=G-TEST',
    ],
  ])('sends to the %s endpoint', async (_name, config, want) => {
    const urls: string[] = [];
    const fetchImpl: typeof fetch = async (input) => {
      urls.push(String(input));
      return config.debug
        ? new Response('{"validationMessages":[]}', { status: 200 })
        : new Response(null, { status: 204 });
    };
    const p = provider({ ...config, fetch: fetchImpl });
    await p.track(trackMsg('ok'));
    await p.flush();
    expect(urls).toEqual([want]);
  });
});

describe('unsupported operations', () => {
  it('throws for group and alias', async () => {
    const p = provider({});
    await expect(
      p.group({
        messageId: 'm',
        timestamp: wireTime,
        userId: 'u',
        anonymousId: '',
        groupId: 'g',
        traits: {},
        context: {},
      }),
    ).rejects.toBe(ErrUnsupportedOperation);
    await expect(
      p.alias({ messageId: 'm', timestamp: wireTime, userId: 'u', previousId: 'p', context: {} }),
    ).rejects.toBe(ErrUnsupportedOperation);
  });

  it('throws for identify when user properties are off', async () => {
    const p = provider({ disableIdentifyUserProperties: true });
    await expect(
      p.identify({
        messageId: 'm',
        timestamp: wireTime,
        userId: 'u',
        anonymousId: '',
        traits: { plan: 'pro' },
        context: {},
      }),
    ).rejects.toBe(ErrUnsupportedOperation);
  });
});

describe('calls GA4 would drop', () => {
  const many = Object.fromEntries(Array.from({ length: 26 }, (_, i) => [`p${i}`, i]));
  it.each<[string, string, Record<string, unknown>, string]>([
    ['long name', 'a'.repeat(41), {}, 'is 41 characters; GA4 takes at most 40'],
    ['bad name', '1abc', {}, 'must start with a letter'],
    ['reserved name', 'session_start', {}, 'is reserved by GA4'],
    ['app-only event on web', 'screen_view', {}, 'only allowed for app data streams'],
    ['reserved prefix', 'ok', { ga_x: 1 }, '"ga_x" is reserved'],
    ['firebase_conversion', 'ok', { firebase_conversion: 1 }, 'is reserved'],
    ['too many params', 'ok', many, 'has 26 parameters; GA4 takes at most 25'],
    ['non-finite number', 'ok', { n: Number.NaN }, 'is not a finite number'],
    ['a function', 'ok', { f: () => 1 }, 'GA4 takes strings, numbers and booleans'],
    [
      'long JSON param',
      'ok',
      { o: { a: 'x'.repeat(100) } },
      'parameter "o" is 108 characters as JSON; GA4 takes at most 100',
    ],
    ['items not an array', 'ok', { items: { a: 1 } }, 'items parameter is an object'],
    ['item not an object', 'ok', { items: [1] }, 'items[0] is a number'],
    [
      'long JSON item value',
      'ok',
      { items: [{ a: ['x'.repeat(100)] }] },
      'items[0].a is 104 characters as JSON',
    ],
    [
      'cycle',
      'ok',
      (() => {
        const o: Record<string, unknown> = {};
        o.self = o;
        return { o };
      })(),
      'holds a cycle',
    ],
  ])('rejects %s', async (_name, event, props, message) => {
    await expect(provider({}).track(trackMsg(event, props))).rejects.toThrow(message);
  });

  it('rejects a call without an anonymous ID', async () => {
    await expect(provider({}).track({ ...trackMsg('ok'), anonymousId: '' })).rejects.toThrow(
      'needs one as the client_id',
    );
    await expect(
      provider({ measurementId: '', firebaseAppId: '1:2:android:3' }).track({
        ...trackMsg('ok'),
        anonymousId: '',
      }),
    ).rejects.toThrow('needs one as the app_instance_id');
  });

  it('rejects a call over the request size', async () => {
    const props = Object.fromEntries(
      Array.from({ length: 25 }, (_, i) => [`p${i}`, 'x'.repeat(MAX_REQUEST_BYTES / 25)]),
    );
    await expect(provider({}).track(trackMsg('ok', props))).rejects.toThrow(
      'a GA4 request must be under 130 kB',
    );
  });

  const identify = (traits: Record<string, unknown>) =>
    provider({}).identify({
      messageId: 'm',
      timestamp: wireTime,
      userId: 'u',
      anonymousId: '',
      traits,
      context: {},
    });

  it.each<[string, Record<string, unknown>, string]>([
    ['long name', { ['a'.repeat(25)]: 1 }, 'is 25 characters; GA4 takes at most 24'],
    ['reserved name', { user_id: 'x' }, 'is reserved by GA4'],
    ['reserved prefix', { google_x: 'x' }, 'is reserved by GA4'],
    ['long value', { plan: 'x'.repeat(37) }, '"plan" is 37 characters; GA4 takes at most 36'],
    ['long JSON', { address: { city: 'x'.repeat(30) } }, '"address" is 41 characters'],
    [
      'too many',
      Object.fromEntries(Array.from({ length: 26 }, (_, i) => [`t${i}`, i])),
      'has 26 user properties',
    ],
  ])('rejects the identify trait %s', async (_name, traits, message) => {
    await expect(identify(traits)).rejects.toThrow(message);
  });

  it('rejects an identify call without IDs', async () => {
    await expect(
      provider({}).identify({
        messageId: 'm',
        timestamp: wireTime,
        userId: '',
        anonymousId: '',
        traits: {},
        context: {},
      }),
    ).rejects.toThrow('neither a user ID nor an anonymous ID');
  });
});

describe('nested values', () => {
  it('sends objects and arrays as JSON, and stringifies boolean traits', async () => {
    const s = await ga4();
    const p = provider({}, s);
    await p.identify({
      messageId: 'm',
      timestamp: wireTime,
      userId: '',
      anonymousId: 'client-1',
      traits: { opt_in: true, tags: ['a', 'b'], plan: 'pro' },
      context: {},
    });
    await p.track(
      trackMsg('checkout', {
        address: { zip: '11000', city: 'Belgrade', html: '<&>' },
        when: { at: new Date('2026-01-01T00:00:00Z') },
        empty: {},
        items: [{ item_id: 'a', dims: { w: 2, h: 1 } }],
      }),
    );
    await p.flush();
    const got = params(s.requests[0]);
    expect(got.address).toBe('{"city":"Belgrade","html":"<&>","zip":"11000"}');
    expect(got.when).toBe('{"at":"2026-01-01T00:00:00.000Z"}');
    expect(got.empty).toBe('{}');
    expect((got.items as Record<string, unknown>[])[0].dims).toBe('{"h":1,"w":2}');
    expect(body(s.requests[0]).user_properties).toEqual({
      opt_in: { value: 'true' },
      tags: { value: '["a","b"]' },
      plan: { value: 'pro' },
    });
  });

  it('allows longer JSON for a 360 property', async () => {
    const long = { o: { a: 'x'.repeat(200) } };
    await expect(provider({}).track(trackMsg('ok', long))).rejects.toThrow('at most 100');
    await expect(provider({ analytics360: true }).track(trackMsg('ok', long))).resolves.toBe(
      undefined,
    );
    await expect(
      provider({ analytics360: true }).track(trackMsg('ok', { o: { a: 'x'.repeat(500) } })),
    ).rejects.toThrow('at most 500');
  });
});

describe('sending', () => {
  it('retries 429 and 5xx with the same body', async () => {
    const s = await ga4(429, 500, 503);
    const p = provider({}, s);
    await p.track(trackMsg('ok'));
    await p.flush();
    expect(s.requests).toHaveLength(4);
    expect(new Set(s.requests.map((r) => r.body)).size).toBe(1);
  });

  it('fails other 4xx without retrying, and never names the secret', async () => {
    const s = await ga4(400);
    const p = provider({}, s);
    await p.track(trackMsg('ok'));
    const err = await p.flush().then(
      () => undefined,
      (e: unknown) => e as Error,
    );
    expect(err?.message).toBe('ga4: 1 event to www.google-analytics.com: HTTP 400');
    expect(s.requests).toHaveLength(1);
    expect(String(err)).not.toContain(SECRET);
  });

  it("doesn't follow a redirect", async () => {
    const s = await ga4(302);
    const p = provider({}, s);
    await p.track(trackMsg('ok'));
    await expect(p.flush()).rejects.toThrow('HTTP 302: redirects are not followed');
    expect(s.requests).toHaveLength(1);
  });

  it('keeps the secret out of a network error', async () => {
    const p = provider({
      proxyMode: 'reverse_proxy',
      proxyUrl: 'http://127.0.0.1:1',
      retryConfig: { maxRetries: 0 },
    });
    await p.track(trackMsg('ok'));
    const err = await p.flush().then(
      () => undefined,
      (e: unknown) => e as Error,
    );
    expect(err?.message).toContain('request failed');
    expect(String(err)).not.toContain(SECRET);
  });

  it("fails on the validation server's messages in debug mode", async () => {
    const s = await ga4([
      200,
      '{"validationMessages":[{"fieldPath":"events[0].name","description":"bad","validationCode":"NAME_INVALID"}]}',
    ]);
    const p = provider({ debug: true }, s);
    await p.track(trackMsg('ok'));
    await expect(p.flush()).rejects.toThrow(
      'the validation server reports events[0].name: NAME_INVALID: bad',
    );
    expect(s.requests[0].path).toBe('/debug/mp/collect');
  });

  it('sends every request of a flush and reports each failure', async () => {
    const s = await ga4(400, 400);
    const p = provider({}, s);
    await p.track({ ...trackMsg('a'), anonymousId: 'c1' });
    await p.track({ ...trackMsg('b'), anonymousId: 'c2' });
    await expect(p.flush()).rejects.toThrow('ga4: 2 requests failed');
    expect(s.requests).toHaveLength(2);
  });

  it('sends the IP address as ip_override', async () => {
    const s = await ga4();
    const p = provider({}, s);
    await p.track({ ...trackMsg('ok'), context: { ipAddress: '9.9.9.9' } });
    await p.flush();
    expect(body(s.requests[0]).ip_override).toBe('9.9.9.9');
  });
});

describe('users', () => {
  it('forgets the user seen longest ago', () => {
    const u = new Users(2);
    u.merge('a', { x: 1 });
    u.merge('b', { x: 2 });
    u.get('a');
    u.merge('c', { x: 3 });
    expect(u.get('b')).toBeUndefined();
    expect(u.get('a')).toEqual({ x: 1 });
    expect(u.size).toBe(2);
  });

  it('keeps up to MAX_REMEMBERED_USERS', () => {
    expect(MAX_REMEMBERED_USERS).toBe(10_000);
  });
});
