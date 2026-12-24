package io.eventspec.analytics.generichttp

import io.eventspec.analytics.ProviderConfig
import io.eventspec.analytics.ProxyMode
import java.io.IOException
import java.net.HttpRetryException
import java.net.HttpURLConnection
import java.net.URI
import java.net.URLDecoder
import java.net.URLEncoder
import java.util.Base64
import kotlin.math.min
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** A response with a status the provider doesn't treat as success. */
class HttpStatusException(message: String, val status: Int) : IOException(message)

internal class Response(val status: Int, val body: String)

private val RETRYABLE = setOf(429, 500, 502, 503, 504)

/** A token bucket: up to [burst] requests at once, then [rate] per second. */
internal class RateLimiter(requestsPerSecond: Int, burstSize: Int) {
  private val rate = if (requestsPerSecond > 0) requestsPerSecond.toDouble() else 30.0
  private val burst = if (burstSize > 0) burstSize.toDouble() else rate * 2
  private var tokens = burst
  private var last = System.nanoTime()
  private val mutex = Mutex()

  suspend fun acquire() {
    while (true) {
      val wait = mutex.withLock {
        val now = System.nanoTime()
        tokens = min(burst, tokens + (now - last) / 1e9 * rate)
        last = now
        if (tokens >= 1) {
          tokens -= 1
          return
        }
        ((1 - tokens) / rate * 1000).toLong().coerceAtLeast(1)
      }
      delay(wait)
    }
  }
}

/**
 * Sends requests with retry and backoff on network errors, 429 and 5xx, a timeout, the proxy
 * settings, and no redirects: a redirect would send the request's headers, credentials included, to
 * whatever address the response names.
 */
internal class Transport(private val pc: ProviderConfig, private val timeoutMs: Int) {
  private val rc = pc.retryConfig

  /** Applies the proxy mode to a request URL. */
  fun rewrite(target: URI): String {
    val proxyUrl = pc.proxyUrl ?: return target.toString()
    return when (pc.proxyMode) {
      ProxyMode.DIRECT -> target.toString()
      ProxyMode.CUSTOM -> proxyUrl
      ProxyMode.REVERSE_PROXY -> {
        val proxy = URI(proxyUrl)
        val proxyPath = proxy.rawPath.orEmpty()
        val path =
            if (proxyPath.isEmpty() || proxyPath == "/") target.rawPath.orEmpty()
            else proxyPath.trimEnd('/') + "/" + target.rawPath.orEmpty().trimStart('/')
        buildString {
          append(proxy.scheme).append("://")
          target.rawUserInfo?.let { append(it).append('@') }
          append(proxy.rawAuthority.substringAfter('@'))
          append(path)
          target.rawQuery?.let { append('?').append(it) }
        }
      }
    }
  }

  /**
   * Makes the request, retrying a network error, 429 or 5xx with the same body, and returns the
   * final response whatever its status. [label] names the request in errors.
   */
  suspend fun send(
      url: String,
      method: String,
      headers: Map<String, String>,
      body: ByteArray,
      label: String,
  ): Response {
    val (target, allHeaders) = moveCredentials(url, headers)
    var backoff = rc.initialBackoffMs
    var lastError: IOException? = null
    for (attempt in 0..rc.maxRetries) {
      if (attempt > 0) {
        delay(if (rc.jitter) (backoff * (0.5 + Math.random() * 0.5)).toLong() else backoff)
        backoff = min((backoff * rc.multiplier).toLong(), rc.maxBackoffMs)
      }
      val resp =
          try {
            request(target, method, allHeaders, body)
          } catch (e: IOException) {
            // The exception can quote the URL, which may carry credentials: keep only its kind.
            lastError = IOException("$label: request failed (${e.javaClass.simpleName})")
            continue
          }
      if (resp.status !in RETRYABLE) return resp
      lastError =
          HttpStatusException(
              "$label: HTTP ${resp.status} after attempt ${attempt + 1}",
              resp.status,
          )
    }
    throw lastError ?: IOException("$label: request failed")
  }

  private suspend fun request(
      url: String,
      method: String,
      headers: Map<String, String>,
      body: ByteArray,
  ): Response =
      withContext(Dispatchers.IO) {
        val conn = URI(url).toURL().openConnection() as HttpURLConnection
        try {
          conn.requestMethod = method
          conn.instanceFollowRedirects = false
          conn.connectTimeout = timeoutMs
          conn.readTimeout = timeoutMs
          pc.requestHeaders?.invoke()?.forEach { (k, v) -> conn.setRequestProperty(k, v) }
          headers.forEach { (k, v) -> conn.setRequestProperty(k, v) }
          // HttpURLConnection's own default lists image types; fetch's is this.
          if (conn.getRequestProperty("Accept") == null) conn.setRequestProperty("Accept", "*/*")
          conn.doOutput = true
          conn.setFixedLengthStreamingMode(body.size)
          conn.outputStream.use { it.write(body) }
          val status =
              try {
                conn.responseCode
              } catch (e: HttpRetryException) {
                // A 401 with WWW-Authenticate, in streaming mode, arrives as this exception.
                return@withContext Response(e.responseCode(), "")
              }
          val stream = if (status >= 400) conn.errorStream else conn.inputStream
          val text = stream?.use { it.readNBytes(1 shl 20).toString(Charsets.UTF_8) }.orEmpty()
          Response(status, text)
        } finally {
          conn.disconnect()
        }
      }
}

/**
 * Takes user:password out of a URL and sends them as HTTP Basic credentials, as Go's client does,
 * unless the request already has an Authorization header.
 */
private fun moveCredentials(
    url: String,
    headers: Map<String, String>,
): Pair<String, Map<String, String>> {
  val u = URI(url)
  val userInfo = u.rawUserInfo ?: return url to headers
  val stripped =
      URI(u.scheme, null, u.host, u.port, null, null, null).toString() +
          u.rawPath.orEmpty() +
          (u.rawQuery?.let { "?$it" } ?: "")
  if (headers.keys.any { it.equals("Authorization", ignoreCase = true) }) return stripped to headers
  val decoded = URLDecoder.decode(userInfo.replace("+", "%2B"), Charsets.UTF_8)
  val basic = "Basic " + Base64.getEncoder().encodeToString(decoded.toByteArray(Charsets.UTF_8))
  return stripped to (headers + ("Authorization" to basic))
}

/** Parses an absolute http or https URL, or throws naming [field]. */
internal fun parseAbsolute(field: String, raw: String?): URI {
  require(!raw.isNullOrBlank()) { "generic-http: $field is required" }
  val u = runCatching { URI(raw) }.getOrNull()
  require(u != null && (u.scheme == "http" || u.scheme == "https") && !u.host.isNullOrEmpty()) {
    "generic-http: $field: want an absolute http or https URL, got ${redactUrl(raw)}"
  }
  return u
}

/**
 * Returns an absolute endpoint as is, and joins a path to [base], keeping base's path. A query in
 * either is kept; the endpoint's values win, and a merged query is written with its keys sorted, as
 * the Go provider writes it.
 */
internal fun resolveEndpoint(field: String, base: URI, endpoint: String): URI {
  if (endpoint.startsWith("http://") || endpoint.startsWith("https://")) {
    return parseAbsolute(field, endpoint)
  }
  require(
      !Regex("^[A-Za-z][A-Za-z0-9+.-]*:").containsMatchIn(endpoint) && !endpoint.startsWith("//"),
  ) {
    "generic-http: $field: want a path such as /v1/track or an absolute http or https URL, " +
        "got ${redactUrl(endpoint, relative = true)}"
  }
  val noFragment = endpoint.substringBefore('#')
  val path = noFragment.substringBefore('?')
  val query = noFragment.substringAfter('?', "")
  val joinedPath = base.rawPath.orEmpty().trimEnd('/') + "/" + path.trimStart('/')
  val mergedQuery =
      if (query.isEmpty()) base.rawQuery
      else {
        val merged = sortedMapOf<String, List<String>>()
        parseQuery(base.rawQuery).forEach { (k, v) -> merged[k] = v }
        parseQuery(query).forEach { (k, v) -> merged[k] = v }
        merged
            .flatMap { (k, vs) -> vs.map { "${formEscape(k)}=${formEscape(it)}" } }
            .joinToString("&")
      }
  return URI(
      buildString {
        append(base.scheme).append("://").append(base.rawAuthority).append(joinedPath)
        if (!mergedQuery.isNullOrEmpty()) append('?').append(mergedQuery)
      },
  )
}

private fun parseQuery(raw: String?): Map<String, List<String>> {
  if (raw.isNullOrEmpty()) return emptyMap()
  val out = linkedMapOf<String, MutableList<String>>()
  for (pair in raw.split('&')) {
    if (pair.isEmpty()) continue
    val k = URLDecoder.decode(pair.substringBefore('='), Charsets.UTF_8)
    val v = URLDecoder.decode(pair.substringAfter('=', ""), Charsets.UTF_8)
    out.getOrPut(k) { mutableListOf() } += v
  }
  return out
}

/**
 * Keeps a URL's scheme, host and path, and hides its credentials and query values, which can hold
 * secrets. With [relative], a path such as `/v1/track?sig=x` is accepted too.
 */
internal fun redactUrl(raw: String, relative: Boolean = false): String {
  val u = runCatching { URI(raw) }.getOrNull() ?: return "[unparseable URL]"
  if (u.scheme == null && !relative) return "[unparseable URL]"
  val query = parseQuery(u.rawQuery).keys.joinToString("&") { "${formEscape(it)}=redacted" }
  return buildString {
    if (u.scheme != null) {
      append(u.scheme).append("://")
      if (u.rawUserInfo != null) append("redacted@")
      append(u.host.orEmpty())
      if (u.port != -1) append(':').append(u.port)
    }
    append(u.rawPath.orEmpty())
    if (query.isNotEmpty()) append('?').append(query)
  }
}

/**
 * Encodes [s] for application/x-www-form-urlencoded as Go's url.QueryEscape does: every byte but
 * letters, digits and -_.~ is escaped, and a space is '+'.
 */
internal fun formEscape(s: String): String =
    URLEncoder.encode(s, Charsets.UTF_8).replace("*", "%2A").replace("%7E", "~")

/** Encodes [values] with the keys sorted, as Go's url.Values.Encode does. */
internal fun formEncode(values: Map<String, String>): String =
    values.toSortedMap().entries.joinToString("&") { (k, v) -> "${formEscape(k)}=${formEscape(v)}" }
