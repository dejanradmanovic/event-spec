import { EventDroppedError, UnimplementedHook } from '@dejanradmanovic/event-spec-api';
import type {
  EventEnvelope,
  HookContext,
  HookHints,
  HookResult,
} from '@dejanradmanovic/event-spec-api';

/**
 * Where the hook writes. `console` and winston loggers fit as they are; for pino, whose
 * methods take the fields first, pass an adapter (see the docs).
 */
export interface StructuredLogger {
  debug(message: string, fields: Record<string, unknown>): void;
  info(message: string, fields: Record<string, unknown>): void;
  warn(message: string, fields: Record<string, unknown>): void;
  error(message: string, fields: Record<string, unknown>): void;
}

export type LogLevel = 'debug' | 'info' | 'warn';

export interface LoggingHookOptions {
  /** Where lines are written. Default: `console`. */
  logger?: StructuredLogger;
  /** Level of the dispatch, delivered and dropped lines. Failures always use `error`. Default: `'info'`. */
  level?: LogLevel;
  /**
   * Log property names and values instead of names only. Only set it where the logs may
   * hold the personal data that analytics properties can carry.
   */
  propertyValues?: boolean;
  /**
   * Returns the active trace's ID, for example `trace.getActiveSpan()?.spanContext().traceId`
   * with OpenTelemetry. When it is absent or returns nothing, a random W3C-format ID is
   * generated per call.
   */
  traceId?: (hc: HookContext) => string | undefined;
}

// Key under which before() leaves the call's state, in the envelope's hook-private metadata.
const METADATA_KEY = 'event-spec.logging';

interface CallState {
  readonly traceId: string;
  readonly start: number;
}

/**
 * Logs every analytics call and each provider's outcome: one line when the call is
 * dispatched, then one per provider — delivered or dropped at the configured level, failed
 * at error level. Every line of a call carries the same `trace_id`.
 *
 * Only property names are logged unless `propertyValues` is set, because analytics
 * properties often carry personal data.
 *
 * A call that a hook registered after this one drops, by throwing an `EventDroppedError`,
 * gets an `analytics event dropped` line with the drop's `drop_reason`. Register it after
 * hooks that drop events, such as sampling, to log only the events that are sent: a hook
 * that cancels an event before this one leaves no line.
 */
export class LoggingHook extends UnimplementedHook {
  private readonly logger: StructuredLogger;
  private readonly level: LogLevel;
  private readonly propertyValues: boolean;
  private readonly traceIdFn?: (hc: HookContext) => string | undefined;

  constructor(options: LoggingHookOptions = {}) {
    super();
    this.logger = options.logger ?? console;
    this.level = options.level ?? 'info';
    this.propertyValues = options.propertyValues ?? false;
    this.traceIdFn = options.traceId;
  }

  override async before(hc: HookContext, _hints?: HookHints): Promise<EventEnvelope | null> {
    const state: CallState = { traceId: this.resolveTraceId(hc), start: now() };
    const env = asEnvelope(hc.message);

    const fields: Record<string, unknown> = {
      event: hc.eventName,
      operation: hc.operation,
      user_id: hc.context.userId ?? '',
      anonymous_id: hc.context.anonymousId ?? '',
    };
    if (env && Object.keys(env.properties).length > 0) {
      fields.properties = this.propertyValues
        ? { ...env.properties }
        : Object.keys(env.properties).sort();
    }
    fields.trace_id = state.traceId;
    this.logger[this.level]('analytics event', fields);

    if (!env) {
      // Not an envelope the hook can carry state in; the provider lines go without it.
      return null;
    }
    // A copy, so the metadata object of the envelope the hook was given is never written to.
    return { ...env, metadata: { ...env.metadata, [METADATA_KEY]: state } };
  }

  override async after(hc: HookContext, result: HookResult, _hints?: HookHints): Promise<void> {
    if (result.dropped) {
      this.logger[this.level]('analytics event dropped', this.outcomeFields(hc, 'dropped'));
    } else {
      this.logger[this.level]('analytics event delivered', this.outcomeFields(hc, 'delivered'));
    }
  }

  /**
   * Logs a call a hook dropped (an `EventDroppedError`, such as sampling's), with the hook's
   * reason. Other calls are already logged per provider, and an error that cancelled the call
   * reaches the caller.
   */
  complete(hc: HookContext, err?: Error): void {
    if (!(err instanceof EventDroppedError)) return;
    try {
      const fields: Record<string, unknown> = {
        event: hc.eventName,
        operation: hc.operation,
        outcome: 'dropped',
      };
      if (err.reason) {
        fields.drop_reason = err.reason;
      }
      const traceId = stateOf(hc)?.traceId ?? this.traceIdFn?.(hc);
      if (traceId) {
        fields.trace_id = traceId;
      }
      this.logger[this.level]('analytics event dropped', fields);
    } catch {
      // complete() must not throw, whatever the logger does.
    }
  }

  override error(hc: HookContext, err: Error, _hints?: HookHints): void {
    try {
      this.logger.error('analytics event failed', {
        ...this.outcomeFields(hc, 'failed'),
        error: err.message,
      });
    } catch {
      // error() must not throw, whatever the logger does.
    }
  }

  private outcomeFields(hc: HookContext, outcome: string): Record<string, unknown> {
    const fields: Record<string, unknown> = {
      event: hc.eventName,
      operation: hc.operation,
      provider: hc.provider ?? '',
      outcome,
    };
    const state = stateOf(hc);
    if (state) {
      fields.latency_ms = Math.round((now() - state.start) * 1000) / 1000;
    }
    // Without state (a later hook replaced the envelope and dropped its metadata), fall back
    // to the active trace's ID, and never generate one, which would match no other line.
    const traceId = state?.traceId ?? this.traceIdFn?.(hc);
    if (traceId) {
      fields.trace_id = traceId;
    }
    return fields;
  }

  private resolveTraceId(hc: HookContext): string {
    return this.traceIdFn?.(hc) || newTraceId();
  }
}

function asEnvelope(message: unknown): EventEnvelope | undefined {
  if (typeof message !== 'object' || message === null) return undefined;
  const m = message as Partial<EventEnvelope>;
  return typeof m.eventName === 'string' &&
    typeof m.properties === 'object' &&
    m.properties !== null
    ? (m as EventEnvelope)
    : undefined;
}

function stateOf(hc: HookContext): CallState | undefined {
  const value = asEnvelope(hc.message)?.metadata?.[METADATA_KEY];
  return typeof value === 'object' && value !== null ? (value as CallState) : undefined;
}

function now(): number {
  return globalThis.performance?.now() ?? Date.now();
}

/** 16 random bytes as 32 lowercase hex characters, the W3C trace-id format. */
function newTraceId(): string {
  const bytes = new Uint8Array(16);
  globalThis.crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}
