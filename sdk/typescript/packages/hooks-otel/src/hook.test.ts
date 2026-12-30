import { describe, it, expect, beforeAll, afterAll, beforeEach, vi } from 'vitest';
import { context, propagation, trace, SpanKind, SpanStatusCode } from '@opentelemetry/api';
import { AsyncLocalStorageContextManager } from '@opentelemetry/context-async-hooks';
import { W3CTraceContextPropagator } from '@opentelemetry/core';
import {
  TracerProvider as SdkTracerProvider,
  InMemorySpanExporter,
  SimpleSpanProcessor,
  type ReadableSpan,
} from '@opentelemetry/sdk-trace';
import {
  Client,
  EventDroppedError,
  SamplingHook,
  ValidationHook,
  UnimplementedHook,
  type HookContext,
  type Provider,
  type ProviderMetadata,
  type TrackMessage,
  type IdentifyMessage,
  type Hook,
} from '@event-spec/api';
import { EventSpecProvider } from '@event-spec/provider-event-spec';
import { OtelHook, traceContextFetch, Attributes } from './index';

const exporter = new InMemorySpanExporter();
const tracerProvider = new SdkTracerProvider({
  spanProcessors: [new SimpleSpanProcessor({ exporter })],
});
const contextManager = new AsyncLocalStorageContextManager();

beforeAll(() => {
  context.setGlobalContextManager(contextManager.enable());
  propagation.setGlobalPropagator(new W3CTraceContextPropagator());
});

afterAll(() => {
  context.disable();
  propagation.disable();
});

beforeEach(() => exporter.reset());

class TestProvider implements Provider {
  constructor(
    private readonly name: string,
    private readonly fails = false,
  ) {}
  metadata(): ProviderMetadata {
    return {
      name: this.name,
      version: '0.0.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }
  hooks(): Hook[] {
    return [];
  }
  private async outcome(): Promise<void> {
    await Promise.resolve();
    if (this.fails) throw new TypeError('backend down');
  }
  async track(_m: TrackMessage): Promise<void> {
    await this.outcome();
  }
  async identify(_m: IdentifyMessage): Promise<void> {
    await this.outcome();
  }
  async group(): Promise<void> {}
  async page(): Promise<void> {}
  async alias(): Promise<void> {}
  async flush(): Promise<void> {}
  async shutdown(): Promise<void> {}
}

const spans = (): ReadableSpan[] => exporter.getFinishedSpans();
const named = (name: string): ReadableSpan => {
  const span = spans().find((s) => s.name === name);
  expect(span, `span ${name} in ${spans().map((s) => s.name)}`).toBeDefined();
  return span!;
};
const parentOf = (s: ReadableSpan): string | undefined => s.parentSpanContext?.spanId;
const hookWith = (opts = {}): OtelHook => new OtelHook({ tracerProvider, ...opts });

function dropAll() {
  return new SamplingHook(() => ({ strategy: 'random', rate: 0 }));
}

describe('OtelHook', () => {
  it('records a call span under the active span, with a child per provider', async () => {
    const client = new Client({
      providers: [new TestProvider('ok'), new TestProvider('failing', true)],
      hooks: [hookWith()],
    });

    const parent = tracerProvider.getTracer('test').startSpan('request');
    await context.with(trace.setSpan(context.active(), parent), () =>
      client.track({ name: 'Product Viewed' }, { contextOverride: { userId: 'user-1' } }),
    );
    parent.end();

    expect(spans()).toHaveLength(4);
    const call = named('analytics track');
    expect(parentOf(call)).toBe(parent.spanContext().spanId);
    expect(call.kind).toBe(SpanKind.INTERNAL);
    expect(call.attributes).toMatchObject({
      [Attributes.EVENT_NAME]: 'Product Viewed',
      [Attributes.OPERATION]: 'track',
    });
    expect(call.attributes[Attributes.USER_ID]).toBeUndefined();
    expect(call.status.code).toBe(SpanStatusCode.UNSET);

    const ok = named('analytics track ok');
    expect(parentOf(ok)).toBe(call.spanContext().spanId);
    expect(ok.attributes).toMatchObject({
      [Attributes.PROVIDER]: 'ok',
      [Attributes.OUTCOME]: 'delivered',
    });

    const failed = named('analytics track failing');
    expect(parentOf(failed)).toBe(call.spanContext().spanId);
    expect(failed.attributes).toMatchObject({
      [Attributes.OUTCOME]: 'failed',
      [Attributes.ERROR_TYPE]: 'TypeError',
    });
    expect(failed.status).toEqual({ code: SpanStatusCode.ERROR, message: 'backend down' });
    expect(failed.events.map((e) => e.name)).toEqual(['exception']);

    // The call span ends last, after every provider span. Spans are exported as they end;
    // their timestamps can't show this, as the SDK times each span on its own clock.
    expect(
      spans()
        .map((s) => s.name)
        .slice(-2),
    ).toEqual(['analytics track', 'request']);
  });

  it('ends every span when every provider fails', async () => {
    const client = new Client({
      providers: [new TestProvider('a', true), new TestProvider('b', true)],
      hooks: [hookWith()],
    });
    await client.track({ name: 'Clicked' });
    expect(
      spans()
        .map((s) => s.name)
        .sort(),
    ).toEqual(['analytics track', 'analytics track a', 'analytics track b']);
  });

  it('records user.id only when asked to', async () => {
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [hookWith({ userId: true })],
    });
    await client.track({ name: 'Clicked' }, { contextOverride: { userId: 'user-1' } });
    expect(named('analytics track').attributes[Attributes.USER_ID]).toBe('user-1');
  });

  it('traces the other operations', async () => {
    const client = new Client({ providers: [new TestProvider('ok')], hooks: [hookWith()] });
    await client.identify('user-1', { plan: 'pro' });
    expect(named('analytics identify').attributes[Attributes.EVENT_NAME]).toBe('$identify');
    named('analytics identify ok');
  });

  it('records an event dropped after the hook as dropped, not as an error', async () => {
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [hookWith(), dropAll()],
    });
    await expect(client.track({ name: 'Clicked' })).resolves.toBeUndefined();
    expect(spans()).toHaveLength(1);
    const call = spans()[0];
    expect(call.attributes[Attributes.OUTCOME]).toBe('dropped');
    expect(call.attributes[Attributes.DROP_REASON]).toBe('sampling policy');
    expect(call.status.code).toBe(SpanStatusCode.UNSET);
  });

  it('records the reason of a drop a hook throws', async () => {
    class Consent extends UnimplementedHook {
      override async before(): Promise<null> {
        throw new EventDroppedError('no consent');
      }
    }
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [hookWith(), new Consent()],
    });
    await expect(client.track({ name: 'Clicked' })).resolves.toBeUndefined();
    expect(spans()).toHaveLength(1);
    expect(spans()[0].attributes[Attributes.OUTCOME]).toBe('dropped');
    expect(spans()[0].attributes[Attributes.DROP_REASON]).toBe('no consent');
  });

  it('leaves no span for an event dropped before the hook', async () => {
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [dropAll(), hookWith()],
    });
    await expect(client.track({ name: 'Clicked' })).resolves.toBeUndefined();
    expect(spans()).toHaveLength(0);
  });

  it('records an invalid event as dropped', async () => {
    const validation = new ValidationHook(() => ({
      eventName: 'Clicked',
      properties: { button: { type: 'string', required: true } },
    }));
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [hookWith(), validation],
    });
    await expect(client.track({ name: 'Clicked', properties: { other: 1 } })).rejects.toThrow();
    expect(spans()).toHaveLength(1);
    expect(spans()[0].attributes[Attributes.OUTCOME]).toBe('dropped');
    expect(spans()[0].status.code).toBe(SpanStatusCode.UNSET);
  });

  it('ends its own spans when another hook makes its span the active one', async () => {
    const other = tracerProvider.getTracer('other');
    class OtherSpanHook extends UnimplementedHook {
      withCall<T>(_hc: HookContext, run: () => Promise<T>): Promise<T> {
        const span = other.startSpan('other');
        span.end();
        return context.with(trace.setSpan(context.active(), span), run);
      }
      withProvider<T>(_hc: HookContext, run: () => Promise<T>): Promise<T> {
        const span = other.startSpan('other provider');
        span.end();
        return context.with(trace.setSpan(context.active(), span), run);
      }
    }
    const client = new Client({
      providers: [new TestProvider('ok')],
      hooks: [hookWith(), new OtherSpanHook()],
    });
    await client.track({ name: 'Clicked' });
    named('analytics track');
    expect(named('analytics track ok').attributes[Attributes.OUTCOME]).toBe('delivered');
  });

  it('changes nothing without a registered SDK', async () => {
    const received: TrackMessage[] = [];
    class Capture extends TestProvider {
      override async track(m: TrackMessage): Promise<void> {
        received.push(m);
      }
    }
    // No tracerProvider: the global one, a no-op because none is registered.
    const client = new Client({ providers: [new Capture('ok')], hooks: [new OtelHook()] });
    await client.track({ name: 'Clicked', properties: { a: 1 } });
    expect(received).toHaveLength(1);
    expect(received[0].properties).toEqual({ a: 1 });
    expect(spans()).toHaveLength(0);
  });

  it("sends the provider span's trace context with the provider's requests", async () => {
    const globalFetch = vi
      .fn<typeof fetch>()
      .mockResolvedValue(new Response(null, { status: 202 }));
    const provider = new EventSpecProvider({
      baseURL: 'https://events.example.com',
      apiKey: 'key',
      source: 'test',
      batchSize: 1, // sent during the call, not in a later batch
      retryConfig: { maxRetries: 0 },
      fetch: traceContextFetch(globalFetch),
    });
    const client = new Client({ providers: [provider], hooks: [hookWith()] });
    await client.track({ name: 'Clicked' });

    const span = named(`analytics track ${provider.metadata().name}`);
    expect(globalFetch).toHaveBeenCalledTimes(1);
    const init = globalFetch.mock.calls[0][1]!;
    const headers = new Headers(init.headers);
    const { traceId, spanId } = span.spanContext();
    expect(headers.get('traceparent')).toBe(`00-${traceId}-${spanId}-01`);
    expect(headers.get('authorization')).toBe('Bearer key'); // the provider's own headers are kept
  });

  it('traceContextFetch adds nothing outside a trace', async () => {
    const base = vi.fn<typeof fetch>().mockResolvedValue(new Response(null));
    await traceContextFetch(base)('https://example.com', { headers: { a: 'b' } });
    expect(base).toHaveBeenCalledWith('https://example.com', { headers: { a: 'b' } });
  });
});
