package io.eventspec.analytics.ga4

import io.eventspec.analytics.IdentifyMessage
import io.eventspec.analytics.MessageContext
import io.eventspec.analytics.PageMessage
import io.eventspec.analytics.TrackMessage
import java.math.BigDecimal
import java.math.BigInteger
import java.time.Instant

private const val MAX_NAME_LENGTH = 40
private const val MAX_USER_PROPERTY_NAME_LENGTH = 24
private const val MAX_USER_PROPERTY_VALUE_LENGTH = 36

/** The form of an event, parameter and user property name. */
private val NAME = Regex("^[A-Za-z][A-Za-z0-9_]*$")

/** The event names GA4 reserves. */
private val RESERVED_EVENTS =
    setOf(
        "ad_activeview",
        "ad_click",
        "ad_exposure",
        "ad_query",
        "ad_reward",
        "adunit_exposure",
        "app_clear_data",
        "app_exception",
        "app_install",
        "app_remove",
        "app_store_refund",
        "app_update",
        "app_upgrade",
        "dynamic_link_app_open",
        "dynamic_link_app_update",
        "dynamic_link_first_open",
        "error",
        "firebase_campaign",
        "firebase_in_app_message_action",
        "firebase_in_app_message_dismiss",
        "firebase_in_app_message_impression",
        "first_open",
        "first_visit",
        "notification_dismiss",
        "notification_foreground",
        "notification_open",
        "notification_receive",
        "notification_send",
        "os_update",
        "session_start",
        "user_engagement",
    )

/** Event names allowed only for app data streams. */
private val APP_ONLY_EVENTS = setOf("ad_impression", "in_app_purchase", "screen_view")

/**
 * The prefixes GA4 reserves. A leading underscore is reserved too, which [NAME] already rules out.
 */
private val RESERVED_PREFIXES = listOf("firebase_", "ga_", "google_")

private val RESERVED_USER_PROPERTIES =
    setOf(
        "first_open_time",
        "first_visit_time",
        "last_deep_link_referrer",
        "user_id",
        "first_open_after_install",
    )

/** A call waiting in the queue. */
internal sealed class Queued(val type: String) {
  class Track(val msg: TrackMessage) : Queued("track")

  class Page(val msg: PageMessage) : Queued("page")

  class Identify(val msg: IdentifyMessage, val traits: Map<String, Any?>) : Queued("identify")
}

/**
 * The part of a request that is the same for every event in it, so events are batched by it. Its
 * fields are in the Go provider's order.
 */
internal data class Head(
    val clientId: String? = null,
    val appInstanceId: String? = null,
    val userId: String? = null,
    val ipOverride: String? = null,
    val userProperties: Map<String, Any?>? = null,
) {
  /** The request's JSON with [events], each already encoded. */
  fun body(events: List<String>): String = buildString {
    append('{')
    fun field(k: String, v: Any?) {
      if (v == null) return
      append('"').append(k).append("\":").append(encode(v)).append(',')
    }
    field("client_id", clientId)
    field("app_instance_id", appInstanceId)
    field("user_id", userId)
    field("ip_override", ipOverride)
    field("user_properties", userProperties?.mapValues { mapOf("value" to it.value) })
    append("\"events\":[").append(events.joinToString(",")).append("]}")
  }
}

/** A queued track or page call as GA4 gets it: its request head and its encoded event. */
internal class Mapped(val head: Head, val event: String)

/**
 * Converts a track or page call, and throws for one GA4 would drop. [web] is whether the stream is
 * a web data stream; [maxValue] is the longest a nested value's JSON may be.
 */
internal fun mapCall(q: Queued, web: Boolean, maxValue: Int): Mapped {
  val name: String
  val props: Map<String, Any?>
  val userId: String
  val anonymousId: String
  val ctx: MessageContext
  val time: Instant
  when (q) {
    is Queued.Page -> {
      val c = q.msg
      name = "page_view"
      userId = c.userId
      anonymousId = c.anonymousId
      ctx = c.context
      time = c.timestamp
      // url, referrer and title are renamed, replacing a property of the new name.
      val renames =
          mapOf("url" to "page_location", "referrer" to "page_referrer", "title" to "page_title")
      val params = LinkedHashMap<String, Any?>()
      for ((k, v) in c.properties) if (k !in renames) params[k] = v
      for ((from, to) in renames) if (from in c.properties) params[to] = c.properties[from]
      if (c.name.isNotEmpty()) params["page_title"] = c.name
      props = params
    }
    is Queued.Track -> {
      val c = q.msg
      name = c.eventName
      userId = c.userId
      anonymousId = c.anonymousId
      ctx = c.context
      time = c.timestamp
      props = c.properties
      checkEventName(c.eventName, web)
    }
    is Queued.Identify -> error("an identify call has no event")
  }
  if (anonymousId.isEmpty()) {
    val field = if (web) "client_id" else "app_instance_id"
    throw IllegalArgumentException(
        "ga4: the ${q.type} call has no anonymous ID; GA4 needs one as the $field",
    )
  }
  val head =
      Head(
          clientId = anonymousId.takeIf { web },
          appInstanceId = anonymousId.takeIf { !web },
          userId = userId.ifEmpty { null },
          ipOverride = ctx.ipAddress?.ifEmpty { null },
      )
  val event = linkedMapOf<String, Any?>("name" to name)
  checkParams(q.type, props, maxValue)?.let { event["params"] = it }
  event["timestamp_micros"] = time.epochSecond * 1_000_000 + time.nano / 1_000
  return Mapped(head, encode(event))
}

private fun checkEventName(name: String, web: Boolean) {
  checkName("event name", name, MAX_NAME_LENGTH)
  require(name !in RESERVED_EVENTS) { "ga4: the event name \"$name\" is reserved by GA4" }
  require(!web || name !in APP_ONLY_EVENTS) {
    "ga4: the event \"$name\" is only allowed for app data streams"
  }
}

/**
 * Throws for a name GA4 would drop: too long, or not a letter followed by letters, digits and
 * underscores.
 */
private fun checkName(what: String, name: String, maxLength: Int) {
  require(name.length <= maxLength) {
    "ga4: the $what \"$name\" is ${name.length} characters; GA4 takes at most $maxLength"
  }
  require(NAME.matches(name)) {
    "ga4: the $what \"$name\" must start with a letter and hold only letters, digits and underscores"
  }
}

private fun reservedPrefix(name: String) = RESERVED_PREFIXES.any { name.startsWith(it) }

/**
 * Checks an event's parameters and returns them as GA4 gets them: without the null ones, which
 * carry nothing, and with each object or array other than items as its JSON, a string of at most
 * [maxValue] characters. Returns null when none are left.
 */
private fun checkParams(op: String, params: Map<String, Any?>, maxValue: Int): Map<String, Any?>? {
  val out = sortedMapOf<String, Any?>()
  for ((k, raw) in params) {
    val v = plain(raw) ?: continue
    checkName("parameter name", k, MAX_NAME_LENGTH)
    require(!reservedPrefix(k) && k != "firebase_conversion") {
      "ga4: the parameter name \"$k\" is reserved by GA4"
    }
    out[k] =
        if (k == "items") checkItems(op, v, maxValue)
        else paramValue("the $op call's parameter \"$k\"", v, maxValue)
  }
  require(out.size <= GA4Config.MAX_PARAMS) {
    "ga4: the $op call has ${out.size} parameters; GA4 takes at most ${GA4Config.MAX_PARAMS}"
  }
  return out.ifEmpty { null }
}

/**
 * Checks an ecommerce items array: objects whose values are strings, numbers and booleans, or
 * nested values sent as their JSON.
 */
private fun checkItems(op: String, v: Any, maxValue: Int): List<Map<String, Any?>> {
  val list =
      asList(v)
          ?: throw IllegalArgumentException(
              "ga4: the $op call's items parameter is ${kind(v)}; GA4 takes an array of objects",
          )
  return list.mapIndexed { i, raw ->
    val item = plain(raw)
    require(item is Map<*, *>) {
      "ga4: the $op call's items[$i] is ${kind(item)}; GA4 takes an object"
    }
    val clean = sortedMapOf<String, Any?>()
    for ((key, iraw) in item) {
      val k = key.toString()
      val iv = plain(iraw) ?: continue
      checkName("item parameter name", k, MAX_NAME_LENGTH)
      clean[k] = paramValue("the $op call's items[$i].$k", iv, maxValue)
    }
    clean
  }
}

/**
 * Checks identify traits as GA4 user properties and returns them as GA4 gets them: without the null
 * ones, a boolean as "true" or "false", and an object or array as its JSON. GA4 takes only strings
 * and numbers, a string of at most 36 characters.
 */
internal fun checkUserProperties(traits: Map<String, Any?>): Map<String, Any?> {
  val out = sortedMapOf<String, Any?>()
  for ((k, raw) in traits) {
    var v = plain(raw) ?: continue
    checkName("user property name", k, MAX_USER_PROPERTY_NAME_LENGTH)
    require(k !in RESERVED_USER_PROPERTIES && !reservedPrefix(k)) {
      "ga4: the user property name \"$k\" is reserved by GA4"
    }
    v =
        when {
          v is Boolean -> v.toString()
          nested(v) ->
              try {
                encode(v)
              } catch (e: UnencodableException) {
                throw IllegalArgumentException(
                    "ga4: the user property \"$k\" can't be sent as JSON: ${e.message}",
                )
              }
          scalar(v) -> v
          else ->
              throw IllegalArgumentException(
                  "ga4: the user property \"$k\" is ${kind(v)}; GA4 takes a string or a number",
              )
        }
    if (v is String) {
      val n = v.codePointCount(0, v.length)
      require(n <= MAX_USER_PROPERTY_VALUE_LENGTH) {
        "ga4: the user property \"$k\" is $n characters; GA4 takes at most $MAX_USER_PROPERTY_VALUE_LENGTH"
      }
    }
    out[k] = v
  }
  return out
}

/**
 * Returns [v] as a parameter value: a string, a boolean or a number as it is, and an object or
 * array as its JSON, which must be at most [maxValue] characters. [what] names the value in errors.
 */
private fun paramValue(what: String, v: Any, maxValue: Int): Any {
  if (scalar(v)) return v
  require(nested(v)) { "ga4: $what is ${kind(v)}; GA4 takes strings, numbers and booleans" }
  val s =
      try {
        encode(v)
      } catch (e: UnencodableException) {
        throw IllegalArgumentException("ga4: $what can't be sent as JSON: ${e.message}")
      }
  val n = s.codePointCount(0, s.length)
  require(n <= maxValue) {
    "ga4: $what is $n characters as JSON; GA4 takes at most $maxValue. " +
        "Send its fields as parameters of their own with dotted paths in provider_overrides"
  }
  return s
}

/** Whether [v] is an object or an array, which GA4 gets as its JSON. */
private fun nested(v: Any): Boolean = v is Map<*, *> || asList(v) != null

/** Whether [v] is a string, a boolean or a finite number. */
private fun scalar(v: Any): Boolean =
    when (v) {
      is String,
      is Boolean -> true
      is Double -> v.isFinite()
      is Float -> v.isFinite()
      is Byte,
      is Short,
      is Int,
      is Long,
      is BigInteger,
      is BigDecimal -> true
      else -> false
    }

internal fun kind(v: Any?): String =
    when {
      v == null -> "null"
      v is Map<*, *> -> "an object"
      asList(v) != null -> "an array"
      v is Double && !v.isFinite() -> "not a finite number"
      v is Float && !v.isFinite() -> "not a finite number"
      v is Number -> "a number"
      else -> "a ${v::class.simpleName ?: "value"}"
    }
