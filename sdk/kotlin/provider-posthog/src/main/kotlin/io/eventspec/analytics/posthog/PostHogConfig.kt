package io.eventspec.analytics.posthog

import io.eventspec.analytics.ProviderConfig

/** A PostHog ingestion API. */
enum class PostHogApi {
  /**
   * `/i/v1/analytics/events`, with the project API key in the Authorization header. PostHog reports
   * a result for every event: an event it asks to be retried is sent again, and a dropped one is
   * reported.
   */
  CAPTURE_V1,

  /** The legacy `/batch/` endpoint, with the key in the body, for an older self-hosted PostHog. */
  BATCH,
}

/**
 * The PostHog provider's settings. Batching, retry, proxy, rate limit and request headers come from
 * [providerConfig]; its rate limit defaults to 30 requests per second.
 */
data class PostHogConfig(
    /** The project API key, which starts with phc_. */
    val apiKey: String,
    /**
     * The ingestion host: [US_HOST], [EU_HOST] or a self-hosted PostHog's URL. A path in it is
     * kept, so a reverse proxy at https://example.com/ingest works too.
     */
    val host: String = US_HOST,
    val api: PostHogApi = PostHogApi.CAPTURE_V1,
    /**
     * The PostHog group type a group call identifies, such as "company" or "team". The group call
     * carries only the group's ID, so it is set here.
     */
    val groupType: String = DEFAULT_GROUP_TYPE,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    add("host=${if ('@' in host) "[redacted]" else host}")
    add("api=$api")
    add("groupType=$groupType")
    add("apiKey=[redacted]")
    if (providerConfig.proxyUrl != null) {
      add("proxyUrl=[redacted]")
      add("proxyMode=${providerConfig.proxyMode}")
    }
  }
      .joinToString(prefix = "PostHogConfig(", postfix = ")")

  companion object {
    /** PostHog Cloud's US ingestion host. */
    const val US_HOST = "https://us.i.posthog.com"
    /** PostHog Cloud's EU ingestion host. */
    const val EU_HOST = "https://eu.i.posthog.com"
    /** The group type group calls identify by default. */
    const val DEFAULT_GROUP_TYPE = "company"
  }
}
