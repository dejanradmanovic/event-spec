package io.eventspec.analytics.rudderstack

import io.eventspec.analytics.ProviderConfig

/**
 * The RudderStack provider's settings. Batching, retry, proxy, rate limit and request headers come
 * from [providerConfig]; its rate limit defaults to 30 requests per second.
 */
data class RudderStackConfig(
    /** The source's write key. */
    val apiKey: String,
    /**
     * The URL of the workspace's data plane, which RudderStack shows on the Connections page, or of
     * a self-hosted rudder-server. Required. A path in it is kept, so a reverse proxy at
     * https://example.com/rudderstack works too.
     */
    val dataPlaneUrl: String,
    /** The channel every message carries, such as server, web or mobile. */
    val channel: String = DEFAULT_CHANNEL,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    add("dataPlaneUrl=${if ('@' in dataPlaneUrl) "[redacted]" else dataPlaneUrl}")
    add("channel=$channel")
    add("apiKey=[redacted]")
    if (providerConfig.proxyUrl != null) {
      add("proxyUrl=[redacted]")
      add("proxyMode=${providerConfig.proxyMode}")
    }
  }
      .joinToString(prefix = "RudderStackConfig(", postfix = ")")

  companion object {
    /** The channel every message carries by default: the value RudderStack's server SDKs send. */
    const val DEFAULT_CHANNEL = "server"
    /**
     * The largest message the provider sends, encoded as JSON, in bytes: the limit RudderStack's
     * own SDKs keep to. A larger call is rejected when it is made.
     */
    const val MAX_MESSAGE_BYTES = 32 * 1024
    /**
     * The largest request body the provider sends, in bytes: the limit RudderStack's own SDKs keep
     * to. A batch that would exceed it is split.
     */
    const val MAX_REQUEST_BYTES = 500 * 1024
  }
}
