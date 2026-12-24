package io.eventspec.analytics

import kotlin.test.*
import kotlinx.coroutines.test.runTest

class SchemaValidationTest {
  private val order =
      EventSchema(
          "Order Completed",
          properties =
              mapOf(
                  "order_id" to
                      PropertySchema(PropertyType.STRING, required = true, pattern = "^ord_\\d+$"),
                  "total" to PropertySchema(PropertyType.NUMBER, required = true, minimum = 0.0),
                  "items" to PropertySchema(PropertyType.INTEGER, maximum = 100.0),
                  "currency" to
                      PropertySchema(PropertyType.STRING, enumValues = listOf("EUR", "USD")),
                  "gift" to PropertySchema(PropertyType.BOOLEAN),
                  "meta" to PropertySchema(PropertyType.OBJECT),
                  "tags" to PropertySchema(PropertyType.ARRAY),
              ),
      )

  @Test
  fun `a valid payload has no violations`() {
    val props =
        mapOf(
            "order_id" to "ord_1",
            "total" to 9.5,
            "items" to 3,
            "currency" to "EUR",
            "gift" to false,
            "meta" to mapOf("a" to 1),
            "tags" to listOf("x"),
            "extra" to "allowed",
        )
    assertEquals(emptyList(), validateProperties(order, props))
  }

  @Test
  fun `every violation is reported`() {
    val props =
        mapOf(
            "order_id" to "nope",
            "items" to 2.5,
            "currency" to "GBP",
            "gift" to "yes",
            "meta" to listOf(1),
            "tags" to mapOf("a" to 1),
        )
    assertEquals(
        listOf(
            ValidationViolation("currency", "must be one of: EUR, USD"),
            ValidationViolation("gift", "must be of type boolean"),
            ValidationViolation("items", "must be of type integer"),
            ValidationViolation("meta", "must be of type object"),
            ValidationViolation("order_id", "must match pattern ^ord_\\d+$"),
            ValidationViolation("tags", "must be of type array"),
            ValidationViolation("total", "is required"),
        ),
        validateProperties(order, props),
    )
    assertEquals(
        listOf(
            ValidationViolation("items", "must be <= 100.0"),
            ValidationViolation("total", "must be >= 0.0"),
        ),
        validateProperties(order, mapOf("order_id" to "ord_1", "total" to -1, "items" to 101L)),
    )
  }

  private fun client(p: CaptureProvider, hook: Hook) =
      Client(ClientOptions(providers = listOf(p), hooks = listOf(hook)))

  @Test
  fun `strict mode drops an invalid event`() = runTest {
    val p = CaptureProvider()
    assertFailsWith<ValidationError> {
      client(p, SchemaValidationHook({ order }))
          .track(Event("Order Completed", mapOf("total" to 1)))
    }
    assertTrue(p.tracked.isEmpty())
  }

  @Test
  fun `warn mode reports violations and sends the event`() = runTest {
    val p = CaptureProvider()
    val warned = mutableListOf<ValidationViolation>()
    val hook =
        SchemaValidationHook(
            { order.copy(mode = ValidationMode.WARN) },
            onWarn = { _, v -> warned += v },
        )
    client(p, hook).track(Event("Order Completed", mapOf("order_id" to "ord_1")))
    assertEquals(1, p.tracked.size)
    assertEquals(listOf(ValidationViolation("total", "is required")), warned)
  }

  @Test
  fun `deleted events are blocked and deprecated ones reported`() = runTest {
    val p = CaptureProvider()
    assertFailsWith<DeletedEventError> {
      client(
              p,
              SchemaValidationHook({
                EventSchema("E", EventStatus.DELETED, mode = ValidationMode.WARN)
              }),
          )
          .track(Event("E"))
    }
    val deprecated = mutableListOf<String>()
    client(
            p,
            SchemaValidationHook(
                { EventSchema("E", EventStatus.DEPRECATED) },
                onDeprecated = { deprecated += it },
            ),
        )
        .track(Event("E"))
    assertEquals(listOf("E"), deprecated)
    assertEquals(1, p.tracked.size)
  }

  @Test
  fun `events without a schema pass through`() = runTest {
    val p = CaptureProvider()
    client(p, SchemaValidationHook({ null })).track(Event("Unknown", mapOf("x" to 1)))
    assertEquals(1, p.tracked.size)
  }
}
