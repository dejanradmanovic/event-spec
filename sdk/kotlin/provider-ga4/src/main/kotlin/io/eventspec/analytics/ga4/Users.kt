package io.eventspec.analytics.ga4

/**
 * Keeps each identified user's traits, to send as user_properties with the user's later events. A
 * user is keyed by user ID, or by anonymous ID when there is none. Past [max] users, the one
 * identified or seen longest ago is forgotten.
 */
internal class Users(private val max: Int) {
  // In access order: the first key is the one used longest ago.
  private val props =
      object : LinkedHashMap<String, Map<String, Any?>>(16, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Map<String, Any?>>) =
            size > max
      }

  /** Adds [traits] to the user's, a trait replacing one of the same name. */
  @Synchronized
  fun merge(key: String, traits: Map<String, Any?>) {
    if (key.isEmpty() || traits.isEmpty()) return
    props[key] = (props[key].orEmpty() + traits).toSortedMap()
  }

  /** The user's traits, or null. */
  @Synchronized fun get(key: String): Map<String, Any?>? = if (key.isEmpty()) null else props[key]

  val size: Int
    @Synchronized get() = props.size
}

internal fun userKey(userId: String, anonymousId: String): String =
    when {
      userId.isNotEmpty() -> "u:$userId"
      anonymousId.isNotEmpty() -> "a:$anonymousId"
      else -> ""
    }
