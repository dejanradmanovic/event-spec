package io.eventspec.analytics.mixpanel

import io.eventspec.analytics.ProviderConfig

/** The Mixpanel API that track calls go to. */
enum class MixpanelApi {
  /**
   * `/track`, the API Mixpanel's own client SDKs use: the project token in each event and no
   * Authorization header, as a form post. Mixpanel drops `/track` events more than 5 days old.
   */
  TRACK,

  /**
   * `/import`, for servers: authenticated with the project token or a service account. It takes
   * events of any age, and reports the ones it rejects.
   */
  IMPORT,
}

/** A Mixpanel service account with access to the project. */
data class MixpanelServiceAccount(
    val username: String,
    val secret: String,
    /** The Mixpanel project's ID, which `/import` needs with a service account. */
    val projectId: String,
) {
  override fun toString() =
      "MixpanelServiceAccount(username=$username, secret=[redacted], projectId=$projectId)"
}

/**
 * The Mixpanel provider's settings. Batching, retry, proxy, rate limit and request headers come
 * from [providerConfig]; its rate limit defaults to 30 requests per second.
 */
data class MixpanelConfig(
    /** The project token. */
    val apiKey: String,
    /**
     * The API host for the project's data residency region: [US_HOST], [EU_HOST] or [IN_HOST]. A
     * path in it is kept, so a reverse proxy at https://example.com/mixpanel works too.
     */
    val host: String = US_HOST,
    /**
     * Where track calls go. Defaults to [MixpanelApi.TRACK], or to IMPORT with [serviceAccount].
     */
    val api: MixpanelApi? = null,
    /**
     * A service account that authenticates `/import` instead of the project token. It needs
     * [MixpanelApi.IMPORT]: never ship it in an app. The profile APIs always use the project token.
     */
    val serviceAccount: MixpanelServiceAccount? = null,
    /**
     * The Mixpanel group key a group call identifies, such as "company". The group call carries
     * only the group's ID, so it is set here.
     */
    val groupKey: String = DEFAULT_GROUP_KEY,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    add("host=${if ('@' in host) "[redacted]" else host}")
    if (api != null) add("api=$api")
    add("groupKey=$groupKey")
    add("apiKey=[redacted]")
    serviceAccount?.let { add("serviceAccount=$it") }
    if (providerConfig.proxyUrl != null) {
      add("proxyUrl=[redacted]")
      add("proxyMode=${providerConfig.proxyMode}")
    }
  }
      .joinToString(prefix = "MixpanelConfig(", postfix = ")")

  companion object {
    /** Mixpanel's US API host. */
    const val US_HOST = "https://api.mixpanel.com"
    /** Mixpanel's EU API host. */
    const val EU_HOST = "https://api-eu.mixpanel.com"
    /** Mixpanel's India API host. */
    const val IN_HOST = "https://api-in.mixpanel.com"
    /** The group key group calls identify by default. */
    const val DEFAULT_GROUP_KEY = "company"
  }
}
