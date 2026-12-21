package io.eventspec.analytics

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

/**
 * Marks SDK internals that providers in this repository share. They are public only because
 * Kotlin's `internal` does not cross modules, and they may change in any release.
 */
@RequiresOptIn(
    message =
        "Internal event-spec SDK API, shared between providers; it may change without notice.",
)
@Retention(AnnotationRetention.BINARY)
@Target(AnnotationTarget.CLASS, AnnotationTarget.FUNCTION)
annotation class InternalEventSpecApi

/** Thrown when a property value cannot be represented in JSON, such as `NaN`. */
class UnencodableValueException(val path: String, val value: Any?) :
    IllegalArgumentException("cannot encode $path as JSON: $value")

/**
 * Converts property maps (`Map<String, Any?>`) to JSON while keeping each value's JSON type: a
 * number stays a number, a nested map stays an object, a list stays an array and `null` stays
 * `null`.
 */
@InternalEventSpecApi
object JsonValues {
  /**
   * Converts [values]. [maxStringLength], when set, truncates every string to that many Unicode
   * code points, recursively; it is for vendors with a length limit. [path] names the map in
   * [UnencodableValueException] messages.
   *
   * @throws UnencodableValueException for a non-finite `Double` or `Float` anywhere in [values].
   */
  fun toJsonObject(
      values: Map<String, Any?>,
      path: String = "properties",
      maxStringLength: Int? = null,
  ): JsonObject =
      JsonObject(values.mapValues { (k, v) -> toJsonElement(v, "$path.$k", maxStringLength) })

  /**
   * Converts a single value. Strings, numbers, booleans and `null` map to JSON primitives; maps to
   * objects (keys via `toString()`); lists, other iterables and arrays to arrays; a [JsonElement]
   * is kept as it is; anything else becomes its `toString()`.
   */
  fun toJsonElement(v: Any?, path: String = "value", maxStringLength: Int? = null): JsonElement =
      when (v) {
        null -> JsonNull
        is JsonElement -> v
        is String -> JsonPrimitive(maxStringLength?.let { truncate(v, it) } ?: v)
        is Boolean -> JsonPrimitive(v)
        is Double ->
            if (v.isFinite()) JsonPrimitive(v) else throw UnencodableValueException(path, v)
        is Float -> if (v.isFinite()) JsonPrimitive(v) else throw UnencodableValueException(path, v)
        is Number -> JsonPrimitive(v)
        is Map<*, *> ->
            JsonObject(
                v.entries.associate { (k, e) ->
                  k.toString() to toJsonElement(e, "$path.$k", maxStringLength)
                },
            )
        is Iterable<*> -> array(v.toList(), path, maxStringLength)
        is Array<*> -> array(v.asList(), path, maxStringLength)
        is IntArray -> array(v.asList(), path, maxStringLength)
        is LongArray -> array(v.asList(), path, maxStringLength)
        is DoubleArray -> array(v.asList(), path, maxStringLength)
        is FloatArray -> array(v.asList(), path, maxStringLength)
        is BooleanArray -> array(v.asList(), path, maxStringLength)
        else -> JsonPrimitive(maxStringLength?.let { truncate(v.toString(), it) } ?: v.toString())
      }

  /** Truncates [s] to at most [max] Unicode code points, never splitting a surrogate pair. */
  fun truncate(s: String, max: Int): String {
    if (s.codePointCount(0, s.length) <= max) return s
    return s.substring(0, s.offsetByCodePoints(0, max))
  }

  private fun array(items: List<Any?>, path: String, maxStringLength: Int?): JsonArray =
      JsonArray(items.mapIndexed { i, e -> toJsonElement(e, "$path[$i]", maxStringLength) })
}
