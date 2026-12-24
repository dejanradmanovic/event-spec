package io.eventspec.analytics

import java.math.BigDecimal
import java.math.BigInteger

class ValidationError(message: String) : Exception(message)

typealias SchemaValidator = (eventName: String, properties: Map<String, Any?>) -> String?

// ValidationHook validates event properties against a schema before dispatch.
// The validator returns a non-null error message on failure, or null on success.
// SchemaValidationHook does the same from event schemas, such as a generated EventCatalog.
class ValidationHook(private val validator: SchemaValidator) : UnimplementedHook() {
  override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
    val properties = (hc.message as? EventEnvelope)?.properties ?: emptyMap()
    val err = validator(hc.eventName, properties)
    if (err != null) throw ValidationError(err)
    return null
  }
}

/** A property's type, as an event spec declares it. */
enum class PropertyType {
  STRING,
  NUMBER,
  INTEGER,
  BOOLEAN,
  OBJECT,
  ARRAY,
}

/** The checks an event spec can declare for a property. */
data class PropertySchema(
    val type: PropertyType,
    val required: Boolean = false,
    val enumValues: List<String>? = null,
    val pattern: String? = null,
    val minimum: Double? = null,
    val maximum: Double? = null,
)

/**
 * How [SchemaValidationHook] treats an event that fails validation. An event spec sets it with
 * `hooks.validation.mode`.
 */
enum class ValidationMode {
  /** Drop the event with a [ValidationError] (the default). */
  STRICT,
  /** Report the violations to the hook's `onWarn` handler and send the event anyway. */
  WARN,
}

/** The registered definition of an event, as [SchemaValidationHook] needs it. */
data class EventSchema(
    val eventName: String,
    val status: EventStatus = EventStatus.ACTIVE,
    val properties: Map<String, PropertySchema> = emptyMap(),
    val mode: ValidationMode = ValidationMode.STRICT,
    /**
     * The spec's `context_properties`: context properties the call's context must carry. A missing
     * one is a violation. `user_id` and `anonymous_id` are the context's `userId` and
     * `anonymousId`; any other name is a key of its `attributes`.
     */
    val contextProperties: List<String> = emptyList(),
)

data class ValidationViolation(val field: String, val message: String)

/** Returns an event's schema, or null for events without one (they pass through). */
typealias SchemaLookup = (eventName: String) -> EventSchema?

class DeletedEventError(val eventName: String) :
    Exception("event \"$eventName\" is deleted and cannot be dispatched")

/**
 * Validates properties against the event's schema, and gates dispatch on its status, as the
 * validation hooks of the other SDKs do:
 * - `DELETED`: throws [DeletedEventError]
 * - `DEPRECATED`: calls `onDeprecated`, then validates as normal
 * - `DRAFT`, `ACTIVE`: validates as normal
 *
 * A violation throws [ValidationError], or with [ValidationMode.WARN] calls `onWarn` and sends the
 * event. Events with no schema pass through, and properties the schema doesn't declare are allowed.
 */
class SchemaValidationHook(
    private val lookup: SchemaLookup,
    private val onDeprecated: ((eventName: String) -> Unit)? = null,
    private val onWarn: ((eventName: String, violations: List<ValidationViolation>) -> Unit)? =
        null,
) : UnimplementedHook() {
  override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
    val schema = lookup(hc.eventName) ?: return null
    when (schema.status) {
      EventStatus.DELETED -> throw DeletedEventError(hc.eventName)
      EventStatus.DEPRECATED -> onDeprecated?.invoke(hc.eventName)
      EventStatus.DRAFT,
      EventStatus.ACTIVE -> {}
    }
    val properties = (hc.message as? EventEnvelope)?.properties ?: emptyMap()
    val violations =
        validateProperties(schema, properties) +
            missingContext(schema.contextProperties, hc.context)
    if (violations.isEmpty()) return null
    if (schema.mode == ValidationMode.WARN) {
      onWarn?.invoke(hc.eventName, violations)
      return null
    }
    val detail = violations.joinToString("; ") { "${it.field}: ${it.message}" }
    throw ValidationError("event \"${hc.eventName}\" failed schema validation: $detail")
  }
}

/**
 * A violation for each name in [contextProperties], an event spec's `context_properties`, that
 * [ctx] doesn't carry. `user_id` and `anonymous_id` are the context's identity fields; any other
 * name is a key of its attributes.
 */
fun missingContext(
    contextProperties: List<String>,
    ctx: AnalyticsContext,
): List<ValidationViolation> =
    contextProperties
        .filter { name ->
          when (name) {
            "user_id" -> ctx.userId.isEmpty()
            "anonymous_id" -> ctx.anonymousId.isEmpty()
            else -> ctx.attributes[name] == null
          }
        }
        .map { ValidationViolation("context.$it", "required context property is missing") }

/** Checks properties against schema, in property-name order. */
fun validateProperties(
    schema: EventSchema,
    properties: Map<String, Any?>,
): List<ValidationViolation> {
  val out = mutableListOf<ValidationViolation>()
  for ((name, prop) in schema.properties.toSortedMap()) {
    val value = properties[name]
    if (value == null) {
      if (prop.required) out += ValidationViolation(name, "is required")
      continue
    }
    check(value, prop).forEach { out += ValidationViolation(name, it) }
  }
  return out
}

private fun check(value: Any, prop: PropertySchema): List<String> {
  if (!hasType(value, prop.type)) return listOf("must be of type ${prop.type.name.lowercase()}")
  val errors = mutableListOf<String>()
  if (value is String) {
    val allowed = prop.enumValues
    if (!allowed.isNullOrEmpty() && value !in allowed) {
      errors += "must be one of: ${allowed.joinToString(", ")}"
    }
    prop.pattern?.let { pattern ->
      val regex = runCatching { Regex(pattern) }.getOrNull()
      when {
        regex == null -> errors += "schema pattern $pattern is not a valid regular expression"
        !regex.containsMatchIn(value) -> errors += "must match pattern $pattern"
      }
    }
  }
  if (value is Number) {
    val n = value.toDouble()
    prop.minimum?.let { if (n < it) errors += "must be >= $it" }
    prop.maximum?.let { if (n > it) errors += "must be <= $it" }
  }
  return errors
}

private fun hasType(value: Any, type: PropertyType): Boolean =
    when (type) {
      PropertyType.STRING -> value is String
      PropertyType.BOOLEAN -> value is Boolean
      PropertyType.NUMBER -> value is Number
      PropertyType.INTEGER ->
          when (value) {
            is Byte,
            is Short,
            is Int,
            is Long,
            is BigInteger -> true
            is BigDecimal -> value.stripTrailingZeros().scale() <= 0
            is Double -> value.isFinite() && value == Math.floor(value)
            is Float -> value.isFinite() && value == Math.floor(value.toDouble()).toFloat()
            else -> false
          }
      PropertyType.OBJECT -> value is Map<*, *>
      PropertyType.ARRAY -> value is List<*> || value is Array<*>
    }
