package io.eventspec.analytics.mixpanel

import io.eventspec.analytics.GroupMessage
import io.eventspec.analytics.IdentifyMessage
import io.eventspec.analytics.JsonValues
import io.eventspec.analytics.MessageContext
import io.eventspec.analytics.TrackMessage
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

/** One call waiting in the queue. */
internal sealed class Queued {
  class Track(val msg: TrackMessage) : Queued()

  class Identify(val msg: IdentifyMessage) : Queued()

  class Group(val msg: GroupMessage) : Queued()
}

/** Why Mixpanel would reject the call for want of an ID, or null. */
internal fun Queued.problem(): String? =
    when (this) {
      is Queued.Identify -> if (msg.userId.isEmpty()) "identify needs a user ID" else null
      is Queued.Group -> if (msg.groupId.isEmpty()) "group needs a group ID" else null
      is Queued.Track -> null
    }

/**
 * A batch's calls, split by the API each goes to, each list in call order: events for `/track` or
 * `/import`, user profile updates for `/engage` and group profile updates for `/groups`.
 */
internal class Mapped(
    val events: List<JsonObject>,
    val profiles: List<JsonObject>,
    val groups: List<JsonObject>,
)

/** Converts queued calls to Mixpanel requests. For `/track`, each event carries the token. */
internal fun mapBatch(
    items: List<Queued>,
    token: String,
    groupKey: String,
    api: MixpanelApi,
): Mapped {
  val events = mutableListOf<JsonObject>()
  val profiles = mutableListOf<JsonObject>()
  val groups = mutableListOf<JsonObject>()
  val tok = JsonPrimitive(token)
  for (q in items) {
    when (q) {
      is Queued.Identify ->
          profiles +=
              JsonObject(
                  linkedMapOf(
                      "\$token" to tok,
                      "\$distinct_id" to JsonPrimitive(q.msg.userId),
                      "\$set" to JsonValues.toJsonObject(q.msg.traits, "traits"),
                  ),
              )
      is Queued.Group -> {
        groups +=
            JsonObject(
                linkedMapOf(
                    "\$token" to tok,
                    "\$group_key" to JsonPrimitive(groupKey),
                    "\$group_id" to JsonPrimitive(q.msg.groupId),
                    "\$set" to JsonValues.toJsonObject(q.msg.traits, "traits"),
                ),
            )
        if (q.msg.userId.isNotEmpty()) {
          // Makes the user a member of the group, as Mixpanel's own SDKs do.
          profiles +=
              JsonObject(
                  linkedMapOf(
                      "\$token" to tok,
                      "\$distinct_id" to JsonPrimitive(q.msg.userId),
                      "\$union" to
                          JsonObject(
                              mapOf(groupKey to JsonArray(listOf(JsonPrimitive(q.msg.groupId)))),
                          ),
                  ),
              )
        }
      }
      is Queued.Track -> {
        val props = trackProperties(q.msg, api)
        if (api == MixpanelApi.TRACK) props["token"] = tok
        events +=
            JsonObject(
                linkedMapOf(
                    "event" to JsonPrimitive(q.msg.eventName),
                    "properties" to JsonObject(props),
                ),
            )
      }
    }
  }
  return Mapped(events, profiles, groups)
}

/** A track call's event properties. */
internal fun trackProperties(m: TrackMessage, api: MixpanelApi): MutableMap<String, JsonElement> {
  val props = contextProperties(m.properties, m.context, api)
  props["time"] = JsonPrimitive(m.timestamp.toEpochMilli())
  props["distinct_id"] = JsonPrimitive(m.userId.ifEmpty { m.anonymousId })
  props["\$insert_id"] = JsonPrimitive(insertId(m.messageId))
  // Simplified ID Merge links the anonymous and the identified user through these.
  if (m.userId.isNotEmpty()) props["\$user_id"] = JsonPrimitive(m.userId)
  if (m.anonymousId.isNotEmpty()) props["\$device_id"] = JsonPrimitive(m.anonymousId)
  return props
}

/**
 * Copies [props] and adds the call's context as Mixpanel's default properties, and its extra
 * attributes as they are. A property the call sets keeps its value: the client has already resolved
 * it by the event's property_priority.
 */
internal fun contextProperties(
    props: Map<String, Any?>,
    mc: MessageContext,
    api: MixpanelApi,
): MutableMap<String, JsonElement> {
  val out = LinkedHashMap<String, JsonElement>(JsonValues.toJsonObject(props, "properties"))
  // Without one, /import would place the event at the sender's address: a server's. /track places
  // it at the request's address, which in an app is the user's.
  val ip = mc.ipAddress?.takeIf { it.isNotEmpty() } ?: if (api == MixpanelApi.IMPORT) "0" else null
  val standard =
      listOf(
          "mp_lib" to mc.library?.get("name"),
          "\$lib_version" to mc.library?.get("version"),
          "\$app_version_string" to mc.app?.get("version"),
          "\$app_build_number" to mc.app?.get("build"),
          "\$manufacturer" to mc.device?.get("manufacturer"),
          "\$model" to mc.device?.get("model"),
          "\$device" to mc.device?.get("name"),
          "\$os" to mc.os?.get("name"),
          "\$os_version" to mc.os?.get("version"),
          "\$screen_width" to mc.screen?.get("width"),
          "\$screen_height" to mc.screen?.get("height"),
          "\$wifi" to mc.network?.get("wifi"),
          "\$carrier" to mc.network?.get("carrier"),
          "\$mp_user_agent" to mc.userAgent,
          "ip" to ip,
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
