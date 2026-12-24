// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/mixpanel/testdata/wire_bodies.json (provider/mixpanel/wire_golden_test.go builds
// the same inputs). Change both together.
//
// Method, path, query and the Authorization and Content-Type headers are compared exactly.
// A track API body is a form whose data field holds the JSON; forms are compared by their
// fields, since encoders differ on which characters they escape. JSON is compared by value: Go writes object keys sorted, and JavaScript numbers
// can't hold 9007199254740993 or write -0, so the same value can be spelled differently.
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { MessageContext } from '@dejanradmanovic/event-spec-api';
import { MixpanelProvider } from './provider';
import type { MixpanelConfig } from './config';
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
      new URL('../../../../../provider/mixpanel/testdata/wire_bodies.json', import.meta.url),
    ),
    'utf8',
  ),
) as Record<string, WireRequest[]>;

const wireTime = new Date('2026-01-01T12:00:00.123Z');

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
    ip: '9.9.9.9', // a property wins over the context's value
  };
}

function wireContext(): MessageContext {
  return {
    library: { name: 'event-spec', version: '1.0.0' },
    app: { name: 'Shop', version: '2.1.0', build: '42', namespace: 'com.example.shop' },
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
const wireHeaders = ['authorization', 'content-type'];

const recorded: WireRequest[] = [];
let server: TestServer;

beforeAll(async () => {
  server = await startServer((req, res) => {
    const headers: Record<string, string> = {};
    for (const name of wireHeaders) {
      if (req.headers[name]) headers[name] = req.headers[name];
    }
    recorded.push({
      method: req.method,
      url: req.query ? `${req.path}?${req.query}` : req.path,
      headers,
      body: req.body,
    });
    res.writeHead(200, { 'Content-Type': 'application/json' });
    if (req.path.endsWith('/import')) {
      const n = (JSON.parse(req.body) as unknown[]).length;
      res.end(JSON.stringify({ code: 200, num_records_imported: n, status: 'OK' }));
    } else {
      res.end('{"status":1,"error":null}');
    }
  });
});

afterAll(() => server.close());

type Send = (p: MixpanelProvider) => Promise<void>;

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

const signedUp =
  (messageId: string): Send =>
  (p) =>
    p.track({
      messageId,
      timestamp: wireTime,
      eventName: 'Signed Up',
      userId: 'user-1',
      anonymousId: '',
      properties: {},
      context: ctx,
    });

const identify =
  (messageId: string, userId: string, traits: Record<string, unknown> = {}): Send =>
  (p) =>
    p.identify({ messageId, timestamp: wireTime, userId, anonymousId: '', traits, context: ctx });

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

const both =
  (...sends: Send[]): Send =>
  async (p) => {
    for (const s of sends) await s(p);
  };

function cases(url: string): [string, Partial<MixpanelConfig>, Send][] {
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
    ['track_user_only', {}, signedUp('msg-3')],
    ['track_uuid_message_id', {}, signedUp('0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6')],
    ['track_derived_insert_id', {}, signedUp('order:2026/01/01#a-message-id-longer-than-36')],
    [
      'track_insert_ids',
      {},
      both(
        signedUp('abcdefghijklmnopqrstuvwxyz0123456789'),
        signedUp('abcdefghijklmnopqrstuvwxyz0123456789a'),
        signedUp('order:1'),
        signedUp('NULL'),
      ),
    ],
    ['track_batch', {}, batch],
    [
      'identify',
      {},
      (p) =>
        p.identify({
          messageId: 'msg-4',
          timestamp: wireTime,
          userId: 'user-42',
          anonymousId: 'anon-99',
          traits: { plan: 'pro', seats: 5, address: { city: 'Belgrade' } },
          context: wireContext(),
        }),
    ],
    ['identify_no_traits', {}, identify('msg-5', 'user-42')],
    [
      'group',
      {},
      (p) =>
        p.group({
          messageId: 'msg-6',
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
      { groupKey: 'team' },
      (p) =>
        p.group({
          messageId: 'msg-7',
          timestamp: wireTime,
          userId: '',
          anonymousId: 'anon-1',
          groupId: 'blue',
          traits: {},
          context: ctx,
        }),
    ],
    [
      'calls_in_order',
      {},
      both(
        identify('msg-8', 'u1', { plan: 'pro' }),
        trackMinimal,
        (p) =>
          p.group({
            messageId: 'msg-9',
            timestamp: wireTime,
            userId: 'u1',
            anonymousId: '',
            groupId: 'acme',
            traits: {},
            context: ctx,
          }),
        identify('msg-10', 'u2'),
      ),
    ],
    ['batch_size', { batchSize: 2 }, batch],
    ['host_with_path', { host: `${url}/mixpanel/` }, both(trackMinimal, identify('msg-11', 'u1'))],
    [
      'import_all_types',
      { api: 'import' },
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
    ['import_minimal', { api: 'import' }, trackMinimal],
    [
      'import_calls_in_order',
      { api: 'import' },
      both(identify('msg-13', 'u1', { plan: 'pro' }), trackMinimal, (p) =>
        p.group({
          messageId: 'msg-14',
          timestamp: wireTime,
          userId: 'u1',
          anonymousId: '',
          groupId: 'acme',
          traits: {},
          context: ctx,
        }),
      ),
    ],
    // A service account means the import API.
    [
      'service_account',
      {
        serviceAccount: {
          username: 'sa-user.mp-service-account',
          secret: 'sa-secret',
          projectId: '12345',
        },
      },
      both(trackMinimal, identify('msg-12', 'u1')),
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

// payload returns a body's JSON: the body, or for a form its data field.
function payload(body: string, headers: Record<string, string>): string {
  const form = Object.entries(headers).some(
    ([k, v]) => k.toLowerCase() === 'content-type' && v === 'application/x-www-form-urlencoded',
  );
  if (!form) return body;
  const fields = new URLSearchParams(body);
  expect([...fields.keys()]).toEqual(['data']);
  return fields.get('data')!;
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
    const p = new MixpanelProvider({
      apiKey: 'token-wire',
      host: server.url,
      batchSize: 1000,
      flushIntervalMs: 0,
      ...edit,
    });
    recorded.length = 0;
    await send(p);
    await p.shutdown();

    const want = golden[name];
    expect(recorded.map((r) => `${r.method} ${r.url}`)).toEqual(
      want.map((r) => `${r.method} ${r.url}`),
    );
    for (const [i, got] of recorded.entries()) {
      expect(got.headers).toEqual(lowerKeys(want[i].headers));
      const gotJson = payload(got.body, got.headers);
      const wantJson = payload(want[i].body, want[i].headers);
      expect(normalize(JSON.parse(gotJson))).toEqual(normalize(JSON.parse(wantJson)));
      // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
      if (wantJson.includes('\\u2028')) expect(gotJson).toContain('\\u2028\\u2029');
      if (wantJson.includes('<a href')) expect(gotJson).toContain('<a href=\\"x\\">&</a>');
    }
  });
});
