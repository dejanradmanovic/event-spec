// The request's context matches the Go provider's.
//
// The Go provider records its requests for the inputs below in
// provider/event-spec/testdata/wire_bodies.json (provider/event-spec/wire_golden_test.go builds
// the same inputs). Change both together. Only the context's attributes are compared here.
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { MessageContext } from '@event-spec/api';
import { EventSpecProvider } from './index';

const golden = JSON.parse(
  readFileSync(
    fileURLToPath(
      new URL('../../../../../provider/event-spec/testdata/wire_bodies.json', import.meta.url),
    ),
    'utf8',
  ),
) as Record<string, { events: { type: string; context: { attributes?: unknown } }[] }>;

const wireTime = new Date('2026-01-01T12:00:00.123Z');

function wireContext(): MessageContext {
  return {
    ipAddress: '1.2.3.4',
    userAgent: 'UA/1.0',
    locale: 'en-US',
    timezone: 'Europe/Belgrade',
    library: { name: 'event-spec', version: '1.0.0' },
    app: { name: 'Shop', version: '2.1.0', build: '210' },
    device: { model: 'Pixel 9', manufacturer: 'Google' },
    os: { name: 'Android', version: '16' },
    network: { wifi: true, carrier: 'Telenor' },
    screen: { width: 1080, height: 2400, density: 2.75 },
    extra: {
      session_id: 'sess-abc',
      build: 42,
      beta: true,
      flags: { dark: true },
      ids: [1, 2],
      none: null,
    },
  };
}

function capture(): { provider: EventSpecProvider; bodies: Record<string, unknown>[] } {
  const bodies: Record<string, unknown>[] = [];
  const provider = new EventSpecProvider({
    baseURL: 'https://relay.example.com',
    apiKey: 'k',
    source: 'android-app',
    retryConfig: { maxRetries: 0 },
    fetch: async (_input, init) => {
      bodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>);
      return new Response(null, { status: 202 });
    },
  });
  return { provider, bodies };
}

describe('wire parity with the Go provider', () => {
  const sends: Record<string, (p: EventSpecProvider) => Promise<void>> = {
    track: (p) =>
      p.track({
        messageId: 'm1',
        timestamp: wireTime,
        eventName: 'Button Clicked',
        properties: {},
        userId: 'user-42',
        anonymousId: 'anon-99',
        context: wireContext(),
      }),
    track_bare: (p) =>
      p.track({
        messageId: 'm2',
        timestamp: new Date(wireTime.getTime() + 1000),
        eventName: 'Bare',
        properties: {},
        userId: '',
        anonymousId: '',
        context: {},
      }),
    identify: (p) =>
      p.identify({
        messageId: 'm3',
        timestamp: wireTime,
        userId: 'user-1',
        anonymousId: 'anon-1',
        traits: {},
        context: wireContext(),
      }),
    group: (p) =>
      p.group({
        messageId: 'm4',
        timestamp: wireTime,
        userId: 'user-1',
        anonymousId: 'anon-1',
        groupId: 'acme-corp',
        traits: {},
        context: wireContext(),
      }),
    page: (p) =>
      p.page({
        messageId: 'm5',
        timestamp: wireTime,
        userId: '',
        anonymousId: 'anon-1',
        name: 'Home',
        properties: {},
        context: wireContext(),
      }),
  };

  for (const [name, send] of Object.entries(sends)) {
    it(`sends the same context attributes for ${name}`, async () => {
      const { provider, bodies } = capture();
      await send(provider);
      await provider.shutdown();
      expect(bodies).toHaveLength(2); // the batch, then the flush
      const { events } = bodies[0] as (typeof golden)[string];
      const want = golden[name]!.events[0]!;
      expect(events).toHaveLength(1);
      expect(events[0]!.type).toBe(want.type);
      expect(events[0]!.context.attributes).toEqual(want.context.attributes);
    });
  }
});
