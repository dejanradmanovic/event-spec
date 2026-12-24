package io.eventspec.analytics.generichttp

import io.eventspec.analytics.AliasMessage
import io.eventspec.analytics.GroupMessage
import io.eventspec.analytics.IdentifyMessage
import io.eventspec.analytics.JsonValues
import io.eventspec.analytics.MessageContext
import io.eventspec.analytics.PageMessage
import io.eventspec.analytics.TrackMessage
import java.time.Instant
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject

/** One call waiting in the queue. */
internal sealed class Queued(val op: Operation) {
  class Track(val msg: TrackMessage) : Queued(Operation.TRACK)

  class Identify(val msg: IdentifyMessage) : Queued(Operation.IDENTIFY)

  class Group(val msg: GroupMessage) : Queued(Operation.GROUP)

  class Page(val msg: PageMessage) : Queued(Operation.PAGE)

  class Alias(val msg: AliasMessage) : Queued(Operation.ALIAS)
}

private val TIMESTAMP =
    DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'").withZone(ZoneOffset.UTC)

/** Formats [t] in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z. */
internal fun timestamp(t: Instant): String = TIMESTAMP.format(t)

/**
 * One event as the HTTP contract defines it, with its fields in the contract's order. Fields an
 * operation doesn't have are left out, as are empty ids and names.
 */
internal fun Queued.toWireEvent(): JsonObject = buildJsonObject {
  fun str(key: String, value: String?) {
    if (!value.isNullOrEmpty()) put(key, JsonPrimitive(value))
  }
  fun obj(key: String, values: Map<String, Any?>) {
    put(key, JsonValues.toJsonObject(values, key))
  }
  put("type", JsonPrimitive(op.wireName))
  when (val q = this@toWireEvent) {
    is Queued.Track -> {
      str("message_id", q.msg.messageId)
      put("timestamp", JsonPrimitive(timestamp(q.msg.timestamp)))
      str("event_name", q.msg.eventName)
      str("user_id", q.msg.userId)
      str("anonymous_id", q.msg.anonymousId)
      obj("properties", q.msg.properties)
      put("context", wireContext(q.msg.context))
    }
    is Queued.Identify -> {
      str("message_id", q.msg.messageId)
      put("timestamp", JsonPrimitive(timestamp(q.msg.timestamp)))
      str("user_id", q.msg.userId)
      str("anonymous_id", q.msg.anonymousId)
      obj("traits", q.msg.traits)
      put("context", wireContext(q.msg.context))
    }
    is Queued.Group -> {
      str("message_id", q.msg.messageId)
      put("timestamp", JsonPrimitive(timestamp(q.msg.timestamp)))
      str("user_id", q.msg.userId)
      str("anonymous_id", q.msg.anonymousId)
      str("group_id", q.msg.groupId)
      obj("traits", q.msg.traits)
      put("context", wireContext(q.msg.context))
    }
    is Queued.Page -> {
      str("message_id", q.msg.messageId)
      put("timestamp", JsonPrimitive(timestamp(q.msg.timestamp)))
      put("name", JsonPrimitive(q.msg.name))
      str("user_id", q.msg.userId)
      str("anonymous_id", q.msg.anonymousId)
      obj("properties", q.msg.properties)
      put("context", wireContext(q.msg.context))
    }
    is Queued.Alias -> {
      str("message_id", q.msg.messageId)
      put("timestamp", JsonPrimitive(timestamp(q.msg.timestamp)))
      str("user_id", q.msg.userId)
      str("previous_id", q.msg.previousId)
      put("context", wireContext(q.msg.context))
    }
  }
}

/**
 * Flattens the message context into one object. Its standard fields keep their usual names
 * (library, app, device, os, network, screen, locale, timezone, user_agent, ip); any other context
 * property sits beside them under its own key, and a standard field wins over a property of the
 * same name.
 */
internal fun wireContext(mc: MessageContext): JsonObject {
  val out = linkedMapOf<String, JsonElement>()
  mc.extra?.let { out.putAll(JsonValues.toJsonObject(it, "context")) }
  mapOf(
          "library" to mc.library,
          "app" to mc.app,
          "device" to mc.device,
          "os" to mc.os,
          "network" to mc.network,
          "screen" to mc.screen,
      )
      .forEach { (k, v) ->
        if (!v.isNullOrEmpty()) out[k] = JsonValues.toJsonObject(v, "context.$k")
      }
  mapOf(
          "locale" to mc.locale,
          "timezone" to mc.timezone,
          "user_agent" to mc.userAgent,
          "ip" to mc.ipAddress,
      )
      .forEach { (k, v) -> if (!v.isNullOrEmpty()) out[k] = JsonPrimitive(v) }
  return JsonObject(out)
}

/**
 * Writes [payload] as compact JSON the way the other SDKs do: U+2028 and U+2029 are escaped, as
 * JSON encoders that target JavaScript source do, and <, > and & are left as they are.
 */
internal fun encode(payload: JsonElement): String =
    Json.encodeToString(JsonElement.serializer(), payload)
        .replace("\u2028", "\\u2028")
        .replace("\u2029", "\\u2029")
