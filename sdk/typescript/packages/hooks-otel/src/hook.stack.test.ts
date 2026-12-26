// The hook under the browser's context manager, StackContextManager, which doesn't keep the
// active context across an await: the hook's spans must still end, with their outcomes. Its
// own file, as the context manager is global.
import { describe, it, expect, beforeAll, afterAll, beforeEach } from 'vitest';
import { context, trace, SpanStatusCode } from '@opentelemetry/api';
import {
  TracerProvider as SdkTracerProvider,
  InMemorySpanExporter,
  SimpleSpanProcessor,
  StackContextManager,
  type ReadableSpan,
} from '@opentelemetry/sdk-trace';
import {
  Client,
  SamplingHook,
  ValidationHook,
  type Hook,
  type Provider,
  type ProviderMetadata,
} from '@dejanradmanovic/event-spec-api';
import { OtelHook, Attributes } from './index';

const exporter = new InMemorySpanExporter();
const tracerProvider = new SdkTracerProvider({
  spanProcessors: [new SimpleSpanProcessor({ exporter })],
});

beforeAll(() => {
  context.setGlobalContextManager(new StackContextManager().enable());
});
afterAll(() => context.disable());
beforeEach(() => exporter.reset());

// A provider that awaits before it settles, as a real one awaits its request.
class AsyncProvider implements Provider {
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
  async track(): Promise<void> {
    await new Promise((resolve) => setTimeout(resolve, 1));
    if (this.fails) throw new TypeError('backend down');
  }
  async identify(): Promise<void> {}
  async group(): Promise<void> {}
  async page(): Promise<void> {}
  async alias(): Promise<void> {}
  async flush(): Promise<void> {}
  async shutdown(): Promise<void> {}
}

const named = (name: string): ReadableSpan => {
  const spans = exporter.getFinishedSpans();
  const span = spans.find((s) => s.name === name);
  expect(span, `span ${name} in ${spans.map((s) => s.name)}`).toBeDefined();
  return span!;
};
const hook = () => new OtelHook({ tracerProvider });

describe('OtelHook with StackContextManager', () => {
  it('ends the call span and its provider spans, with their outcomes', async () => {
    const client = new Client({
      providers: [new AsyncProvider('ok'), new AsyncProvider('failing', true)],
      hooks: [hook()],
    });
    await client.track({ name: 'Product Viewed' });

    expect(exporter.getFinishedSpans()).toHaveLength(3);
    const call = named('analytics track');
    const ok = named('analytics track ok');
    const failed = named('analytics track failing');
    // The provider spans are children of the call span: they start before the first await.
    expect(ok.parentSpanContext?.spanId).toBe(call.spanContext().spanId);
    expect(failed.parentSpanContext?.spanId).toBe(call.spanContext().spanId);
    expect(ok.attributes[Attributes.OUTCOME]).toBe('delivered');
    expect(failed.attributes).toMatchObject({
      [Attributes.OUTCOME]: 'failed',
      [Attributes.ERROR_TYPE]: 'TypeError',
    });
    expect(failed.status).toEqual({ code: SpanStatusCode.ERROR, message: 'backend down' });
    expect(failed.events.map((e) => e.name)).toEqual(['exception']);
    expect(call.attributes[Attributes.OUTCOME]).toBeUndefined();
  });

  it('records a dropped call as dropped, with the reason', async () => {
    const client = new Client({
      providers: [new AsyncProvider('ok')],
      hooks: [hook(), new SamplingHook(() => ({ strategy: 'random', rate: 0 }))],
    });
    await client.track({ name: 'Clicked' });
    const call = named('analytics track');
    expect(exporter.getFinishedSpans()).toHaveLength(1);
    expect(call.attributes[Attributes.OUTCOME]).toBe('dropped');
    expect(call.attributes[Attributes.DROP_REASON]).toBeTruthy();
  });

  it('records a call a hook rejected as dropped, with the error', async () => {
    const validation = new ValidationHook(() => ({
      eventName: 'Clicked',
      properties: { button: { type: 'string', required: true } },
    }));
    const client = new Client({
      providers: [new AsyncProvider('ok')],
      hooks: [hook(), validation],
    });
    await expect(client.track({ name: 'Clicked', properties: { other: 1 } })).rejects.toThrow();
    const call = named('analytics track');
    expect(call.attributes[Attributes.OUTCOME]).toBe('dropped');
    expect(call.status.code).toBe(SpanStatusCode.UNSET);
  });

  it('keeps the active span the caller set', async () => {
    const client = new Client({ providers: [new AsyncProvider('ok')], hooks: [hook()] });
    const parent = tracerProvider.getTracer('test').startSpan('click');
    await context.with(trace.setSpan(context.active(), parent), () =>
      client.track({ name: 'Clicked' }),
    );
    parent.end();
    expect(named('analytics track').parentSpanContext?.spanId).toBe(parent.spanContext().spanId);
  });
});
