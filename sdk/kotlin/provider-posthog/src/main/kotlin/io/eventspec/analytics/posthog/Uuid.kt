package io.eventspec.analytics.posthog

import java.security.MessageDigest
import java.util.UUID

/** The RFC 9562 URL namespace, for UUIDs derived from message IDs. */
private val NAMESPACE = UUID.fromString("6ba7b811-9dad-11d1-80b4-00c04fd430c8")

private val UUID_PATTERN =
    Regex("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")

/**
 * The UUID PostHog deduplicates an event by. A message ID that is a UUID is used as is, in
 * lowercase; any other is turned into a UUID version 5, so every SDK and every retry sends the same
 * one. A call without a message ID gets a random UUID.
 */
internal fun eventUuid(messageId: String): String {
  if (messageId.isEmpty()) return UUID.randomUUID().toString()
  if (UUID_PATTERN.matches(messageId)) return messageId.lowercase()
  val ns =
      java.nio.ByteBuffer.allocate(16)
          .putLong(NAMESPACE.mostSignificantBits)
          .putLong(NAMESPACE.leastSignificantBits)
          .array()
  // SHA-1 is how UUID version 5 is defined; it isn't used for security.
  val hash =
      MessageDigest.getInstance("SHA-1").run {
        update(ns)
        digest(messageId.toByteArray(Charsets.UTF_8))
      }
  hash[6] = ((hash[6].toInt() and 0x0f) or 0x50).toByte()
  hash[8] = ((hash[8].toInt() and 0x3f) or 0x80).toByte()
  val buf = java.nio.ByteBuffer.wrap(hash, 0, 16)
  return UUID(buf.long, buf.long).toString()
}
