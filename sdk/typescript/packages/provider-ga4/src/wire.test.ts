// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/ga4/testdata/wire_bodies.json (provider/ga4/wire_golden_test.go builds the same
// inputs). Change both together.
//
// Method, URL with its query, and the Content-Type header are compared exactly. The body is
// compared by value: Go writes some keys in another order, and JavaScript numbers can't
// hold 9007199254740993. A value sent as JSON is a string, so it is compared exactly.
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { GA4Provider } from './provider';
import type { GA4Config } from './config';
import { MAX_EVENTS_PER_REQUEST } from './config';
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
      new URL('../../../../../provider/ga4/testdata/wire_bodies.json', import.meta.url),
    ),
    'utf8',
  ),
) as Record<string, WireRequest[]>;

const wireTime = new Date('2026-01-01T12:00:00.123Z');
const at = (i: number) => new Date(wireTime.getTime() + i);

const recorded: WireRequest[] = [];
let server: TestServer;

beforeAll(async () => {
  server = await startServer((req, res) => {
    const headers: Record<string, string> = {};
    if (req.headers['content-type']) headers['content-type'] = req.headers['content-type'];
    recorded.push({
      method: req.method,
      url: req.query ? `${req.path}?${req.query}` : req.path,
      headers,
      body: req.body,
    });
    if (req.path.startsWith('/debug/') || req.path.startsWith('/ga/debug/')) {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end('{"validationMessages":[]}');
      return;
    }
    res.writeHead(204).end();
  });
});

afterAll(() => server.close());

type Send = (p: GA4Provider) => Promise<void>;

const track = (p: GA4Provider, i: number, name: string, userId: string, anonymousId: string) =>
  p.track({
    messageId: `m-${i}`,
    timestamp: at(i),
    eventName: name,
    properties: { index: i },
    userId,
    anonymousId,
    context: {},
  });

const ping: Send = (p) =>
  p.track({
    messageId: 'm',
    timestamp: wireTime,
    eventName: 'session_ping',
    properties: {},
    userId: '',
    anonymousId: 'client-1',
    context: {},
  });

function cases(url: string): [string, Partial<GA4Config>, Send][] {
  return [
    [
      'track_all_types',
      {},
      (p) =>
        p.track({
          messageId: 'm',
          timestamp: wireTime,
          eventName: 'view_item',
          userId: 'user-42',
          anonymousId: 'client-99',
          properties: {
            string: 'signup',
            int: 3,
            big: 9007199254740993,
            whole: 3.0,
            fraction: 9.5,
            tenth: 0.1,
            huge: 1e21,
            tiny: 1e-7,
            yes: true,
            no: false,
            none: null,
            html: '<a href="x">&</a>',
            unicode: 'é😀',
            items: [
              { item_id: 'SKU-1', price: 9.99, quantity: 2, gone: null },
              { item_id: 'SKU-2' },
            ],
          },
          context: { ipAddress: '1.2.3.4', locale: 'en-US' },
        }),
    ],
    [
      'track_nested',
      {},
      (p) =>
        p.track({
          messageId: 'm',
          timestamp: wireTime,
          eventName: 'purchase',
          userId: '',
          anonymousId: 'client-1',
          properties: {
            shipping_address: { zip: '11000', city: 'Beograd é', line: '<a & "b">', none: null },
            tags: ['gift', 2, 2.5, true, null],
            deep: { a: { b: [{ c: 1 }] } },
            empty_object: {},
            empty_list: [],
            items: [{ item_id: 'SKU-1', dims: { w: 2, h: 1.5 }, colors: ['red'] }],
          },
          context: {},
        }),
    ],
    [
      'identify_converted_traits',
      {},
      async (p) => {
        await p.identify({
          messageId: 'm',
          timestamp: wireTime,
          userId: 'user-1',
          anonymousId: '',
          traits: { opt_in: true, opt_out: false, tags: ['a', 'b'], geo: { cc: 'RS' } },
          context: {},
        });
        await track(p, 0, 'after', 'user-1', 'client-1');
      },
    ],
    [
      'analytics_360',
      { analytics360: true },
      (p) =>
        p.track({
          messageId: 'm',
          timestamp: wireTime,
          eventName: 'long_value',
          userId: '',
          anonymousId: 'client-1',
          properties: { notes: ['n'.repeat(150)] },
          context: {},
        }),
    ],
    ['track_minimal', {}, ping],
    [
      'page',
      {},
      (p) =>
        p.page({
          messageId: 'm',
          timestamp: wireTime,
          userId: '',
          anonymousId: 'client-1',
          name: 'Pricing',
          properties: {
            url: 'https://shop.example/pricing?plan=pro',
            referrer: 'https://example.com/',
            title: 'Ignored for the name',
            path: '/pricing',
          },
          context: {},
        }),
    ],
    [
      'page_unnamed',
      {},
      (p) =>
        p.page({
          messageId: 'm',
          timestamp: wireTime,
          userId: '',
          anonymousId: 'client-1',
          name: '',
          properties: {},
          context: {},
        }),
    ],
    [
      'identify_then_track',
      {},
      async (p) => {
        await track(p, 0, 'before', 'user-1', 'client-1');
        await p.identify({
          messageId: 'm',
          timestamp: wireTime,
          userId: 'user-1',
          anonymousId: '',
          traits: { plan: 'pro', seats: 5, none: null },
          context: {},
        });
        await p.identify({
          messageId: 'm',
          timestamp: wireTime,
          userId: 'user-1',
          anonymousId: '',
          traits: { plan: 'team' },
          context: {},
        });
        await track(p, 1, 'after', 'user-1', 'client-1');
      },
    ],
    [
      'identify_anonymous',
      {},
      async (p) => {
        await p.identify({
          messageId: 'm',
          timestamp: wireTime,
          userId: '',
          anonymousId: 'client-7',
          traits: { theme: 'dark' },
          context: {},
        });
        await track(p, 0, 'themed', '', 'client-7');
      },
    ],
    [
      'batch_by_user',
      {},
      async (p) => {
        for (const [i, id] of [
          'client-a',
          'client-b',
          'client-a',
          'client-b',
          'client-a',
        ].entries()) {
          await track(p, i, 'step', '', id);
        }
      },
    ],
    [
      'batch_size',
      { batchSize: 2 },
      async (p) => {
        for (let i = 0; i < 3; i++) await track(p, i, 'step', '', 'client-1');
      },
    ],
    [
      'batch_max_events',
      {},
      async (p) => {
        for (let i = 0; i <= MAX_EVENTS_PER_REQUEST; i++) await track(p, i, 'step', '', 'client-1');
      },
    ],
    [
      'app_stream',
      { measurementId: '', firebaseAppId: '1:123:android:abc' },
      (p) =>
        p.track({
          messageId: 'm',
          timestamp: wireTime,
          eventName: 'screen_view',
          userId: 'user-1',
          anonymousId: '0123456789abcdef0123456789abcdef',
          properties: { screen_name: 'Home' },
          context: {},
        }),
    ],
    ['debug', { debug: true }, ping],
    ['proxy_with_path', { proxyUrl: `${url}/ga/` }, ping],
  ];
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
    const p = new GA4Provider({
      apiKey: 'secret-wire',
      measurementId: 'G-WIRE',
      batchSize: 1000,
      flushIntervalMs: 0,
      proxyMode: 'reverse_proxy',
      proxyUrl: server.url,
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
      expect(got.headers).toEqual({ 'content-type': want[i].headers['Content-Type'] });
      expect(JSON.parse(got.body)).toEqual(JSON.parse(want[i].body));
    }
  });
});
