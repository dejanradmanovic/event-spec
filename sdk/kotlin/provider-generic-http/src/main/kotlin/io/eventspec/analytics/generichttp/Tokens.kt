package io.eventspec.analytics.generichttp

import java.io.IOException
import java.net.URI
import java.time.Instant
import java.util.Base64
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.jsonObject

/** How long before a token expires it is refreshed, unless a tenth of its lifetime is shorter. */
private const val MAX_REFRESH_MARGIN_MS = 60_000L

/** When a token obtained at [start] and expiring at [expiresAt] is refreshed; null: never. */
internal fun refreshTime(start: Instant, expiresAt: Instant?): Instant? {
  if (expiresAt == null) return null
  val lifetime = expiresAt.toEpochMilli() - start.toEpochMilli()
  return expiresAt.minusMillis(minOf(MAX_REFRESH_MARGIN_MS, lifetime / 10))
}

/**
 * Holds one access token and refreshes it: before it expires, and when an endpoint rejects it. Only
 * one fetch runs at a time; callers that need a token meanwhile wait for it.
 */
internal class TokenCache(
    private val fetch: suspend () -> Token,
    private val now: () -> Instant = Instant::now,
) {
  private val mutex = Mutex()
  @Volatile private var token: String? = null
  @Volatile private var refreshAt: Instant? = null

  private fun current(): String? {
    val t = token ?: return null
    val at = refreshAt
    return if (at == null || now().isBefore(at)) t else null
  }

  suspend fun get(): String =
      current()
          ?: mutex.withLock {
            current()
                ?: run {
                  val start = now()
                  val tok = fetch()
                  if (tok.accessToken.isEmpty()) {
                    throw IOException("the token source returned an empty access token")
                  }
                  token = tok.accessToken
                  refreshAt = refreshTime(start, tok.expiresAt)
                  tok.accessToken
                }
          }

  /**
   * Drops the token if it is still the one an endpoint rejected, so concurrent rejections of the
   * same token cause one refresh.
   */
  suspend fun invalidate(rejected: String) {
    mutex.withLock { if (token == rejected) token = null }
  }
}

/** Fetches tokens from an OAuth 2.0 token endpoint. */
internal class OAuth2Source(
    private val cfg: OAuth2Config,
    private val tokenUrl: URI,
    private val transport: Transport,
) {
  @Volatile private var refreshToken: String? = cfg.refreshToken
  private val label = "token endpoint ${redactUrl(tokenUrl.toString())}"

  suspend fun token(): Token {
    val form = linkedMapOf("grant_type" to cfg.grantType.wireName)
    if (cfg.grantType == GrantType.REFRESH_TOKEN) refreshToken?.let { form["refresh_token"] = it }
    if (cfg.scopes.isNotEmpty()) form["scope"] = cfg.scopes.joinToString(" ")
    form.putAll(cfg.params)
    val headers =
        linkedMapOf(
            "Content-Type" to "application/x-www-form-urlencoded",
            "Accept" to "application/json",
        )
    val secret = cfg.clientSecret
    if (secret != null && cfg.clientAuth == ClientAuth.BASIC) {
      // RFC 6749 section 2.3.1: the credentials are form-encoded before Basic encoding.
      val credentials = "${formEscape(cfg.clientId)}:${formEscape(secret)}"
      headers["Authorization"] =
          "Basic " + Base64.getEncoder().encodeToString(credentials.toByteArray(Charsets.UTF_8))
    } else {
      form["client_id"] = cfg.clientId
      if (secret != null) form["client_secret"] = secret
    }

    val start = Instant.now()
    val resp =
        transport.send(
            transport.rewrite(tokenUrl),
            "POST",
            headers,
            formEncode(form).toByteArray(Charsets.UTF_8),
            label,
        )
    if (resp.status !in 200..299) {
      throw HttpStatusException("$label: ${tokenError(resp.status, resp.body)}", resp.status)
    }
    val body =
        runCatching { Json.parseToJsonElement(resp.body).jsonObject }.getOrNull()
            ?: throw IOException("$label: the response is not a JSON token response")
    val accessToken =
        body.string("access_token") ?: throw IOException("$label: the response has no access_token")
    val tokenType = body.string("token_type")
    if (tokenType != null && !tokenType.equals("bearer", ignoreCase = true)) {
      throw IOException("$label: token_type \"$tokenType\" is not supported; want Bearer")
    }
    val expiresIn =
        (body["expires_in"] as? JsonPrimitive)?.let {
          it.doubleOrNull ?: it.contentOrNull?.toDoubleOrNull()
        }
    val expiresAt = expiresIn?.takeIf { it > 0 }?.let { start.plusMillis((it * 1000).toLong()) }
    body.string("refresh_token")?.let { rotated ->
      val changed = rotated != refreshToken
      refreshToken = rotated
      if (changed) cfg.onRefreshToken?.invoke(rotated)
    }
    return Token(accessToken, expiresAt)
  }
}

private fun JsonObject.string(key: String): String? =
    (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }

/**
 * Describes a failed token response by its status and its RFC 6749 error code and description,
 * which carry no secrets.
 */
private fun tokenError(status: Int, text: String): String {
  val e = runCatching { Json.parseToJsonElement(text).jsonObject }.getOrNull()
  val code = e?.string("error") ?: return "HTTP $status"
  val description = e.string("error_description")
  return "HTTP $status: $code" + (description?.let { " ($it)" } ?: "")
}
