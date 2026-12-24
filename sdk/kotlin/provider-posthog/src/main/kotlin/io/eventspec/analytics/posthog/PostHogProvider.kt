package io.eventspec.analytics.posthog

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import java.time.Instant
import java.util.UUID
import java.util.concurrent.atomic.AtomicInteger
import kotlin.math.min
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

private const val VERSION = "0.1.0"
private const val SDK_INFO = "event-spec-kotlin/$VERSION"
private const val CAPTURE_V1_PATH = "/i/v1/analytics/events"
private const val BATCH_PATH = "/batch/"

// PostHog's capture v1 statuses worth another attempt; the legacy batch API retries the usual ones.
private val CAPTURE_V1_RETRYABLE = setOf(404, 408, 429, 500, 502, 503, 504)
private val BATCH_RETRYABLE = setOf(429, 500, 502, 503, 504)

/**
 * Sends analytics calls to PostHog. Capabilities: track, identify, group, page and alias. Every
 * call is queued and sent in batches of up to batchSize events, in the order the calls were made.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class PostHogProvider(
    config: PostHogConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val apiKey: String
  private val host: String
  private val endpoint: String
  private val api = config.api
  private val groupType: String
  private val batchSize: Int
  private val retryable =
      if (config.api == PostHogApi.BATCH) BATCH_RETRYABLE else CAPTURE_V1_RETRYABLE
  private val transport = Transport(config.providerConfig, config.timeoutMs)
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Queued>
  private val description = config.toString()

  /** The clock for created_at and PostHog-Request-Timestamp. */
  internal var now: () -> Instant = Instant::now

  init {
    require(config.apiKey.isNotEmpty()) {
      "posthog: apiKey is required: the PostHog project API key"
    }
    apiKey = config.apiKey
    val raw = config.host.trim().ifEmpty { PostHogConfig.US_HOST }
    val u = runCatching { URI(raw) }.getOrNull()
    require(u != null && (u.scheme == "http" || u.scheme == "https") && !u.host.isNullOrEmpty()) {
      "posthog: host: want an http or https URL such as ${PostHogConfig.US_HOST}"
    }
    // Not quoted: the URL holds credentials.
    require(u.rawUserInfo == null) {
      "posthog: host: credentials don't go in the host; set apiKey to the project API key"
    }
    require(u.rawQuery == null) { "posthog: host: want a URL without a query" }
    host = "${u.scheme}://${u.rawAuthority}${u.rawPath.orEmpty()}".trimEnd('/')
    endpoint = host + if (api == PostHogApi.BATCH) BATCH_PATH else CAPTURE_V1_PATH
    groupType = config.groupType.trim().ifEmpty { PostHogConfig.DEFAULT_GROUP_TYPE }

    val pc = config.providerConfig
    batchSize = if (pc.batchSize > 0) pc.batchSize else 100
    rateLimiter = RateLimiter(pc.rateLimitConfig.requestsPerSecond, pc.rateLimitConfig.burstSize)
    queue =
        EventQueue(
            onFlush = ::sendBatch,
            opts =
                QueueOptions(
                    batchSize = batchSize,
                    flushIntervalMs = pc.flushIntervalMs,
                    maxSize = pc.maxQueueSize,
                    overflowPolicy = pc.overflowPolicy,
                ),
            scope = scope,
        )
  }

  override fun metadata() =
      ProviderMetadata(
          name = "posthog",
          version = VERSION,
          capabilities =
              ProviderCapabilities(
                  track = true,
                  identify = true,
                  group = true,
                  page = true,
                  alias = true,
              ),
      )

  override fun hooks(): List<Hook> = emptyList()

  /** Queues a track call as a PostHog event of the same name. */
  override suspend fun track(msg: TrackMessage) = enqueue(Queued.Track(msg))

  /** Queues a `$identify` event that sets the person's properties. */
  override suspend fun identify(msg: IdentifyMessage) = enqueue(Queued.Identify(msg))

  /** Queues a `$groupidentify` event for the configured group type. */
  override suspend fun group(msg: GroupMessage) = enqueue(Queued.Group(msg))

  /** Queues a `$pageview` event. */
  override suspend fun page(msg: PageMessage) = enqueue(Queued.Page(msg))

  /** Queues a `$create_alias` event, which attaches previousId to userId. */
  override suspend fun alias(msg: AliasMessage) = enqueue(Queued.Alias(msg))

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with the API key redacted. */
  override fun toString(): String = description.replaceFirst("PostHogConfig", "PostHogProvider")

  private suspend fun enqueue(q: Queued) {
    q.problem()?.let { throw IllegalArgumentException("posthog: $it") }
    queue.enqueue(q)
  }

  /**
   * Sends the queued calls in order, in requests of up to batchSize events. Every request is
   * attempted; a failure is thrown, and several are thrown as one exception naming each, with the
   * others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Queued>) {
    val events = items.map { it.toEvent(groupType) }
    val errors = mutableListOf<Exception>()
    for (chunk in events.chunked(batchSize)) {
      try {
        if (api == PostHogApi.BATCH) sendLegacyBatch(chunk) else sendCaptureV1(chunk)
      } catch (e: IOException) {
        errors += e
      }
    }
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "posthog: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  /** Sends [events] to the legacy /batch/ endpoint. */
  private suspend fun sendLegacyBatch(events: List<Event>) {
    val body =
        JsonObject(
            linkedMapOf(
                "api_key" to JsonPrimitive(apiKey),
                "batch" to JsonArray(events.map { it.json }),
            ),
        )
    val resp = post(body, emptyMap())
    if (resp.status !in 200..299) throw statusError(resp.status)
  }

  /**
   * Sends [events] to capture v1, then sends again the events PostHog asks to be retried, with the
   * same request ID, and reports the ones it drops.
   */
  private suspend fun sendCaptureV1(events: List<Event>) {
    val requestId = UUID.randomUUID().toString()
    val attempt = AtomicInteger()
    val attemptHeaders = {
      mapOf(
          "PostHog-Attempt" to attempt.incrementAndGet().toString(),
          "PostHog-Request-Timestamp" to timestamp(now()),
      )
    }
    val headers =
        mapOf(
            "Authorization" to "Bearer $apiKey",
            "PostHog-Sdk-Info" to SDK_INFO,
            "PostHog-Request-Id" to requestId,
        )
    val retry = transport.retry
    var backoff = retry.initialBackoffMs
    val errors = mutableListOf<IOException>()
    fun failure(last: IOException? = null): IOException {
      val all = errors + listOfNotNull(last)
      return if (all.size == 1) all[0]
      else IOException(all.joinToString("; ") { it.message.orEmpty() })
    }

    var pending = events
    var round = 0
    while (true) {
      val body =
          JsonObject(
              linkedMapOf(
                  "created_at" to JsonPrimitive(timestamp(now())),
                  "batch" to JsonArray(pending.map { it.json }),
              ),
          )
      val resp =
          try {
            post(body, headers, attemptHeaders)
          } catch (e: IOException) {
            throw failure(e)
          }
      if (resp.status !in 200..299) throw failure(statusError(resp.status))
      val (toRetry, dropped) = readResults(resp.body, pending)
      dropped?.let { errors += it }
      if (toRetry.isEmpty()) {
        if (errors.isNotEmpty()) throw failure()
        return
      }
      if (round >= retry.maxRetries) {
        throw failure(
            IOException(
                "posthog: ${toRetry.size} events were still not stored after ${round + 1} attempts",
            ),
        )
      }
      delay(backoff)
      backoff = min(backoff * 2, retry.maxBackoffMs)
      pending = toRetry
      round++
    }
  }

  /** Reads capture v1's per-event results: the events to send again, and the ones dropped. */
  private fun readResults(body: String, events: List<Event>): Pair<List<Event>, IOException?> {
    val results =
        runCatching { Json.parseToJsonElement(body).jsonObject["results"] as? JsonObject }
            .getOrNull()
            ?: throw IOException(
                "posthog: capture to $host: the response has no per-event results; " +
                    "check that host is a PostHog ingestion host",
            )
    val retry = mutableListOf<Event>()
    var dropped = 0
    val reasons = sortedSetOf<String>()
    for (ev in events) {
      val r = results[ev.uuid] as? JsonObject ?: continue
      when (r["result"]?.jsonPrimitive?.contentOrNull) {
        "retry" -> retry += ev
        "drop" -> {
          dropped++
          r["details"]
              ?.jsonPrimitive
              ?.contentOrNull
              ?.takeIf { it.isNotEmpty() }
              ?.let { reasons += it }
        }
      }
    }
    if (dropped == 0) return retry to null
    val why = if (reasons.isEmpty()) "" else ": ${reasons.joinToString(", ")}"
    return retry to IOException("posthog: PostHog dropped $dropped of ${events.size} events$why")
  }

  private suspend fun post(
      payload: JsonObject,
      headers: Map<String, String>,
      attemptHeaders: () -> Map<String, String> = { emptyMap() },
  ): Response {
    rateLimiter.acquire()
    return transport.send(
        transport.rewrite(endpoint),
        mapOf("Content-Type" to "application/json", "User-Agent" to SDK_INFO) + headers,
        encode(payload).toByteArray(Charsets.UTF_8),
        "posthog: capture to $host",
        retryable,
        attemptHeaders,
    )
  }

  private fun statusError(status: Int): HttpStatusException {
    val reason =
        when (status) {
          in 300..399 -> ": redirects are not followed"
          401 -> ": PostHog rejected the project API key"
          402 -> ": the PostHog project is over its billing quota"
          413 -> ": the request is too large; lower batchSize"
          else -> ""
        }
    return HttpStatusException("posthog: capture to $host: HTTP $status$reason", status)
  }
}
