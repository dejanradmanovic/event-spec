package io.eventspec.analytics.rudderstack

import io.eventspec.analytics.ProviderConfig
import io.eventspec.analytics.ProxyMode
import java.io.IOException
import java.net.HttpRetryException
import java.net.HttpURLConnection
import java.net.URI
import kotlin.math.min
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext

/** A response with a status the provider doesn't treat as success. */
class HttpStatusException(message: String, val status: Int) : IOException(message)

internal class Response(val status: Int, val body: String)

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
 * Sends requests with retry and backoff, a timeout, the proxy settings, and no redirects: a
 * redirect would send the credentials to whatever address the response names.
 */
internal class Transport(private val pc: ProviderConfig, private val timeoutMs: Int) {
  val retry = pc.retryConfig

  /** Applies the proxy mode to a request URL. */
  fun rewrite(target: String): String {
    val proxyUrl = pc.proxyUrl ?: return target
    val t = URI(target)
    return when (pc.proxyMode) {
      ProxyMode.DIRECT -> target
      ProxyMode.CUSTOM -> proxyUrl
      ProxyMode.REVERSE_PROXY -> {
        val proxy = URI(proxyUrl)
        val proxyPath = proxy.rawPath.orEmpty()
        val path =
            if (proxyPath.isEmpty() || proxyPath == "/") t.rawPath.orEmpty()
            else proxyPath.trimEnd('/') + "/" + t.rawPath.orEmpty().trimStart('/')
        val query = t.rawQuery?.let { "?$it" }.orEmpty()
        "${proxy.scheme}://${proxy.rawAuthority}$path$query"
      }
    }
  }

  /**
   * Makes the request, retrying a network error or a status in [retryable] with the same body, and
   * returns the final response whatever its status. [attemptHeaders] adds the headers that change
   * with each attempt. [label] names the request in errors.
   */
  suspend fun send(
      url: String,
      headers: Map<String, String>,
      body: ByteArray,
      label: String,
      retryable: Set<Int>,
      attemptHeaders: () -> Map<String, String> = { emptyMap() },
  ): Response {
    var backoff = retry.initialBackoffMs
    var lastError: IOException? = null
    for (attempt in 0..retry.maxRetries) {
      if (attempt > 0) {
        delay(if (retry.jitter) (backoff * (0.5 + Math.random() * 0.5)).toLong() else backoff)
        backoff = min((backoff * retry.multiplier).toLong(), retry.maxBackoffMs)
      }
      val resp =
          try {
            request(url, headers + attemptHeaders(), body)
          } catch (e: IOException) {
            // The exception can quote the URL: keep only its kind.
            lastError = IOException("$label: request failed (${e.javaClass.simpleName})")
            continue
          }
      if (resp.status !in retryable) return resp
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
      headers: Map<String, String>,
      body: ByteArray,
  ): Response =
      withContext(Dispatchers.IO) {
        val conn = URI(url).toURL().openConnection() as HttpURLConnection
        try {
          conn.requestMethod = "POST"
          conn.instanceFollowRedirects = false
          conn.connectTimeout = timeoutMs
          conn.readTimeout = timeoutMs
          pc.requestHeaders?.invoke()?.forEach { (k, v) -> conn.setRequestProperty(k, v) }
          headers.forEach { (k, v) -> conn.setRequestProperty(k, v) }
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
