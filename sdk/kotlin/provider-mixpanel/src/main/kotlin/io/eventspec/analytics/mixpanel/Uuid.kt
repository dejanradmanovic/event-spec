package io.eventspec.analytics.mixpanel

import java.nio.ByteBuffer
import java.security.MessageDigest
import java.util.UUID

/** The RFC 9562 URL namespace, for UUIDs derived from message IDs. */
private val NAMESPACE = UUID.fromString("6ba7b811-9dad-11d1-80b4-00c04fd430c8")

/** The values Mixpanel rejects as an `$insert_id`. */
private val INVALID_IDS =
    setOf(
        "anon",
        "anonymous",
        "nil",
        "none",
        "null",
        "n/a",
        "na",
        "undefined",
        "unknown",
        "<nil>",
        "0",
        "-1",
        "true",
        "false",
        "[]",
        "{}",
        "00000000-0000-0000-0000-000000000000",
    )

private val INSERT_ID = Regex("^[A-Za-z0-9-]{0,36}$")

/**
 * The `$insert_id` Mixpanel deduplicates an event by. A message ID Mixpanel accepts, at most 36
 * letters, digits and dashes, is used as is; any other is turned into a UUID version 5, so every
 * SDK and every retry sends the same one. A call without a message ID gets a random UUID.
 */
internal fun insertId(messageId: String): String {
  if (messageId.isEmpty()) return UUID.randomUUID().toString()
  if (INSERT_ID.matches(messageId) && messageId.lowercase() !in INVALID_IDS) return messageId
  val ns =
      ByteBuffer.allocate(16)
          .putLong(NAMESPACE.mostSignificantBits)
          .putLong(NAMESPACE.leastSignificantBits)
          .array()
  // SHA-1 is how UUID version 5 is defined; it isn't used for security.
  val hash =
      MessageDigest.getInstance("SHA-1").run {
        update(ns)
        digest(messageId.toByteArray(Charsets.UTF_8))
      }
  hash[6] = (hash[6].toInt() and 0x0f or 0x50).toByte()
  hash[8] = (hash[8].toInt() and 0x3f or 0x80).toByte()
  val b = ByteBuffer.wrap(hash, 0, 16)
  return UUID(b.long, b.long).toString()
}
