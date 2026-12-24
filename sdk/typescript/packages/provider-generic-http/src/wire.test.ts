// The requests match the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/generic-http/testdata/wire_bodies.json (provider/generic-http/wire_golden_test.go
// builds the same inputs). Change both together.
//
// Method, path, query, the contract's headers and token request bodies are compared exactly.
// JSON bodies are compared by value: Go writes object keys sorted, and JavaScript numbers
// can't hold 9007199254740993 or write -0, so the same value can be spelled differently.
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { MessageContext } from '@dejanradmanovic/event-spec-api';
import { GenericHttpProvider } from './provider';
import type { GenericHttpConfig } from './config';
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
      new URL('../../../../../provider/generic-http/testdata/wire_bodies.json', import.meta.url),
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
  };
}

function wireContext(): MessageContext {
  return {
    library: { name: 'event-spec', version: '1.0.0' },
    app: { name: 'Shop', build: '42' },
    device: { model: 'Pixel 9' },
    os: { name: 'Android', version: '15' },
    network: { wifi: true },
    screen: { width: 1080, height: 2400 },
    locale: 'en-US',
    timezone: 'Europe/Belgrade',
    userAgent: 'UA/1.0',
    ipAddress: '1.2.3.4',
    extra: { session_id: 'sess-abc', flags: { dark: true } },
  };
}

// Headers fetch adds on its own; Go's client sends its own equivalents, which the recording
// leaves out.
const fetchHeaders = new Set([
  'accept-language',
  'sec-fetch-mode',
  'user-agent',
  'accept-encoding',
  'content-length',
  'host',
  'connection',
]);

const recorded: WireRequest[] = [];
let server: TestServer;

beforeAll(async () => {
  server = await startServer((req, res) => {
    const headers: Record<string, string> = {};
    for (const [k, v] of Object.entries(req.headers)) {
      if (fetchHeaders.has(k) || (k === 'accept' && v === '*/*')) continue;
      headers[k] = v;
    }
    recorded.push({
      method: req.method,
      url: req.query ? `${req.path}?${req.query}` : req.path,
      headers,
      body: req.body,
    });
    if (req.path === '/oauth/token') {
      res
        .writeHead(200, { 'Content-Type': 'application/json' })
        .end(
          '{"access_token":"access-1","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-2"}',
        );
      return;
    }
    res.writeHead(200).end();
  });
});

afterAll(() => server.close());

type Send = (p: GenericHttpProvider) => Promise<void>;

const empty = { messageId: '', userId: '', anonymousId: '', context: {} };

const trackAll: Send = (p) =>
  p.track({
    messageId: 'msg-1',
    timestamp: wireTime,
    eventName: 'Product Viewed',
    properties: wireProperties(),
    userId: 'user-42',
    anonymousId: 'anon-99',
    context: wireContext(),
  });
const trackMinimal: Send = (p) =>
  p.track({
    ...empty,
    messageId: 'msg-2',
    timestamp: wireTime,
    eventName: 'Session Started',
    anonymousId: 'anon-1',
    properties: {},
  });

function cases(url: string): [string, Partial<GenericHttpConfig>, Send][] {
  return [
    ['track_all_types', {}, trackAll],
    ['track_minimal', {}, trackMinimal],
    [
      'track_batch',
      {},
      async (p) => {
        for (const [i, name] of ['First', 'Second', 'Third'].entries()) {
          await p.track({
            ...empty,
            messageId: `batch-${name}`,
            timestamp: new Date(wireTime.getTime() + i),
            eventName: name,
            properties: { index: i },
            userId: 'user-1',
          });
        }
      },
    ],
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
          ...empty,
          messageId: 'msg-4',
          timestamp: wireTime,
          userId: 'user-42',
          traits: {},
        }),
    ],
    [
      'group',
      {},
      (p) =>
        p.group({
          ...empty,
          messageId: 'msg-5',
          timestamp: wireTime,
          userId: 'user-42',
          groupId: 'acme-corp',
          traits: { industry: 'retail', employees: 250 },
        }),
    ],
    [
      'page',
      {},
      (p) =>
        p.page({
          ...empty,
          messageId: 'msg-6',
          timestamp: wireTime,
          anonymousId: 'anon-99',
          name: 'Pricing',
          properties: { path: '/pricing' },
        }),
    ],
    [
      'alias',
      {},
      (p) =>
        p.alias({
          messageId: 'msg-7',
          timestamp: wireTime,
          userId: 'user-new',
          previousId: 'anon-old',
          context: { locale: 'de-DE' },
        }),
    ],
    [
      'flush_several_operations',
      {},
      async (p) => {
        await p.alias({
          messageId: 'msg-8',
          timestamp: wireTime,
          userId: 'u2',
          previousId: 'u1',
          context: {},
        });
        await trackMinimal(p);
        await p.identify({
          ...empty,
          messageId: 'msg-9',
          timestamp: wireTime,
          userId: 'u2',
          traits: {},
        });
      },
    ],
    [
      'endpoints_overridden',
      {
        baseUrl: `${url}/api?tenant=acme`,
        endpoints: { track: '/v1/track/custom', alias: `${url}/elsewhere/merge?v=2` },
      },
      async (p) => {
        await trackMinimal(p);
        await p.identify({
          ...empty,
          messageId: 'msg-10',
          timestamp: wireTime,
          userId: 'u1',
          traits: {},
        });
        await p.alias({
          messageId: 'msg-11',
          timestamp: wireTime,
          userId: 'u2',
          previousId: 'u1',
          context: {},
        });
      },
    ],
    [
      'put_headers_api_key',
      { method: 'PUT', apiKey: 'wire-key', headers: { 'X-Tenant': 'acme', 'X-Source': 'web' } },
      trackMinimal,
    ],
    [
      'single_event',
      { singleEvent: true },
      async (p) => {
        await trackMinimal(p);
        await p.track({
          ...empty,
          messageId: 'msg-12',
          timestamp: wireTime,
          eventName: 'Second',
          userId: 'u1',
          properties: {},
        });
      },
    ],
    [
      'oauth2_client_credentials',
      {
        auth: {
          tokenUrl: `${url}/oauth/token`,
          clientId: 'client-1',
          clientSecret: 'secret-1',
          scopes: ['events:write'],
          params: { audience: 'collector' },
        },
      },
      trackMinimal,
    ],
    [
      'oauth2_client_credentials_post',
      {
        auth: {
          tokenUrl: `${url}/oauth/token`,
          clientId: 'client-1',
          clientSecret: 'secret-1',
          clientAuth: 'post',
        },
      },
      trackMinimal,
    ],
    [
      'oauth2_refresh_token',
      {
        auth: {
          tokenUrl: `${url}/oauth/token`,
          grantType: 'refresh_token',
          clientId: 'client-1',
          refreshToken: 'refresh-1',
        },
      },
      trackMinimal,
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
    const p = new GenericHttpProvider({
      baseUrl: server.url,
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
      if (want[i].headers['Content-Type'] === 'application/json') {
        expect(normalize(JSON.parse(got.body))).toEqual(normalize(JSON.parse(want[i].body)));
        // Strings are written as Go writes them: U+2028 and U+2029 escaped, HTML as is.
        if (want[i].body.includes('\\u2028')) expect(got.body).toContain('\\u2028\\u2029');
        if (want[i].body.includes('<a href')) expect(got.body).toContain('<a href=\\"x\\">&</a>');
      } else {
        expect(got.body).toBe(want[i].body);
      }
    }
  });
});
