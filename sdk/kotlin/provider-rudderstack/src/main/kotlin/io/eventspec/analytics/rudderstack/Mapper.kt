package io.eventspec.analytics.rudderstack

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
import java.util.UUID
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

/** One call waiting to be encoded. */
internal sealed class Queued(val type: String) {
  class Track(val msg: TrackMessage) : Queued("track")

  class Identify(val msg: IdentifyMessage) : Queued("identify")

  class Group(val msg: GroupMessage) : Queued("group")

  class Page(val msg: PageMessage) : Queued("page")

  class Alias(val msg: AliasMessage) : Queued("alias")
}

private const val NO_ID = "the call has neither a user ID nor an anonymous ID"

/** Why RudderStack would reject the call for want of an ID, or null. */
internal fun Queued.problem(): String? =
    when (this) {
      is Queued.Track -> needId(msg.userId, msg.anonymousId)
      is Queued.Identify -> needId(msg.userId, msg.anonymousId)
      is Queued.Page -> needId(msg.userId, msg.anonymousId)
      is Queued.Group ->
          if (msg.groupId.isEmpty()) "group needs a group ID"
          else needId(msg.userId, msg.anonymousId)
      is Queued.Alias ->
          if (msg.userId.isEmpty() || msg.previousId.isEmpty()) {
            "alias needs a user ID and a previous ID"
          } else null
    }

private fun needId(userId: String, anonymousId: String) =
    if (userId.isEmpty() && anonymousId.isEmpty()) NO_ID else null

private val TIMESTAMP =
    DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'").withZone(ZoneOffset.UTC)

/** Formats [t] in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z. */
internal fun timestamp(t: Instant): String = TIMESTAMP.format(t)

/** The size of a sentAt value as JSON: an ISO 8601 time in quotes. */
private val SENT_AT_BYTES = "\"2006-01-02T15:04:05.000Z\"".length

/**
 * One call, encoded when it was made as the JSON of its RudderStack message around its sentAt,
 * which is set when the message is sent: [head] ends with "sentAt": and [tail] starts with the
 * comma after it. [bytes] is the message's size once sentAt is in.
 */
internal class Encoded(val head: String, val tail: String) {
  val bytes = utf8(head) + SENT_AT_BYTES + utf8(tail)

  /** The message's JSON with its sentAt set. */
  fun withSentAt(sentAt: String) = "$head\"$sentAt\"$tail"
}

private fun utf8(s: String) = s.toByteArray(Charsets.UTF_8).size

/**
 * Encodes a call as a RudderStack message, in the Go provider's field order: type, messageId,
 * channel, originalTimestamp and sentAt, then the IDs and the call's own fields, then context. As
 * RudderStack's own SDKs do, it carries the call's time as originalTimestamp and the send time as
 * sentAt, from which RudderStack corrects the time for the sender's clock skew; it sets no
 * timestamp, which RudderStack would keep as sent. properties and traits are set, to an object,
 * only for the calls that carry them; the other optional fields are left out when empty.
 */
internal fun Queued.encodeMessage(channel: String): Encoded {
  val (messageId, time, userId, context) =
      when (this) {
        is Queued.Track -> Base(msg.messageId, msg.timestamp, msg.userId, msg.context)
        is Queued.Identify -> Base(msg.messageId, msg.timestamp, msg.userId, msg.context)
        is Queued.Group -> Base(msg.messageId, msg.timestamp, msg.userId, msg.context)
        is Queued.Page -> Base(msg.messageId, msg.timestamp, msg.userId, msg.context)
        is Queued.Alias -> Base(msg.messageId, msg.timestamp, msg.userId, msg.context)
      }
  val before =
      JsonObject(
          linkedMapOf(
              "type" to JsonPrimitive(type),
              "messageId" to JsonPrimitive(messageId.ifEmpty { UUID.randomUUID().toString() }),
              "channel" to JsonPrimitive(channel),
              "originalTimestamp" to JsonPrimitive(timestamp(time)),
          ),
      )
  val after = linkedMapOf<String, JsonElement>()
  fun set(k: String, v: String) {
    if (v.isNotEmpty()) after[k] = JsonPrimitive(v)
  }
  set("userId", userId)
  when (this) {
    is Queued.Track -> {
      set("anonymousId", msg.anonymousId)
      set("event", msg.eventName)
      after["properties"] = JsonValues.toJsonObject(msg.properties, "properties")
    }
    is Queued.Identify -> {
      set("anonymousId", msg.anonymousId)
      after["traits"] = JsonValues.toJsonObject(msg.traits, "traits")
    }
    is Queued.Group -> {
      set("anonymousId", msg.anonymousId)
      set("groupId", msg.groupId)
      after["traits"] = JsonValues.toJsonObject(msg.traits, "traits")
    }
    is Queued.Page -> {
      set("anonymousId", msg.anonymousId)
      set("name", msg.name)
      after["properties"] = JsonValues.toJsonObject(msg.properties, "properties")
    }
    is Queued.Alias -> set("previousId", msg.previousId)
  }
  after["context"] = contextObject(context)
  return Encoded(
      head = encode(before).dropLast(1) + ",\"sentAt\":",
      tail = "," + encode(JsonObject(after)).drop(1),
  )
}

private data class Base(
    val messageId: String,
    val time: Instant,
    val userId: String,
    val context: MessageContext,
)

/**
 * The call's context in RudderStack's context object, whose keys and sub-keys are the ones the
 * runtime collects: library, app, device, os, network and screen as they are, then locale,
 * timezone, userAgent and ip, then the call's extra attributes, which don't replace a key already
 * set.
 */
internal fun contextObject(mc: MessageContext): JsonObject {
  val out = linkedMapOf<String, JsonElement>()
  for ((k, v) in
      listOf(
          "library" to mc.library,
          "app" to mc.app,
          "device" to mc.device,
          "os" to mc.os,
          "network" to mc.network,
          "screen" to mc.screen,
      )) {
    if (!v.isNullOrEmpty()) out[k] = JsonValues.toJsonObject(v, "context.$k")
  }
  for ((k, v) in
      listOf(
          "locale" to mc.locale,
          "timezone" to mc.timezone,
          "userAgent" to mc.userAgent,
          "ip" to mc.ipAddress,
      )) {
    if (!v.isNullOrEmpty()) out[k] = JsonPrimitive(v)
  }
  mc.extra?.let { extra ->
    JsonValues.toJsonObject(extra, "context").forEach { (k, v) -> out.putIfAbsent(k, v) }
  }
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
