package io.eventspec.analytics.android

import io.eventspec.analytics.EventEnvelope
import io.eventspec.analytics.Hook
import io.eventspec.analytics.HookContext
import io.eventspec.analytics.HookHints
import java.util.UUID

internal const val ANONYMOUS_ID = "anonymous-id"
internal const val SESSION = "session"

// Values keeps single values over a restart. A null removes one.
internal interface Values {
  operator fun get(key: String): String?

  operator fun set(key: String, value: String?)
}

// SafeValues keeps in memory what values can't, so that nothing here throws.
internal class SafeValues(private val values: Values) : Values {
  private val memory = HashMap<String, String?>()

  override fun get(key: String): String? =
      if (key in memory) memory[key] else runCatching { values[key] }.getOrNull()

  override fun set(key: String, value: String?) {
    if (runCatching { values[key] = value }.isSuccess) memory.remove(key) else memory[key] = value
  }
}

// Identity has the anonymous ID and the session, and adds them to events.
internal class Identity(
    values: Values,
    private val sessionTimeoutMs: Long,
    private val now: () -> Long,
) : Hook {
  private val values = SafeValues(values)
  private var enabled = false

  @Synchronized fun isEnabled() = enabled

  @Synchronized
  fun enable(): Boolean {
    if (enabled) return false
    enabled = true
    return true
  }

  @Synchronized
  fun disable(): Boolean {
    val was = enabled
    enabled = false
    forget()
    return was
  }

  @Synchronized
  fun reset() {
    if (enabled) forget()
  }

  private fun forget() {
    values[ANONYMOUS_ID] = null
    values[SESSION] = null
  }

  @Synchronized
  fun anonymousId(): String? {
    if (!enabled) return null
    return values[ANONYMOUS_ID] ?: newId().also { values[ANONYMOUS_ID] = it }
  }

  @Synchronized
  fun sessionId(): String? {
    if (!enabled) return null
    val (last, id) = values[SESSION]?.split(' ')?.takeIf { it.size == 2 } ?: return null
    return id.takeIf { now() - (last.toLongOrNull() ?: 0) < sessionTimeoutMs }
  }

  // touchSession returns the session of an event that happens now.
  @Synchronized
  fun touchSession(): String? {
    if (!enabled) return null
    val id = sessionId() ?: newId()
    values[SESSION] = "${now()} $id"
    return id
  }

  override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
    val session = touchSession() ?: return null
    val event = hc.message as? EventEnvelope ?: return null
    val context = event.context
    return event.copy(
        context =
            context.copy(
                anonymousId = context.anonymousId.ifEmpty { anonymousId().orEmpty() },
                attributes = mapOf("session_id" to session) + context.attributes,
            ),
    )
  }
}

private fun newId() = UUID.randomUUID().toString()
