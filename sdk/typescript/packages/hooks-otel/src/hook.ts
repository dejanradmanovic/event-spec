import {
  context,
  createContextKey,
  propagation,
  trace,
  SpanKind,
  SpanStatusCode,
  type Span,
  type TracerProvider,
} from '@opentelemetry/api';
import {
  EventDroppedError,
  UnimplementedHook,
  type HookContext,
  type HookResult,
} from '@dejanradmanovic/event-spec-api';

/** Instrumentation scope of the hook's tracer. */
export const SCOPE_NAME = '@dejanradmanovic/event-spec-hooks-otel';

/** Span attribute keys. They are the same in every event-spec SDK. */
export const Attributes = {
  /** Event name; `$identify`, `$group`, `$page` or `$alias` for the other operations. */
  EVENT_NAME: 'analytics.event.name',
  /** `track`, `identify`, `group`, `page` or `alias`. */
  OPERATION: 'analytics.operation',
  /** Provider name, on provider spans. */
  PROVIDER: 'analytics.provider',
  /** `delivered`, `failed` or `dropped`. */
  OUTCOME: 'analytics.outcome',
  /** Why a hook dropped the event, on call spans. */
  DROP_REASON: 'analytics.drop_reason',
  /** Semantic convention: the type of a provider's error. */
  ERROR_TYPE: 'error.type',
  /** Semantic convention: the user ID, only with `userId: true`. */
  USER_ID: 'user.id',
} as const;

export interface OtelHookOptions {
  /** The tracer provider. Defaults to the global one, looked up when the hook is created. */
  tracerProvider?: TracerProvider;
  /**
   * Record the merged analytics context's user ID as `user.id` on call spans. Off by default:
   * a user ID is personal data, and traces are often kept and shared more widely than
   * analytics data.
   */
  userId?: boolean;
}

// The hook's spans are kept under its own context keys, so the later stages find them even
// if another hook makes its own span the active one.
const CALL_SPAN = createContextKey('event-spec.otel.call');
const PROVIDER_SPAN = createContextKey('event-spec.otel.provider');

function spanAt(key: symbol): Span | undefined {
  return context.active().getValue(key) as Span | undefined;
}

/**
 * Traces analytics calls with OpenTelemetry: a span per call, a child of the active span, and
 * a child span per provider. Providers, and the fetch calls they make, run inside their span.
 * Without a registered OpenTelemetry SDK, the spans are no-ops.
 */
export class OtelHook extends UnimplementedHook {
  private readonly tracerProvider: TracerProvider;
  private readonly userId: boolean;

  constructor(options: OtelHookOptions = {}) {
    super();
    this.tracerProvider = options.tracerProvider ?? trace.getTracerProvider();
    this.userId = options.userId ?? false;
  }

  private get tracer() {
    return this.tracerProvider.getTracer(SCOPE_NAME);
  }

  withCall<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
    const span = this.tracer.startSpan(`analytics ${hc.operation}`, { kind: SpanKind.INTERNAL });
    if (span.isRecording()) {
      span.setAttributes({
        [Attributes.EVENT_NAME]: hc.eventName,
        [Attributes.OPERATION]: hc.operation,
      });
      if (this.userId && hc.context.userId) {
        span.setAttribute(Attributes.USER_ID, hc.context.userId);
      }
    }
    const ctx = trace.setSpan(context.active(), span).setValue(CALL_SPAN, span);
    return context.with(ctx, run);
  }

  withProvider<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
    const span = this.tracer.startSpan(`analytics ${hc.operation} ${hc.provider}`, {
      kind: SpanKind.INTERNAL,
    });
    if (span.isRecording()) {
      span.setAttributes({
        [Attributes.EVENT_NAME]: hc.eventName,
        [Attributes.OPERATION]: hc.operation,
        [Attributes.PROVIDER]: hc.provider ?? '',
      });
    }
    const ctx = trace.setSpan(context.active(), span).setValue(PROVIDER_SPAN, span);
    return context.with(ctx, run);
  }

  override async after(_hc: HookContext, result: HookResult): Promise<void> {
    spanAt(PROVIDER_SPAN)?.setAttribute(
      Attributes.OUTCOME,
      result.dropped ? 'dropped' : 'delivered',
    );
  }

  override error(_hc: HookContext, err: Error): void {
    const span = spanAt(PROVIDER_SPAN);
    if (!span?.isRecording()) return;
    span.setAttributes({
      [Attributes.OUTCOME]: 'failed',
      [Attributes.ERROR_TYPE]: err.name || 'Error',
    });
    span.recordException(err);
    span.setStatus({ code: SpanStatusCode.ERROR, message: err.message });
  }

  override finally(_hc: HookContext, _result: HookResult): void {
    spanAt(PROVIDER_SPAN)?.end();
  }

  /**
   * Ends the call span, after every provider, or as soon as a hook cancelled the call. A
   * cancelled call, such as one sampling dropped or validation rejected, is recorded as
   * dropped, not as an error. Its `analytics.drop_reason` is the reason of an
   * `EventDroppedError` that has one, and otherwise the error's message.
   */
  complete(_hc: HookContext, err?: Error): void {
    const span = spanAt(CALL_SPAN);
    if (!span) return;
    if (err && span.isRecording()) {
      span.setAttributes({
        [Attributes.OUTCOME]: 'dropped',
        [Attributes.DROP_REASON]:
          err instanceof EventDroppedError && err.reason ? err.reason : err.message,
      });
    }
    span.end();
  }
}

/**
 * Wraps a fetch function so every request carries the active trace context, using the
 * global propagator. Pass it as a provider's `fetch`:
 *
 * ```ts
 * new AmplitudeProvider({ apiKey, fetch: traceContextFetch() });
 * ```
 *
 * Not needed when the app already instruments fetch (for example with
 * `@opentelemetry/instrumentation-undici` in Node or `@opentelemetry/instrumentation-fetch`
 * in browsers): those add the headers to the global fetch.
 */
export function traceContextFetch(base?: typeof fetch): typeof fetch {
  return (input, init) => {
    const carrier: Record<string, string> = {};
    propagation.inject(context.active(), carrier);
    const target = base ?? fetch;
    if (Object.keys(carrier).length === 0) return target(input, init);
    const headers = new Headers(
      init?.headers ?? (input instanceof Request ? input.headers : undefined),
    );
    for (const [key, value] of Object.entries(carrier)) headers.set(key, value);
    return target(input, { ...init, headers });
  };
}
