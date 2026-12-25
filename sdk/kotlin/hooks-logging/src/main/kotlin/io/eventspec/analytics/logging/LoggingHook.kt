package io.eventspec.analytics.logging

import io.eventspec.analytics.EventDroppedError
import io.eventspec.analytics.EventEnvelope
import io.eventspec.analytics.HookContext
import io.eventspec.analytics.HookHints
import io.eventspec.analytics.HookResult
import io.eventspec.analytics.UnimplementedHook
import java.security.SecureRandom
import org.slf4j.Logger
import org.slf4j.LoggerFactory
import org.slf4j.event.Level

/**
 * Logs every analytics call and each provider's outcome through SLF4J: one line when the call is
 * dispatched, then one per provider — delivered or dropped at [level], failed at ERROR. Every line
 * of a call carries the same `trace_id`. The fields are SLF4J key-values, so a structured backend
 * (Logback with a JSON encoder, Log4j 2, …) emits them as fields.
 *
 * Only property names are logged unless [propertyValues] is set, because analytics properties often
 * carry personal data.
 *
 * Register it after hooks that drop events, such as sampling, to log only the events that are sent:
 * a hook that drops or cancels an event before this one leaves no line. A hook after this one that
 * drops the event with an [EventDroppedError] leaves the dispatch line and an `analytics event
 * dropped` line with its `drop_reason`; one that cancels the call with another error leaves only
 * the dispatch line.
 *
 * @param logger where lines are written.
 * @param level level of the dispatch, delivered and dropped lines. Failures always use ERROR.
 * @param propertyValues log property names and values instead of names only. Only set it where the
 *   logs may hold the personal data that analytics properties can carry.
 * @param traceId returns the active trace's ID, for example `Span.current().spanContext.traceId`
 *   with OpenTelemetry, or null. When it returns null or an empty string, a random W3C-format ID is
 *   generated per call.
 */
class LoggingHook
@JvmOverloads
constructor(
    private val logger: Logger = LoggerFactory.getLogger(LoggingHook::class.java),
    private val level: Level = Level.INFO,
    private val propertyValues: Boolean = false,
    private val traceId: (HookContext) -> String? = { null },
) : UnimplementedHook() {

  // What before() records for the provider lines of the same call. Read-only afterwards, so the
  // per-provider stages may read it concurrently.
  private class CallState(val traceId: String, val startNanos: Long)

  override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
    val state = CallState(resolveTraceId(hc), System.nanoTime())
    val env = hc.message as? EventEnvelope

    if (logger.isEnabledForLevel(level)) {
      val line =
          logger
              .atLevel(level)
              .setMessage("analytics event")
              .addKeyValue("event", hc.eventName)
              .addKeyValue("operation", hc.operation)
              .addKeyValue("user_id", hc.context.userId)
              .addKeyValue("anonymous_id", hc.context.anonymousId)
      if (env != null && env.properties.isNotEmpty()) {
        line.addKeyValue(
            "properties",
            if (propertyValues) env.properties.toMap() else env.properties.keys.sorted(),
        )
      }
      line.addKeyValue("trace_id", state.traceId).log()
    }

    // Not an envelope the hook can carry state in: the provider lines go without it.
    env ?: return null
    // A copy, so the envelope the hook was given is never changed.
    return env.copy(metadata = env.metadata + (METADATA_KEY to state))
  }

  override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
    if (!logger.isEnabledForLevel(level)) return
    if (result.dropped) {
      outcomeLine(level, "analytics event dropped", hc, "dropped").log()
    } else {
      outcomeLine(level, "analytics event delivered", hc, "delivered").log()
    }
  }

  override fun error(hc: HookContext, err: Throwable, hints: HookHints) {
    // error() must not throw, whatever the logger does.
    runCatching {
      if (!logger.isEnabledForLevel(Level.ERROR)) return
      outcomeLine(Level.ERROR, "analytics event failed", hc, "failed")
          .addKeyValue("error", err.message ?: err.toString())
          .setCause(err)
          .log()
    }
  }

  // Logs a call a later hook dropped with an EventDroppedError, such as sampling, with its reason.
  // Other calls are logged per provider, and an error that cancelled the call reaches the caller.
  override fun complete(hc: HookContext, error: Throwable?) {
    // complete() must not throw, whatever the logger does.
    runCatching {
      if (error !is EventDroppedError || !logger.isEnabledForLevel(level)) return
      val line =
          logger
              .atLevel(level)
              .setMessage("analytics event dropped")
              .addKeyValue("event", hc.eventName)
              .addKeyValue("operation", hc.operation)
              .addKeyValue("outcome", "dropped")
      if (error.reason.isNotEmpty()) line.addKeyValue("drop_reason", error.reason)
      val id = stateOf(hc)?.traceId ?: traceId(hc)?.takeIf { it.isNotEmpty() }
      if (id != null) line.addKeyValue("trace_id", id)
      line.log()
    }
  }

  private fun outcomeLine(level: Level, message: String, hc: HookContext, outcome: String) =
      logger
          .atLevel(level)
          .setMessage(message)
          .addKeyValue("event", hc.eventName)
          .addKeyValue("operation", hc.operation)
          .addKeyValue("provider", hc.provider ?: "")
          .addKeyValue("outcome", outcome)
          .apply {
            val state = stateOf(hc)
            if (state != null) {
              val micros = (System.nanoTime() - state.startNanos) / 1_000
              addKeyValue("latency_ms", micros / 1000.0)
            }
            // Without state (a later hook replaced the envelope and dropped its metadata), fall
            // back to the active trace's ID, and never generate one, which would match no other
            // line.
            val id = state?.traceId ?: traceId(hc)?.takeIf { it.isNotEmpty() }
            if (id != null) addKeyValue("trace_id", id)
          }

  private fun resolveTraceId(hc: HookContext): String =
      traceId(hc)?.takeIf { it.isNotEmpty() } ?: newTraceId()

  private fun stateOf(hc: HookContext): CallState? =
      (hc.message as? EventEnvelope)?.metadata?.get(METADATA_KEY) as? CallState

  private companion object {
    // Key under which before() leaves the call's state, in the envelope's hook-private metadata.
    const val METADATA_KEY = "event-spec.logging"

    val random = SecureRandom()

    // 16 random bytes as 32 lowercase hex characters, the W3C trace-id format.
    fun newTraceId(): String {
      val bytes = ByteArray(16)
      random.nextBytes(bytes)
      return bytes.joinToString("") { "%02x".format(it) }
    }
  }
}
