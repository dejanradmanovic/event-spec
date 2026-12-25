package io.eventspec.analytics.segment

import io.eventspec.analytics.ProviderConfig

/**
 * The Segment provider's settings. Batching, retry, proxy, rate limit and request headers come from
 * [providerConfig]; its rate limit defaults to 30 requests per second.
 */
data class SegmentConfig(
    /** The source's write key. */
    val apiKey: String,
    /**
     * The Segment API host for the workspace's region: [US_HOST] or [EU_HOST]. A path in it is
     * kept, so a reverse proxy at https://example.com/segment works too.
     */
    val host: String = US_HOST,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    add("host=${if ('@' in host) "[redacted]" else host}")
    add("apiKey=[redacted]")
    if (providerConfig.proxyUrl != null) {
      add("proxyUrl=[redacted]")
      add("proxyMode=${providerConfig.proxyMode}")
    }
  }
      .joinToString(prefix = "SegmentConfig(", postfix = ")")

  companion object {
    /** Segment's US API host. */
    const val US_HOST = "https://api.segment.io"
    /** Segment's EU API host. */
    const val EU_HOST = "https://events.eu1.segmentapis.com"
    /**
     * The largest message Segment takes, encoded as JSON, in bytes. A larger call is rejected when
     * it is made.
     */
    const val MAX_MESSAGE_BYTES = 32 * 1024
    /**
     * The largest request body the provider sends, in bytes. Segment takes batches of up to 500 KB;
     * a batch that would exceed this is split.
     */
    const val MAX_REQUEST_BYTES = 500_000
  }
}
