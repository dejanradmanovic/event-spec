package io.eventspec.analytics.posthog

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

/** One call waiting in the queue. */
internal sealed class Queued {
  class Track(val msg: TrackMessage) : Queued()

  class Identify(val msg: IdentifyMessage) : Queued()

  class Group(val msg: GroupMessage) : Queued()

  class Page(val msg: PageMessage) : Queued()

  class Alias(val msg: AliasMessage) : Queued()
}

private val TIMESTAMP =
    DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'").withZone(ZoneOffset.UTC)

/** Formats [t] in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z. */
internal fun timestamp(t: Instant): String = TIMESTAMP.format(t)

private fun distinctId(userId: String, anonymousId: String) = userId.ifEmpty { anonymousId }

/** Why PostHog would drop the call for want of an ID, or null. */
internal fun Queued.problem(): String? =
    when (this) {
      is Queued.Identify -> if (msg.userId.isEmpty()) "identify needs a user ID" else null
      is Queued.Group -> if (msg.groupId.isEmpty()) "group needs a group ID" else null
      is Queued.Alias ->
          if (msg.userId.isEmpty() || msg.previousId.isEmpty())
              "alias needs a user ID and a previous ID"
          else null
      is Queued.Page ->
          if (distinctId(msg.userId, msg.anonymousId).isEmpty()) NO_DISTINCT_ID else null
      is Queued.Track ->
          if (distinctId(msg.userId, msg.anonymousId).isEmpty()) NO_DISTINCT_ID else null
    }

private const val NO_DISTINCT_ID = "the call has neither a user ID nor an anonymous ID"

/** A PostHog event, with its fields in the order PostHog's own SDKs write them. */
internal class Event(val uuid: String, val json: JsonObject)

/** Converts a queued call to a PostHog event. */
internal fun Queued.toEvent(groupType: String): Event {
  fun event(
      messageId: String,
      time: Instant,
      name: String,
      id: String,
      properties: Map<String, JsonElement>,
  ): Event {
    val uuid = eventUuid(messageId)
    return Event(
        uuid,
        JsonObject(
            linkedMapOf(
                "event" to JsonPrimitive(name),
                "uuid" to JsonPrimitive(uuid),
                "distinct_id" to JsonPrimitive(id),
                "timestamp" to JsonPrimitive(timestamp(time)),
                "properties" to JsonObject(properties),
            ),
        ),
    )
  }
  return when (this) {
    is Queued.Identify -> {
      val props = contextProperties(emptyMap(), msg.context)
      props["\$set"] = JsonValues.toJsonObject(msg.traits, "traits")
      if (
          msg.userId.isNotEmpty() && msg.anonymousId.isNotEmpty() && msg.anonymousId != msg.userId
      ) {
        // Merges the anonymous person into the identified one.
        props["\$anon_distinct_id"] = JsonPrimitive(msg.anonymousId)
      }
      event(
          msg.messageId,
          msg.timestamp,
          "\$identify",
          distinctId(msg.userId, msg.anonymousId),
          props,
      )
    }
    is Queued.Group -> {
      val props = contextProperties(emptyMap(), msg.context)
      props["\$group_type"] = JsonPrimitive(groupType)
      props["\$group_key"] = JsonPrimitive(msg.groupId)
      props["\$group_set"] = JsonValues.toJsonObject(msg.traits, "traits")
      val id = distinctId(msg.userId, msg.anonymousId).ifEmpty { "\$${groupType}_${msg.groupId}" }
      event(msg.messageId, msg.timestamp, "\$groupidentify", id, props)
    }
    is Queued.Page -> {
      val props = contextProperties(msg.properties, msg.context)
      (msg.properties["url"] as? String)
          ?.takeIf { it.isNotEmpty() }
          ?.let {
            props.putIfAbsent("\$current_url", JsonPrimitive(it))
          }
      (msg.properties["path"] as? String)
          ?.takeIf { it.isNotEmpty() }
          ?.let {
            props.putIfAbsent("\$pathname", JsonPrimitive(it))
          }
      if (msg.name.isNotEmpty()) props.putIfAbsent("name", JsonPrimitive(msg.name))
      event(
          msg.messageId,
          msg.timestamp,
          "\$pageview",
          distinctId(msg.userId, msg.anonymousId),
          props,
      )
    }
    is Queued.Alias -> {
      val props = contextProperties(emptyMap(), msg.context)
      props["alias"] = JsonPrimitive(msg.previousId)
      event(msg.messageId, msg.timestamp, "\$create_alias", msg.userId, props)
    }
    is Queued.Track ->
        event(
            msg.messageId,
            msg.timestamp,
            msg.eventName,
            distinctId(msg.userId, msg.anonymousId),
            contextProperties(msg.properties, msg.context),
        )
  }
}

/**
 * Copies [props] and adds the call's context as PostHog's standard properties, and its extra
 * attributes as they are. A property the call sets keeps its value: the client has already resolved
 * it by the event's property_priority.
 */
internal fun contextProperties(
    props: Map<String, Any?>,
    mc: MessageContext,
): MutableMap<String, JsonElement> {
  val out = LinkedHashMap<String, JsonElement>(JsonValues.toJsonObject(props, "properties"))
  val standard =
      listOf(
          "\$lib" to mc.library?.get("name"),
          "\$lib_version" to mc.library?.get("version"),
          "\$app_name" to mc.app?.get("name"),
          "\$app_version" to mc.app?.get("version"),
          "\$app_build" to mc.app?.get("build"),
          "\$app_namespace" to mc.app?.get("namespace"),
          "\$device_manufacturer" to mc.device?.get("manufacturer"),
          "\$device_model" to mc.device?.get("model"),
          "\$device_name" to mc.device?.get("name"),
          "\$device_type" to mc.device?.get("type"),
          "\$os_name" to mc.os?.get("name"),
          "\$os_version" to mc.os?.get("version"),
          "\$screen_width" to mc.screen?.get("width"),
          "\$screen_height" to mc.screen?.get("height"),
          "\$network_wifi" to mc.network?.get("wifi"),
          "\$network_cellular" to mc.network?.get("cellular"),
          "\$network_carrier" to mc.network?.get("carrier"),
          "\$locale" to mc.locale,
          "\$timezone" to mc.timezone,
          "\$raw_user_agent" to mc.userAgent,
          "\$ip" to mc.ipAddress,
      )
  for ((k, v) in standard) {
    if (v == null || v == "") continue
    out.putIfAbsent(k, JsonValues.toJsonElement(v, "context.$k"))
  }
  mc.extra?.let { extra ->
    JsonValues.toJsonObject(extra, "context").forEach { (k, v) -> out.putIfAbsent(k, v) }
  }
  return out
}

/**
 * Writes [payload] as compact JSON the way the other SDKs do: U+2028 and U+2029 are escaped, as
 * JSON encoders that target JavaScript source do, and <, > and & are left as they are.
 */
internal fun encode(payload: JsonElement): String =
    Json.encodeToString(JsonElement.serializer(), payload)
        .replace("\u2028", "\\u2028")
        .replace("\u2029", "\\u2029")
