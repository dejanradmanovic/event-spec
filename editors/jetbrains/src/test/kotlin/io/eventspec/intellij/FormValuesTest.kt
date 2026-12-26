package io.eventspec.intellij

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FormValuesTest {
  private fun field(
      type: String,
      required: Boolean = false,
      secret: Boolean = false,
      reference: Boolean = false,
  ) =
      FormField(
          path = listOf("x"),
          key = "x",
          type = type,
          required = required,
          secret = secret,
          reference = reference,
      )

  @Test
  fun anEmptyOptionalFieldIsRemoved() {
    assertEquals(Parsed.Value(null), parse(field("text"), ""))
    assertEquals(Parsed.Value(""), parse(field("text", required = true), ""))
    assertEquals(Parsed.Value(null), parse(field("number"), "  "))
  }

  @Test
  fun aSecretTakesOnlyAReference() {
    assertEquals(Parsed.Value("\${API_KEY}"), parse(field("text", secret = true), "\${API_KEY}"))
    assertTrue(parse(field("text", secret = true), "sk-live-123") is Parsed.Error)
  }

  @Test
  fun numbersAndBooleans() {
    assertEquals(Parsed.Value(50L), parse(field("number"), "50"))
    assertEquals(Parsed.Value(0.5), parse(field("number"), "0.5"))
    assertTrue(parse(field("number"), "fifty") is Parsed.Error)
    assertEquals(Parsed.Value("\${BATCH}"), parse(field("number", reference = true), "\${BATCH}"))
    assertEquals(Parsed.Value(true), parse(field("boolean"), "true"))
    assertTrue(parse(field("boolean"), "yes") is Parsed.Error)
    assertEquals(Parsed.Value("\${DEBUG}"), parse(field("boolean", reference = true), "\${DEBUG}"))
  }

  @Test
  fun displaysJsonNumbersAsWritten() {
    assertEquals("50", display(50.0))
    assertEquals("0.5", display(0.5))
    assertEquals("", display(null))
    assertEquals("[\"a\",\"b\"]", display(listOf("a", "b")))
  }

  @Test
  fun aValueTheFieldHasIsUnchanged() {
    val f = field("number").copy(value = 50.0, set = true)
    assertTrue(unchanged(f, 50L))
    assertTrue(unchanged(field("text"), null))
  }

  @Test
  fun aNewObjectStartsWithItsRequiredChoices() {
    val template =
        FormField(
            type = "object",
            fields =
                listOf(
                    FormField(
                        key = "type",
                        type = "enum",
                        required = true,
                        enum = listOf("string", "number"),
                    ),
                    FormField(key = "description"),
                ),
        )
    assertEquals(mapOf("type" to "string"), initialValue(template))
    assertEquals(emptyList<Any>(), initialValue(FormField(type = "list")))
  }

  @Test
  fun summarizesAnObjectBySetScalars() {
    val f =
        FormField(
            type = "object",
            fields =
                listOf(
                    FormField(key = "type", value = "number", set = true),
                    FormField(key = "required", value = true, set = true),
                    FormField(key = "enum", type = "list", set = true),
                    FormField(key = "unset"),
                ),
        )
    assertEquals("type: number · required: true", summary(f))
  }

  @Test
  fun pathsUseIntegerIndexes() {
    assertEquals(listOf("events", 2), normalizePath(listOf("events", 2.0)))
  }
}
