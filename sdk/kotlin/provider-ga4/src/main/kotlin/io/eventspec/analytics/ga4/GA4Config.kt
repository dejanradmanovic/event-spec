package io.eventspec.analytics.ga4

import io.eventspec.analytics.ProviderConfig

/** The Measurement Protocol host a provider sends to. */
enum class Region {
  /** www.google-analytics.com. */
  GLOBAL,
  /** region1.google-analytics.com, so the data is collected in the EU. */
  EU,
}

/**
 * The GA4 provider's settings. Batching, retry, proxy, rate limit and request headers come from
 * [providerConfig]; its rate limit defaults to 30 requests per second.
 *
 * Exactly one of [measurementId] and [firebaseAppId] is required: [measurementId] for a web data
 * stream, [firebaseAppId] for an app data stream.
 */
data class GA4Config(
    /** The data stream's Measurement Protocol API secret. */
    val apiKey: String,
    /**
     * A web data stream's measurement ID, such as G-XXXXXXXXXX. Each event's anonymous ID is sent
     * as its client_id.
     */
    val measurementId: String = "",
    /**
     * An app data stream's Firebase app ID. Each event's anonymous ID is sent as its
     * app_instance_id: the ID the Firebase SDK gives the app installation.
     */
    val firebaseAppId: String = "",
    val region: Region = Region.GLOBAL,
    /**
     * Sends every request to the validation server, /debug/mp/collect, which reports what GA4 would
     * reject. A request it finds a problem in fails with GA4's messages. Events sent there don't
     * appear in reports.
     */
    val debug: Boolean = false,
    /**
     * For a Google Analytics 360 property: a parameter sent as JSON may then be up to
     * [MAX_VALUE_LENGTH_360] characters instead of [MAX_VALUE_LENGTH].
     */
    val analytics360: Boolean = false,
    /**
     * Makes identify fail with [io.eventspec.analytics.UnsupportedOperationException]. By default
     * identify keeps the user's traits and sends them as user_properties with that user's later
     * events, since the Measurement Protocol has no call that only sets user properties.
     */
    val disableIdentifyUserProperties: Boolean = false,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    if (measurementId.isNotEmpty()) add("measurementId=$measurementId")
    if (firebaseAppId.isNotEmpty()) add("firebaseAppId=$firebaseAppId")
    add("region=$region")
    if (debug) add("debug=true")
    if (analytics360) add("analytics360=true")
    if (disableIdentifyUserProperties) add("disableIdentifyUserProperties=true")
    add("apiKey=[redacted]")
    if (providerConfig.proxyUrl != null) {
      add("proxyUrl=[redacted]")
      add("proxyMode=${providerConfig.proxyMode}")
    }
  }
      .joinToString(prefix = "GA4Config(", postfix = ")")

  /**
   * Measurement Protocol limits. A call that breaks one fails when it is made, since GA4 accepts
   * such a request and drops the data without saying so.
   */
  companion object {
    /** The most events one request may carry. */
    const val MAX_EVENTS_PER_REQUEST = 25
    /** The most parameters one event may carry. */
    const val MAX_PARAMS = 25
    /** The most user properties one request may carry. */
    const val MAX_USER_PROPERTIES = 25
    /** The largest request body the provider sends, in bytes: GA4 takes bodies under 130 kB. */
    const val MAX_REQUEST_BYTES = 130_000 - 1
    /**
     * The longest a parameter sent as JSON may be, in characters: GA4's parameter value limit for a
     * standard property.
     */
    const val MAX_VALUE_LENGTH = 100
    /** The limit for a Google Analytics 360 property. */
    const val MAX_VALUE_LENGTH_360 = 500
    /**
     * How many users' identify traits the provider keeps. When a new user would exceed it, the user
     * identified or seen longest ago is forgotten.
     */
    const val MAX_REMEMBERED_USERS = 10_000
  }
}
