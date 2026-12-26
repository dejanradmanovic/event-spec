import {
  context,
  propagation,
  trace,
  SpanKind,
  SpanStatusCode,
  type Context,
  type Span,
  type TracerProvider,
} from '@opentelemetry/api';
import {
  EventDroppedError,
  UnimplementedHook,
  type DispatchResult,
  type HookContext,
  type ProviderResult,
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

// Each span belongs to the withCall or withProvider that starts it, which records the outcome
// and ends it when run settles. Finding it again in the active context from the later stages
// isn't enough: they run after an await, and a context manager without async context, such as
// the browser's StackContextManager, has lost it by then.

// The outcome of a dropped call: the drop's reason, or the message of an EventDroppedError
// without one.
function markDropped(span: Span, reason: string): void {
  if (!span.isRecording()) return;
  span.setAttributes({
    [Attributes.OUTCOME]: 'dropped',
    [Attributes.DROP_REASON]: reason || 'event dropped',
  });
}

function envelopeOf(hc: HookContext): object | undefined {
  return typeof hc.message === 'object' && hc.message !== null ? hc.message : undefined;
}

function markFailed(span: Span, err: unknown): void {
  if (!span.isRecording()) return;
  const e = err instanceof Error ? err : new Error(String(err));
  span.setAttributes({
    [Attributes.OUTCOME]: 'failed',
    [Attributes.ERROR_TYPE]: e.name || 'Error',
  });
  span.recordException(e);
  span.setStatus({ code: SpanStatusCode.ERROR, message: e.message });
}

/**
 * Traces analytics calls with OpenTelemetry: a span per call, a child of the active span, and
 * a child span per provider. Providers, and the fetch calls they make, run inside their span.
 * Without a registered OpenTelemetry SDK, the spans are no-ops.
 */
export class OtelHook extends UnimplementedHook {
  private readonly tracerProvider: TracerProvider;
  private readonly userId: boolean;
  // The context each call was made in, by its envelope, from before to withCall. The client
  // calls the first hook's before without awaiting anything first, so there the active
  // context is still the caller's, even with a context manager that loses it across an
  // await; by withCall it may be gone.
  private readonly callers = new WeakMap<object, Context>();

  constructor(options: OtelHookOptions = {}) {
    super();
    this.tracerProvider = options.tracerProvider ?? trace.getTracerProvider();
    this.userId = options.userId ?? false;
  }

  private get tracer() {
    return this.tracerProvider.getTracer(SCOPE_NAME);
  }

  override async before(hc: HookContext): Promise<null> {
    const key = envelopeOf(hc);
    if (key) this.callers.set(key, context.active());
    return null;
  }

  withCall<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
    const key = envelopeOf(hc);
    const caller = (key && this.callers.get(key)) ?? context.active();
    if (key) this.callers.delete(key);
    const span = this.tracer.startSpan(
      `analytics ${hc.operation}`,
      { kind: SpanKind.INTERNAL },
      caller,
    );
    if (span.isRecording()) {
      span.setAttributes({
        [Attributes.EVENT_NAME]: hc.eventName,
        [Attributes.OPERATION]: hc.operation,
      });
      if (this.userId && hc.context.userId) {
        span.setAttribute(Attributes.USER_ID, hc.context.userId);
      }
    }
    // run resolves with the call's result, which says whether a later hook dropped the event,
    // and rejects when one cancelled the call with any other error, such as a ValidationError.
    // A cancelled call is recorded as dropped, not as an error.
    return context.with(trace.setSpan(caller, span), run).then(
      (result) => {
        const r = result as Partial<DispatchResult> | undefined;
        if (r?.dropped) markDropped(span, r.dropReason ?? '');
        span.end();
        return result;
      },
      (err: unknown) => {
        markDropped(
          span,
          err instanceof EventDroppedError
            ? err.reason
            : err instanceof Error
              ? err.message
              : String(err),
        );
        span.end();
        throw err;
      },
    );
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
    // run resolves with the provider's result: delivered, dropped, or failed with its error.
    return context.with(trace.setSpan(context.active(), span), run).then(
      (result) => {
        const r = result as Partial<ProviderResult> | undefined;
        if (r?.state === 'failed') markFailed(span, r.error);
        else if (span.isRecording()) {
          span.setAttribute(Attributes.OUTCOME, r?.state === 'dropped' ? 'dropped' : 'delivered');
        }
        span.end();
        return result;
      },
      (err: unknown) => {
        markFailed(span, err);
        span.end();
        throw err;
      },
    );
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
