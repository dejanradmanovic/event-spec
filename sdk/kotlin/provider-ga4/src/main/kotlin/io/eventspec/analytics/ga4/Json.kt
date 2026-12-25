package io.eventspec.analytics.ga4

import java.math.BigDecimal
import java.math.BigInteger
import java.math.MathContext
import java.math.RoundingMode
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull

/** A value JSON can't hold, such as a number that isn't finite. */
internal class UnencodableException(message: String) : IllegalArgumentException(message)

/**
 * Writes [v] as compact JSON the way the Go provider does, so a value sent as JSON is the same
 * string in every SDK: object keys sorted, numbers as Go writes them (3.0 as 3, 1e21 as 1e+21), <,
 * > and & as they are, U+2028 and U+2029 escaped, and a lone surrogate as U+FFFD.
 *
 * @throws UnencodableException for a value JSON can't hold.
 */
internal fun encode(v: Any?): String = StringBuilder().also { write(it, plain(v)) }.toString()

/** Converts a [JsonElement] to the plain value it holds; other values are returned as they are. */
internal fun plain(v: Any?): Any? =
    when (v) {
      is JsonNull -> null
      is JsonPrimitive ->
          when {
            v.isString -> v.content
            v.booleanOrNull != null -> v.booleanOrNull
            else -> v.content.toLongOrNull() ?: v.content.toDouble()
          }
      is JsonObject -> v.mapValues { plain(it.value) }
      is JsonArray -> v.map { plain(it) }
      else -> v
    }

private fun write(sb: StringBuilder, v: Any?) {
  when (v) {
    null -> sb.append("null")
    is String -> writeString(sb, v)
    is Boolean -> sb.append(v)
    is Double,
    is Float -> {
      val d = v.toDouble()
      if (!d.isFinite()) throw UnencodableException("unsupported value: $v")
      sb.append(goFloat(d, shortest(v)))
    }
    is Byte,
    is Short,
    is Int,
    is Long,
    is BigInteger -> sb.append(v.toString())
    is BigDecimal -> sb.append(v.toPlainString())
    is Number -> sb.append(v.toString())
    is JsonElement -> write(sb, plain(v))
    is Map<*, *> -> {
      sb.append('{')
      v.entries
          .map { (k, e) -> k.toString() to e }
          .sortedBy { it.first }
          .forEachIndexed { i, (k, e) ->
            if (i > 0) sb.append(',')
            writeString(sb, k)
            sb.append(':')
            write(sb, plain(e))
          }
      sb.append('}')
    }
    else -> {
      val list = asList(v) ?: throw UnencodableException("unsupported value: ${kind(v)}")
      sb.append('[')
      list.forEachIndexed { i, e ->
        if (i > 0) sb.append(',')
        write(sb, plain(e))
      }
      sb.append(']')
    }
  }
}

/** [v] as a list when it is an iterable or an array, else null. */
internal fun asList(v: Any?): List<Any?>? =
    when (v) {
      is List<*> -> v
      is Iterable<*> -> v.toList()
      is Array<*> -> v.asList()
      is IntArray -> v.asList()
      is LongArray -> v.asList()
      is DoubleArray -> v.asList()
      is FloatArray -> v.asList()
      is BooleanArray -> v.asList()
      is ShortArray -> v.asList()
      is ByteArray -> v.asList()
      else -> null
    }

/**
 * The shortest decimal that reads back as [v], as Go writes a float: Double.toString doesn't always
 * give the shortest digits before JDK 19.
 */
private fun shortest(v: Number): BigDecimal {
  val exact = BigDecimal(v.toDouble())
  for (precision in 1..17) {
    val bd = exact.round(MathContext(precision, RoundingMode.HALF_EVEN))
    val back: Number = if (v is Float) bd.toFloat() else bd.toDouble()
    if (back == v) return bd
  }
  return exact
}

/**
 * Formats [d], whose shortest decimal is [shortest], as Go's encoding/json does: plain digits from
 * 1e-6 up to 1e21, otherwise the mantissa with an exponent such as 1e+21 or 1.5e-7.
 */
private fun goFloat(d: Double, shortest: BigDecimal): String {
  if (d == 0.0) return if (1 / d < 0) "-0" else "0"
  val bd = shortest.stripTrailingZeros()
  val abs = Math.abs(d)
  if (abs >= 1e-6 && abs < 1e21) return bd.toPlainString()
  val digits = bd.unscaledValue().abs().toString()
  val exp = digits.length - 1 - bd.scale()
  val mantissa = if (digits.length == 1) digits else digits[0] + "." + digits.substring(1)
  val sign = if (bd.signum() < 0) "-" else ""
  return "$sign${mantissa}e${if (exp < 0) "-" else "+"}${Math.abs(exp)}"
}

private fun writeString(sb: StringBuilder, s: String) {
  sb.append('"')
  var i = 0
  while (i < s.length) {
    val c = s[i]
    when {
      c == '"' -> sb.append("\\\"")
      c == '\\' -> sb.append("\\\\")
      c == '\n' -> sb.append("\\n")
      c == '\r' -> sb.append("\\r")
      c == '\t' -> sb.append("\\t")
      c == '\b' -> sb.append("\\b")
      c == '\u000c' -> sb.append("\\f")
      c < ' ' -> sb.append("\\u%04x".format(c.code))
      c == '\u2028' -> sb.append("\\u2028")
      c == '\u2029' -> sb.append("\\u2029")
      c.isHighSurrogate() && i + 1 < s.length && s[i + 1].isLowSurrogate() -> {
        sb.append(c).append(s[i + 1])
        i++
      }
      c.isSurrogate() -> sb.append('\uFFFD')
      else -> sb.append(c)
    }
    i++
  }
  sb.append('"')
}
