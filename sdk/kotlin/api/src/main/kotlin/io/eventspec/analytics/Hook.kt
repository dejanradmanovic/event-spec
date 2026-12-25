package io.eventspec.analytics

typealias HookHints = Map<String, Any?>

data class HookResult(
    val delivered: Boolean,
    val dropped: Boolean,
    val error: Throwable? = null,
)

data class HookContext(
    val operation: String,
    val eventName: String,
    val context: AnalyticsContext,
    val message: Any? = null,
    val provider: String? = null,
)

data class EventEnvelope(
    val eventName: String,
    val properties: Map<String, Any?>,
    val context: AnalyticsContext,
    val metadata: Map<String, Any?> = emptyMap(),
)

// Hook is the middleware interface for the analytics event pipeline.
// before runs once, gating all providers. after/error/finally fire once per provider result.
interface Hook {
  // Return a non-null EventEnvelope to replace the event. Throw an EventDroppedError to drop the
  // event on purpose: no provider is called and the call returns normally, reporting the drop.
  // Throw anything else to cancel the call with that error.
  suspend fun before(hc: HookContext, hints: HookHints = emptyMap()): EventEnvelope? = null

  // Called per-provider on success, in reverse hook order.
  suspend fun after(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {}

  // Called per-provider on failure, in reverse hook order. Must not throw.
  fun error(hc: HookContext, err: Throwable, hints: HookHints = emptyMap()) {}

  // Always called after after or error (defer semantics), in reverse hook order.
  fun finally(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {}

  // Optional. Called right after this hook's before; the client runs the rest of the call
  // inside block: the later hooks' before, every provider, and the after, error, finally and
  // complete stages. A tracing hook uses it to run the call in a coroutine context that makes
  // its span current. Must call block exactly once and return its result.
  suspend fun <T> withCall(hc: HookContext, block: suspend () -> T): T = block()

  // Optional. Runs one provider's call, and that provider's after, error and finally, inside
  // block; hc.provider is set. Hooks wrap the call in forward order. Must call block exactly
  // once and return its result.
  suspend fun <T> withProvider(hc: HookContext, block: suspend () -> T): T = block()

  // Optional. Runs once per call, in reverse hook order, for every hook whose before ran: after
  // every provider's finally, or as soon as a before throws, with that error: an
  // EventDroppedError (such as a SampledError) for a drop, or another error (such as a
  // ValidationError) for a cancelled call. error is null when the event was dispatched,
  // including to no providers. Must not throw.
  fun complete(hc: HookContext, error: Throwable?) {}
}

// UnimplementedHook provides no-op implementations. Extend it and override only the stages you
// need.
open class UnimplementedHook : Hook

// HookChain executes a sequence of hooks in governance-first order for before,
// and reverse order for after/error/finally.
class HookChain(private val hooks: List<Hook>) {
  suspend fun before(hc: HookContext, hints: HookHints = emptyMap()): EventEnvelope? {
    var latest: EventEnvelope? = null
    var current = hc
    for (h in hooks) {
      val result = h.before(current, hints)
      if (result != null) {
        latest = result
        current =
            current.copy(eventName = result.eventName, context = result.context, message = result)
      }
    }
    return latest
  }

  suspend fun after(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {
    for (h in hooks.reversed()) {
      h.after(hc, result, hints)
    }
  }

  fun error(hc: HookContext, err: Throwable, hints: HookHints = emptyMap()) {
    for (h in hooks.reversed()) {
      h.error(hc, err, hints)
    }
  }

  fun finally(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {
    for (h in hooks.reversed()) {
      h.finally(hc, result, hints)
    }
  }
}
