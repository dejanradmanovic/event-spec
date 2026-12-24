// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/posthog/testdata/wire_bodies.json (provider/posthog/wire_golden_test.go builds
// the same inputs). Change both together.
//
// Method, path and the PostHog headers are compared exactly; PostHog-Request-Id is recorded
// as <uuid> and User-Agent and PostHog-Sdk-Info as <sdk>. JSON bodies are compared by value:
// Go writes object keys sorted, and JavaScript numbers can't hold 9007199254740993 or write
// -0, so the same value can be spelled differently.
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { MessageContext } from '@dejanradmanovic/event-spec-api';
import { PostHogProvider } from './provider';
import type { PostHogConfig } from './config';
import { startServer } from './testing/servers';
import type { TestServer } from './testing/servers';

interface WireRequest {
  method: string;
  url: string;
  headers: Record<string, string>;
  body: string;
}

const golden = JSON.parse(
  readFileSync(
    fileURLToPath(
      new URL('../../../../../provider/posthog/testdata/wire_bodies.json', import.meta.url),
    ),
    'utf8',
  ),
) as Record<string, WireRequest[]>;

const wireTime = new Date('2026-01-01T12:00:00.123Z');
const wireNow = new Date('2026-01-01T12:00:05.000Z');

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const SDK = /^event-spec-typescript\/\d+\.\d+\.\d+$/;

function wireProperties(): Record<string, unknown> {
  return {
    string: 'signup',
    int: 3,
    big: 9007199254740993,
    whole: 3.0,
    fraction: 9.5,
    tenth: 0.1,
    huge: 1e21,
    tiny: 1e-7,
    negzero: -0,
    true: true,
    false: false,
    none: null,
    html: '<a href="x">&</a>',
    controls: 'tab\tnl\ncr\r\x01\x1f\x7f\u2028\u2029',
    unicode: 'é😀',
    list: ['x', 1, 2.5, false, null],
    nested: { z: { deep: 'b' }, a: [] },
    empty: {},
    $ip: '9.9.9.9', // a property wins over the context's value
  };
}

function wireContext(): MessageContext {
  return {
    library: { name: 'event-spec', version: '1.0.0' },
    app: {
      name: 'Shop',
      version: '2.1.0',
      build: '42',
      namespace: 'com.example.shop',
      unmapped: 'x',
    },
    device: { manufacturer: 'Google', model: 'Pixel 9', name: 'pixel', type: 'Mobile' },
    os: { name: 'Android', version: '15' },
    network: { wifi: true, cellular: false, carrier: 'Carrier' },
    screen: { width: 1080, height: 2400 },
    locale: 'en-US',
    timezone: 'Europe/Belgrade',
    userAgent: 'UA/1.0',
    ipAddress: '1.2.3.4',
    extra: {
      session_id: 'sess-abc',
      string: 'context must not override a property',
      flags: { dark: true },
    },
  };
}

// The headers the contract sets; the rest are fetch's own.
const wireHeaders = [
  'authorization',
  'content-type',
  'user-agent',
  'posthog-sdk-info',
  'posthog-request-id',
  'posthog-attempt',
  'posthog-request-timestamp',
];

const recorded: WireRequest[] = [];
const malformed: string[] = [];
let server: TestServer;

beforeAll(async () => {
  server = await startServer((req, res) => {
    const headers: Record<string, string> = {};
    for (const name of wireHeaders) {
      let v = req.headers[name];
      if (!v) continue;
      if (name === 'posthog-request-id') {
        if (!UUID.test(v)) malformed.push(`${name}: ${v}`);
        v = '<uuid>';
      } else if (name === 'user-agent' || name === 'posthog-sdk-info') {
        if (!SDK.test(v)) malformed.push(`${name}: ${v}`);
        v = '<sdk>';
      }
      headers[name] = v;
    }
    recorded.push({ method: req.method, url: req.path, headers, body: req.body });
    if (req.path.endsWith('/batch/')) {
      res.writeHead(200).end('{"status":1}');
      return;
    }
    const batch = (JSON.parse(req.body) as { batch: { uuid: string }[] }).batch;
    const results = Object.fromEntries(batch.map((e) => [e.uuid, { result: 'ok' }]));
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ results }));
  });
});

afterAll(() => server.close());

type Send = (p: PostHogProvider) => Promise<void>;

const ctx = {};

const trackMinimal: Send = (p) =>
  p.track({
    messageId: 'msg-2',
    timestamp: wireTime,
    eventName: 'Session Started',
    userId: '',
    anonymousId: 'anon-1',
    properties: {},
    context: ctx,
  });

const batch: Send = async (p) => {
  for (const [i, name] of ['First', 'Second', 'Third'].entries()) {
    await p.track({
      messageId: `batch-${name}`,
      timestamp: new Date(wireTime.getTime() + i),
      eventName: name,
      properties: { index: i },
      userId: 'user-1',
      anonymousId: '',
      context: ctx,
    });
  }
};

function cases(url: string): [string, Partial<PostHogConfig>, Send][] {
  return [
    [
      'track_all_types',
      {},
      (p) =>
        p.track({
          messageId: 'msg-1',
          timestamp: wireTime,
          eventName: 'Product Viewed',
          properties: wireProperties(),
          userId: 'user-42',
          anonymousId: 'anon-99',
          context: wireContext(),
        }),
    ],
    ['track_minimal', {}, trackMinimal],
    [
      'track_uuid_message_id',
      {},
      (p) =>
        p.track({
          messageId: '0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6',
          timestamp: wireTime,
          eventName: 'Signed Up',
          userId: 'user-1',
          anonymousId: '',
          properties: {},
          context: ctx,
        }),
    ],
    ['track_batch', {}, batch],
    [
      'identify',
      {},
      (p) =>
        p.identify({
          messageId: 'msg-3',
          timestamp: wireTime,
          userId: 'user-42',
          anonymousId: 'anon-99',
          traits: { plan: 'pro', seats: 5 },
          context: wireContext(),
        }),
    ],
    [
      'identify_no_traits',
      {},
      (p) =>
        p.identify({
          messageId: 'msg-4',
          timestamp: wireTime,
          userId: 'user-42',
          anonymousId: '',
          traits: {},
          context: ctx,
        }),
    ],
    [
      'group',
      {},
      (p) =>
        p.group({
          messageId: 'msg-5',
          timestamp: wireTime,
          userId: 'user-42',
          anonymousId: '',
          groupId: 'acme-corp',
          traits: { industry: 'retail', employees: 250 },
          context: ctx,
        }),
    ],
    [
      'group_without_user',
      { groupType: 'team' },
      (p) =>
        p.group({
          messageId: 'msg-6',
          timestamp: wireTime,
          userId: '',
          anonymousId: '',
          groupId: 'blue',
          traits: {},
          context: ctx,
        }),
    ],
    [
      'page',
      {},
      (p) =>
        p.page({
          messageId: 'msg-7',
          timestamp: wireTime,
          userId: '',
          anonymousId: 'anon-99',
          name: 'Pricing',
          properties: {
            url: 'https://shop.example/pricing?plan=pro',
            path: '/pricing',
            title: 'Pricing',
          },
          context: ctx,
        }),
    ],
    [
      'alias',
      {},
      (p) =>
        p.alias({
          messageId: 'msg-8',
          timestamp: wireTime,
          userId: 'user-new',
          previousId: 'anon-old',
          context: { locale: 'de-DE' },
        }),
    ],
    [
      'calls_in_order',
      {},
      async (p) => {
        await p.alias({
          messageId: 'msg-9',
          timestamp: wireTime,
          userId: 'u2',
          previousId: 'u1',
          context: ctx,
        });
        await trackMinimal(p);
        await p.identify({
          messageId: 'msg-10',
          timestamp: wireTime,
          userId: 'u2',
          anonymousId: '',
          traits: {},
          context: ctx,
        });
      },
    ],
    ['batch_size', { batchSize: 2 }, batch],
    ['host_with_path', { host: `${url}/ingest/` }, trackMinimal],
    [
      'legacy_batch',
      { api: 'batch' },
      async (p) => {
        await trackMinimal(p);
        await p.identify({
          messageId: 'msg-11',
          timestamp: wireTime,
          userId: 'u1',
          anonymousId: '',
          traits: { plan: 'pro' },
          context: ctx,
        });
      },
    ],
  ];
}

// normalize makes -0 equal to 0, so a body compares by value.
function normalize(v: unknown): unknown {
  if (typeof v === 'number') return Object.is(v, -0) ? 0 : v;
  if (Array.isArray(v)) return v.map(normalize);
  if (v && typeof v === 'object') {
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, normalize(x)]));
  }
  return v;
}

function lowerKeys(h: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(h).map(([k, v]) => [k.toLowerCase(), v]));
}

describe('wire parity with the Go provider', () => {
  it('covers every recorded case', () => {
    expect(
      cases('http://x')
        .map(([name]) => name)
        .sort(),
    ).toEqual(Object.keys(golden).sort());
  });

  it.each(cases('placeholder').map(([name]) => name))('%s', async (name) => {
    const [, edit, send] = cases(server.url).find(([n]) => n === name)!;
    const p = new PostHogProvider({
      apiKey: 'phc_wire',
      host: server.url,
      batchSize: 1000,
      flushIntervalMs: 0,
      ...edit,
    });
    p.now = () => wireNow;
    recorded.length = 0;
    await send(p);
    await p.shutdown();

    const want = golden[name];
    expect(recorded.map((r) => `${r.method} ${r.url}`)).toEqual(
      want.map((r) => `${r.method} ${r.url}`),
    );
    for (const [i, got] of recorded.entries()) {
      expect(got.headers).toEqual(lowerKeys(want[i].headers));
      expect(normalize(JSON.parse(got.body))).toEqual(normalize(JSON.parse(want[i].body)));
      // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
      if (want[i].body.includes('\\u2028')) expect(got.body).toContain('\\u2028\\u2029');
      if (want[i].body.includes('<a href')) expect(got.body).toContain('<a href=\\"x\\">&</a>');
    }
    expect(malformed).toEqual([]);
  });
});
