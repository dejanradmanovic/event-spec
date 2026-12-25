import type { AnalyticsContext } from './context';

export type Operation = 'track' | 'identify' | 'group' | 'page' | 'alias';

export interface HookContext {
  operation: Operation;
  eventName: string;
  context: AnalyticsContext;
  message?: unknown;
  provider?: string;
}

// EventEnvelope is the mutable event representation passed through Before hooks.
// Return a non-null EventEnvelope from before() to replace the event for subsequent hooks and providers.
export interface EventEnvelope {
  eventName: string;
  properties: Record<string, unknown>;
  context: AnalyticsContext;
  metadata?: Record<string, unknown>;
}

export type HookHints = Record<string, unknown>;

/**
 * A `before` hook throws `EventDroppedError` to drop an event on purpose, for example for a
 * missing consent, bot traffic or a test account. A dropped call is not a failure: `track`
 * and the other calls resolve, `trackDetailed` returns a result with `dropped: true` and the
 * `dropReason`, no provider is called, and the `complete` stage receives the error. Throw any
 * other error from `before` to cancel the event with an error the caller sees.
 */
export class EventDroppedError extends Error {
  /** Why the event was dropped; may be empty. */
  readonly reason: string;

  constructor(reason = '') {
    super(reason ? `event dropped: ${reason}` : 'event dropped');
    this.name = 'EventDroppedError';
    this.reason = reason;
  }
}

export interface HookResult {
  delivered: boolean;
  dropped: boolean;
  error?: Error;
}

// Hook is the middleware interface for the analytics event pipeline.
//
// Ordering is governance-first: api-hooks → client-hooks → provider-hooks for before;
// the reverse for after/error/finally.
//
// before runs once, gating all providers. after/error/finally fire once per provider result.
export interface Hook {
  // before runs once before dispatch. Return a non-null EventEnvelope to replace the event
  // for subsequent hooks and providers. Throw EventDroppedError to drop the event without an
  // error reaching the caller; throw any other error to cancel the event with that error.
  before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null>;

  // after is called per-provider on success, in reverse hook order.
  after(hc: HookContext, result: HookResult, hints?: HookHints): Promise<void>;

  // error is called per-provider on failure, in reverse hook order. Must not throw.
  error(hc: HookContext, err: Error, hints?: HookHints): void;

  // finally is always called after after or error (defer semantics), in reverse hook order.
  finally(hc: HookContext, result: HookResult, hints?: HookHints): void;

  // withCall is optional. When a hook defines it, the client calls it right after this hook's
  // before, and runs the rest of the call inside `run`: the later hooks' before, every
  // provider, and the after, error, finally and complete stages. A tracing hook uses it to
  // make its span the active one, for example with OpenTelemetry's context.with. It must call
  // `run` exactly once and return its result.
  withCall?<T>(hc: HookContext, run: () => Promise<T>): Promise<T>;

  // withProvider is optional. It runs one provider's call, and that provider's after, error
  // and finally, inside `run`; hc.provider is set. Hooks that define it wrap the call in
  // forward hook order. It must call `run` exactly once and return its result.
  withProvider?<T>(hc: HookContext, run: () => Promise<T>): Promise<T>;

  // complete is optional. It runs once per call, in reverse hook order, for every hook whose
  // before ran: after every provider's finally, or as soon as a before throws to cancel the
  // call, with that error (for example an EventDroppedError such as SampledError, or a
  // ValidationError). err is undefined when the event was dispatched, including to no
  // providers. Must not throw.
  complete?(hc: HookContext, err?: Error): void;
}

// UnimplementedHook provides no-op implementations of all Hook methods.
// Extend this class and override only the stages you need.
export class UnimplementedHook implements Hook {
  async before(_hc: HookContext, _hints?: HookHints): Promise<EventEnvelope | null> {
    return null;
  }

  async after(_hc: HookContext, _result: HookResult, _hints?: HookHints): Promise<void> {}

  error(_hc: HookContext, _err: Error, _hints?: HookHints): void {}

  finally(_hc: HookContext, _result: HookResult, _hints?: HookHints): void {}
}

// HookChain is a slice of hooks that implements the hook chain executor.
//
// before runs in forward (governance-first) order: each non-null EventEnvelope returned by a
// hook replaces the active event for all subsequent hooks. A thrown error cancels the chain.
// after, error, and finally run in reverse order (provider → client → api).
export class HookChain {
  constructor(private readonly hooks: Hook[]) {}

  async before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null> {
    let latest: EventEnvelope | null = null;
    const mutableHC = { ...hc };
    for (const h of this.hooks) {
      const result = await h.before(mutableHC, hints);
      if (result !== null) {
        latest = result;
        mutableHC.eventName = result.eventName;
        mutableHC.context = result.context;
        mutableHC.message = result;
      }
    }
    return latest;
  }

  async after(hc: HookContext, result: HookResult, hints?: HookHints): Promise<void> {
    for (let i = this.hooks.length - 1; i >= 0; i--) {
      await this.hooks[i].after(hc, result, hints);
    }
  }

  error(hc: HookContext, err: Error, hints?: HookHints): void {
    for (let i = this.hooks.length - 1; i >= 0; i--) {
      this.hooks[i].error(hc, err, hints);
    }
  }

  finally(hc: HookContext, result: HookResult, hints?: HookHints): void {
    for (let i = this.hooks.length - 1; i >= 0; i--) {
      this.hooks[i].finally(hc, result, hints);
    }
  }
}
