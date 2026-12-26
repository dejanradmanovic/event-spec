// Converts between a form field's value and the text its control shows. The same rules as the
// VS Code extension's webview/values.ts.
package io.eventspec.intellij

val varReference = Regex("^\\$\\{[A-Za-z_][A-Za-z0-9_]*}$")

sealed interface Parsed {
  data class Value(val value: Any?) : Parsed

  data class Error(val message: String) : Parsed
}

private val gson = com.google.gson.Gson()

/** The text a control shows for value. */
fun display(value: Any?): String =
    when (value) {
      null -> ""
      is Map<*, *>,
      is List<*> -> gson.toJson(value)
      // Gson reads every JSON number as a Double: show 3, not 3.0.
      is Double ->
          if (value % 1.0 == 0.0 && kotlin.math.abs(value) < 1e15) value.toLong().toString()
          else value.toString()
      is Float -> display(value.toDouble())
      else -> value.toString()
    }

/** What the user entered as the field's value. An empty optional field is removed (null). */
fun parse(field: FormField, raw: String): Parsed {
  val text = if (field.type == "text" || field.type == "enum") raw else raw.trim()
  if (text.isEmpty()) {
    return Parsed.Value(if (field.required && field.type == "text" && !field.secret) "" else null)
  }
  if (field.secret) {
    return if (varReference.matches(text)) Parsed.Value(text)
    else Parsed.Error("Enter a \"\${VAR}\" reference, and set the variable in the environment.")
  }
  return when (field.type) {
    "number" -> {
      if (field.reference && varReference.matches(text)) return Parsed.Value(text)
      val n = text.toDoubleOrNull()?.takeIf { it.isFinite() }
      when {
        n == null ->
            Parsed.Error(
                if (field.reference) "Enter a number or a \"\${VAR}\" reference."
                else "Enter a number.",
            )
        n % 1.0 == 0.0 && kotlin.math.abs(n) < 1e15 -> Parsed.Value(n.toLong())
        else -> Parsed.Value(n)
      }
    }
    "boolean" ->
        when {
          text == "true" -> Parsed.Value(true)
          text == "false" -> Parsed.Value(false)
          field.reference && varReference.matches(text) -> Parsed.Value(text)
          else -> Parsed.Error("Choose true or false.")
        }
    else -> Parsed.Value(text)
  }
}

/** Whether parsed is what the field already has, so there is nothing to change. */
fun unchanged(field: FormField, parsed: Any?): Boolean {
  if (parsed == null) return !field.set
  return display(parsed) == display(field.value) && field.set
}

/**
 * What a new list item or map entry described by template starts as: an object gets its required
 * settings that have an obvious first value.
 */
fun initialValue(template: FormField?): Any =
    when (template?.type) {
      "object" ->
          template.fields
              .orEmpty()
              .filter { it.required && it.type == "enum" && !it.enum.isNullOrEmpty() }
              .associate {
                it.key to it.enum!!.first()
              }
      "list" -> emptyList<Any>()
      "map" -> emptyMap<String, Any>()
      "enum" -> template.enum?.firstOrNull() ?: ""
      "boolean" -> false
      "number" -> 0
      else -> ""
    }

/** An object by its first few set scalar settings, such as "type: number · required: true". */
fun summary(field: FormField): String =
    field.fields
        .orEmpty()
        .filter {
          it.set &&
              it.value != null &&
              !it.isContainer &&
              it.value !is Map<*, *> &&
              it.value !is List<*>
        }
        .take(3)
        .joinToString(" · ") { "${it.key}: ${display(it.value)}" }

/** How many findings the field and the fields inside it have. */
fun countFindings(f: FormField): Int =
    f.findings.orEmpty().size +
        (f.fields.orEmpty() + f.items.orEmpty() + f.entries.orEmpty()).sumOf { countFindings(it) }
