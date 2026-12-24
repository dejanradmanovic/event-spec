package io.eventspec.analytics.generichttp

import io.eventspec.analytics.ProviderConfig
import java.time.Instant

/** The operations, each sent to its own endpoint. */
enum class Operation(val defaultEndpoint: String) {
  TRACK("/track"),
  IDENTIFY("/identify"),
  GROUP("/group"),
  PAGE("/page"),
  ALIAS("/alias");

  val wireName: String = name.lowercase()
}

/**
 * Where each operation is sent. Each is a path, joined to the base URL with the base URL's own path
 * kept, or an absolute http or https URL used as is. An unset one keeps its default, such as
 * `/track`.
 */
data class Endpoints(
    val track: String? = null,
    val identify: String? = null,
    val group: String? = null,
    val page: String? = null,
    val alias: String? = null,
) {
  internal fun of(op: Operation): String? =
      when (op) {
        Operation.TRACK -> track
        Operation.IDENTIFY -> identify
        Operation.GROUP -> group
        Operation.PAGE -> page
        Operation.ALIAS -> alias
      }
}

/** An access token and when it expires; without [expiresAt] it is used until rejected. */
data class Token(val accessToken: String, val expiresAt: Instant? = null) {
  override fun toString(): String = "Token(accessToken=[redacted], expiresAt=$expiresAt)"
}

/** The OAuth 2.0 grants the provider can use without a user. */
enum class GrantType(val wireName: String) {
  CLIENT_CREDENTIALS("client_credentials"),
  REFRESH_TOKEN("refresh_token"),
}

/** How the client authenticates to the token endpoint. */
enum class ClientAuth {
  /** HTTP Basic credentials (client_secret_basic, the RFC 6749 default). */
  BASIC,
  /** Form fields (client_secret_post). */
  POST,
}

/** Access tokens fetched from an OAuth 2.0 token endpoint (RFC 6749). */
data class OAuth2Config(
    val tokenUrl: String,
    val clientId: String,
    val grantType: GrantType = GrantType.CLIENT_CREDENTIALS,
    /** Optional: without one, client_id is sent as a form field. */
    val clientSecret: String? = null,
    /** Required for [GrantType.REFRESH_TOKEN]. */
    val refreshToken: String? = null,
    val scopes: List<String> = emptyList(),
    /** Extra form fields for the token request, such as audience. */
    val params: Map<String, String> = emptyMap(),
    val clientAuth: ClientAuth = ClientAuth.BASIC,
    /** Receives each new refresh token the token endpoint returns, so the app can store it. */
    val onRefreshToken: ((String) -> Unit)? = null,
) {
  override fun toString(): String =
      "OAuth2Config(tokenUrl=${redactUrl(tokenUrl)}, clientId=$clientId, grantType=$grantType" +
          (if (clientSecret != null) ", clientSecret=[redacted]" else "") +
          (if (refreshToken != null) ", refreshToken=[redacted]" else "") +
          (if (scopes.isNotEmpty()) ", scopes=$scopes" else "") +
          (if (params.isNotEmpty()) ", params=${params.keys} (values redacted)" else "") +
          ", clientAuth=$clientAuth)"
}

/**
 * The generic HTTP provider's settings. Batching, retry, proxy, rate limit and request headers come
 * from [providerConfig]; its rate limit defaults to 30 requests per second.
 */
data class GenericHttpConfig(
    /** The absolute http or https URL the endpoints are resolved against. */
    val baseUrl: String,
    val endpoints: Endpoints = Endpoints(),
    /** POST or PUT, for every endpoint. */
    val method: String = "POST",
    /**
     * Extra request headers. Content-Type is always application/json, and Authorization comes from
     * [apiKey], [auth] or [tokenSource] when one is set.
     */
    val headers: Map<String, String> = emptyMap(),
    /** Send each event in its own request, as a bare JSON object, instead of a batch. */
    val singleEvent: Boolean = false,
    /**
     * The Authorization header's whole value, sent as is: include a scheme such as "Bearer " if the
     * receiver expects one.
     */
    val apiKey: String? = null,
    val auth: OAuth2Config? = null,
    /** Your own access tokens, for any other refresh mechanism. */
    val tokenSource: (suspend () -> Token)? = null,
    /** How long one request may take: connecting, and then reading the response. */
    val timeoutMs: Int = 30_000,
    val providerConfig: ProviderConfig = ProviderConfig(),
) {
  override fun toString(): String = buildList {
    add("baseUrl=${redactUrl(baseUrl)}")
    Operation.entries.forEach { op ->
      endpoints.of(op)?.let { add("endpoints.${op.wireName}=${redactUrl(it, relative = true)}") }
    }
    add("method=$method")
    if (headers.isNotEmpty()) add("headers=${headers.keys.sorted()} (values redacted)")
    if (singleEvent) add("singleEvent=true")
    if (apiKey != null) add("apiKey=[redacted]")
    if (auth != null) add("auth=$auth")
    if (tokenSource != null) add("tokenSource=set")
  }
      .joinToString(prefix = "GenericHttpConfig(", postfix = ")")
}
