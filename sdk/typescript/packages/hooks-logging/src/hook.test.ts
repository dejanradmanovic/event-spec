import { describe, it, expect } from 'vitest';
import {
  Client,
  EventDroppedError,
  NoopProvider,
  SamplingHook,
  UnimplementedHook,
} from '@dejanradmanovic/event-spec-api';
import type {
  EventEnvelope,
  HookContext,
  ProviderMetadata,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import { LoggingHook } from './index';
import type { StructuredLogger } from './index';

interface Line {
  level: 'debug' | 'info' | 'warn' | 'error';
  message: string;
  fields: Record<string, unknown>;
}

function recordingLogger(): StructuredLogger & { lines: Line[] } {
  const lines: Line[] = [];
  const at = (level: Line['level']) => (message: string, fields: Record<string, unknown>) => {
    lines.push({ level, message, fields });
  };
  return { lines, debug: at('debug'), info: at('info'), warn: at('warn'), error: at('error') };
}

class FailingProvider extends NoopProvider {
  override metadata(): ProviderMetadata {
    return { ...super.metadata(), name: 'failing' };
  }

  override async track(_msg: TrackMessage): Promise<void> {
    throw new Error('backend down');
  }
}

const TRACE_ID = /^[0-9a-f]{32}$/;

function trackProductViewed(client: Client) {
  return client.withTransaction({ userId: 'user-1', anonymousId: 'anon-1' }).trackDetailed({
    name: 'Product Viewed',
    properties: { product_id: 'SKU-1', email: 'a@example.com' },
  });
}

const byMessage = (lines: Line[], message: string) => lines.filter((l) => l.message === message);

describe('LoggingHook', () => {
  it('logs the dispatch and each delivery, joined by one trace ID', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger })],
    });
    await trackProductViewed(client);

    expect(logger.lines).toHaveLength(2);
    const [dispatch, delivered] = logger.lines;
    expect(dispatch.level).toBe('info');
    expect(dispatch.message).toBe('analytics event');
    expect(dispatch.fields).toEqual({
      event: 'Product Viewed',
      operation: 'track',
      user_id: 'user-1',
      anonymous_id: 'anon-1',
      properties: ['email', 'product_id'],
      trace_id: expect.stringMatching(TRACE_ID),
    });

    expect(delivered.level).toBe('info');
    expect(delivered.message).toBe('analytics event delivered');
    expect(delivered.fields).toEqual({
      event: 'Product Viewed',
      operation: 'track',
      provider: 'noop',
      outcome: 'delivered',
      latency_ms: expect.any(Number),
      trace_id: dispatch.fields.trace_id,
    });
    expect(delivered.fields.latency_ms).toBeGreaterThanOrEqual(0);
  });

  it('logs a provider failure at error level with the error', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider(), new FailingProvider()],
      hooks: [new LoggingHook({ logger })],
    });
    await trackProductViewed(client);

    const [failed] = byMessage(logger.lines, 'analytics event failed');
    expect(failed.level).toBe('error');
    expect(failed.fields).toMatchObject({
      provider: 'failing',
      outcome: 'failed',
      error: 'backend down',
      latency_ms: expect.any(Number),
    });
    const traceIds = new Set(logger.lines.map((l) => l.fields.trace_id));
    expect(logger.lines).toHaveLength(3);
    expect(traceIds.size).toBe(1);
  });

  it('gives each call its own trace ID', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger })],
    });
    await trackProductViewed(client);
    await trackProductViewed(client);
    const ids = byMessage(logger.lines, 'analytics event').map((l) => l.fields.trace_id);
    expect(new Set(ids).size).toBe(2);
  });

  it('logs property values only when asked to', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger, propertyValues: true })],
    });
    await trackProductViewed(client);
    expect(logger.lines[0].fields.properties).toEqual({
      product_id: 'SKU-1',
      email: 'a@example.com',
    });
  });

  it('uses the trace ID from traceId, and generates one when it returns nothing', async () => {
    let active: string | undefined = '4bf92f3577b34da6a3ce929d0e0e4736';
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger, traceId: () => active })],
    });

    await client.track({ name: 'Clicked' });
    expect(logger.lines.map((l) => l.fields.trace_id)).toEqual([active, active]);

    logger.lines.length = 0;
    active = undefined;
    await client.track({ name: 'Clicked' });
    const [dispatch, delivered] = logger.lines;
    expect(dispatch.fields.trace_id).toMatch(TRACE_ID);
    expect(delivered.fields.trace_id).toBe(dispatch.fields.trace_id);
  });

  it('logs successes at the configured level and failures always at error', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider(), new FailingProvider()],
      hooks: [new LoggingHook({ logger, level: 'debug' })],
    });
    await trackProductViewed(client);
    expect(Object.fromEntries(logger.lines.map((l) => [l.message, l.level]))).toEqual({
      'analytics event': 'debug',
      'analytics event delivered': 'debug',
      'analytics event failed': 'error',
    });
  });

  it('logs identify with trait names', async () => {
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger })],
    });
    await client.identify('user-1', { plan: 'pro' });
    expect(logger.lines[0].fields).toMatchObject({
      event: '$identify',
      operation: 'identify',
      properties: ['plan'],
    });
  });

  it('defaults to console', () => {
    expect(() => new LoggingHook()).not.toThrow();
  });

  describe('with sampling', () => {
    const dropAll = () => new SamplingHook(() => ({ strategy: 'random', rate: 0 }));

    it('logs nothing for an event dropped before it', async () => {
      const logger = recordingLogger();
      const client = new Client({
        providers: [new NoopProvider()],
        hooks: [dropAll(), new LoggingHook({ logger })],
      });
      const result = await trackProductViewed(client);
      expect(result.dropped).toBe(true);
      expect(logger.lines).toEqual([]);
    });

    it('logs the dispatch and the drop for an event dropped after it, never a failure', async () => {
      const logger = recordingLogger();
      const client = new Client({
        providers: [new NoopProvider()],
        hooks: [new LoggingHook({ logger }), dropAll()],
      });
      const result = await trackProductViewed(client);
      expect(result).toMatchObject({ dropped: true, dropReason: 'sampling policy' });
      expect(logger.lines.map((l) => l.message)).toEqual([
        'analytics event',
        'analytics event dropped',
      ]);
      const [dispatch, dropped] = logger.lines;
      expect(dropped.level).toBe('info');
      expect(dropped.fields).toEqual({
        event: 'Product Viewed',
        operation: 'track',
        outcome: 'dropped',
        drop_reason: 'sampling policy',
        trace_id: dispatch.fields.trace_id,
      });
    });
  });

  describe('with a hook that drops the event', () => {
    class Dropper extends UnimplementedHook {
      constructor(private readonly reason?: string) {
        super();
      }

      override async before(): Promise<EventEnvelope | null> {
        throw new EventDroppedError(this.reason);
      }
    }

    it('logs the drop without a reason when the hook gives none', async () => {
      const logger = recordingLogger();
      const client = new Client({
        providers: [new NoopProvider()],
        hooks: [new LoggingHook({ logger }), new Dropper()],
      });
      await client.identify('user-1', {});
      const [dispatch, dropped] = logger.lines;
      expect(dropped.message).toBe('analytics event dropped');
      expect(dropped.fields).toEqual({
        event: '$identify',
        operation: 'identify',
        outcome: 'dropped',
        trace_id: dispatch.fields.trace_id,
      });
    });

    it('logs no drop line for an error that is not a drop', async () => {
      class Failer extends UnimplementedHook {
        override async before(): Promise<EventEnvelope | null> {
          throw new Error('invalid event');
        }
      }
      const logger = recordingLogger();
      const client = new Client({
        providers: [new NoopProvider()],
        hooks: [new LoggingHook({ logger }), new Failer()],
      });
      await expect(trackProductViewed(client)).rejects.toThrow('invalid event');
      expect(logger.lines.map((l) => l.message)).toEqual(['analytics event']);
    });
  });

  it('passes the event on unchanged and keeps earlier hooks metadata', async () => {
    let seen: EventEnvelope | undefined;
    class Tagger extends UnimplementedHook {
      override async before(hc: HookContext): Promise<EventEnvelope | null> {
        const env = hc.message as EventEnvelope;
        return { ...env, metadata: { consent: 'granted' } };
      }
    }
    class Recorder extends UnimplementedHook {
      override async before(hc: HookContext): Promise<EventEnvelope | null> {
        seen = hc.message as EventEnvelope;
        return null;
      }
    }
    const props = { product_id: 'SKU-1' };
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new Tagger(), new LoggingHook({ logger: recordingLogger() }), new Recorder()],
    });
    await client.track({ name: 'Clicked', properties: props });

    expect(seen?.eventName).toBe('Clicked');
    expect(seen?.properties).toEqual({ product_id: 'SKU-1' });
    expect(seen?.metadata?.consent).toBe('granted');
    expect(props).toEqual({ product_id: 'SKU-1' });
  });

  it('writes provider lines without latency or a made-up trace ID when a later hook drops its metadata', async () => {
    class Replacer extends UnimplementedHook {
      override async before(hc: HookContext): Promise<EventEnvelope | null> {
        const env = hc.message as EventEnvelope;
        return { eventName: env.eventName, properties: env.properties, context: env.context };
      }
    }
    const logger = recordingLogger();
    const client = new Client({
      providers: [new NoopProvider()],
      hooks: [new LoggingHook({ logger }), new Replacer()],
    });
    await client.track({ name: 'Clicked' });
    const [delivered] = byMessage(logger.lines, 'analytics event delivered');
    expect(delivered.fields).not.toHaveProperty('trace_id');
    expect(delivered.fields).not.toHaveProperty('latency_ms');
  });

  it('never throws from error(), even if the logger does', async () => {
    const logger = recordingLogger();
    logger.error = () => {
      throw new Error('logger broken');
    };
    const client = new Client({
      providers: [new FailingProvider()],
      hooks: [new LoggingHook({ logger })],
    });
    const result = await client.trackDetailed({ name: 'Clicked' });
    expect(result.failed.map((r) => r.providerName)).toEqual(['failing']);
  });

  it('keeps lines of concurrent calls apart', async () => {
    const logger = recordingLogger();
    const providers = [new NoopProvider(), new NoopProvider(), new FailingProvider()];
    const client = new Client({ providers, hooks: [new LoggingHook({ logger })] });
    await Promise.all(Array.from({ length: 20 }, () => trackProductViewed(client)));

    const perTrace = new Map<unknown, number>();
    for (const l of logger.lines)
      perTrace.set(l.fields.trace_id, (perTrace.get(l.fields.trace_id) ?? 0) + 1);
    expect(perTrace.size).toBe(20);
    for (const n of perTrace.values()) expect(n).toBe(1 + providers.length);
  });
});
