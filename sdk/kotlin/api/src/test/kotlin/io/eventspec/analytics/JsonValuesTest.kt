package io.eventspec.analytics

import kotlin.test.*
import kotlinx.serialization.json.*

@OptIn(InternalEventSpecApi::class)
class JsonValuesTest {

  @Test
  fun `keeps JSON types`() {
    val out =
        JsonValues.toJsonObject(
            mapOf(
                "s" to "x",
                "i" to 3,
                "d" to 9.5,
                "b" to false,
                "n" to null,
                "m" to mapOf("k" to listOf(1, null)),
            ),
        )
    assertEquals(
        """{"s":"x","i":3,"d":9.5,"b":false,"n":null,"m":{"k":[1,null]}}""",
        Json.encodeToString(JsonObject.serializer(), out),
    )
  }

  @Test
  fun `keeps a JsonElement as it is and stringifies unknown types`() {
    val el = buildJsonObject { put("a", 1) }
    assertSame(el, JsonValues.toJsonElement(el))
    assertEquals(JsonPrimitive("A"), JsonValues.toJsonElement(Letter.A))
  }

  @Test
  fun `strings are truncated only when a limit is given`() {
    val long = "a".repeat(2000)
    assertEquals(long, JsonValues.toJsonElement(long).jsonPrimitive.content)
    assertEquals(
        1024,
        JsonValues.toJsonElement(long, maxStringLength = 1024).jsonPrimitive.content.length,
    )
    val nested = JsonValues.toJsonObject(mapOf("m" to listOf(long)), maxStringLength = 10)
    assertEquals("a".repeat(10), nested["m"]!!.jsonArray[0].jsonPrimitive.content)
  }

  @Test
  fun `truncate counts code points and never splits a surrogate pair`() {
    val s = "😀".repeat(5) // 5 code points, 10 UTF-16 chars
    assertEquals(s, JsonValues.truncate(s, 5))
    assertEquals("😀😀", JsonValues.truncate(s, 2))
  }

  @Test
  fun `non-finite numbers throw with the value's path`() {
    for ((value, path) in
        listOf(
            Double.NaN to "properties.v",
            Double.NEGATIVE_INFINITY to "properties.v",
            Float.POSITIVE_INFINITY to "properties.v",
        )) {
      val e =
          assertFailsWith<UnencodableValueException> {
            JsonValues.toJsonObject(mapOf("v" to value))
          }
      assertEquals(path, e.path)
    }
    val e =
        assertFailsWith<UnencodableValueException> {
          JsonValues.toJsonObject(mapOf("a" to mapOf("b" to listOf(1, Double.NaN))), "traits")
        }
    assertEquals("traits.a.b[1]", e.path)
  }

  private enum class Letter {
    A,
  }
}
