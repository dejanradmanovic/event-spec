package io.eventspec.analytics.rudderstack

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import java.time.Instant
import java.util.Base64
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers

private const val VERSION = "0.1.0"

private const val BATCH_PATH = "/v1/batch"

private val RETRYABLE = setOf(429, 500, 502, 503, 504)

/** The body is {"batch":[...]}. */
private val OVERHEAD = """{"batch":[]}""".length

/**
 * Sends analytics calls to a RudderStack data plane. Capabilities: track, identify, group, page and
 * alias. Every call is queued and sent to /v1/batch in the order the calls were made, in requests
 * of up to batchSize messages and [RudderStackConfig.MAX_REQUEST_BYTES]. A call larger than
 * [RudderStackConfig.MAX_MESSAGE_BYTES] is rejected when it is made.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class RudderStackProvider(
    config: RudderStackConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val auth: String
  private val host: String
  private val endpoint: String
  private val channel: String
  private val transport = Transport(config.providerConfig, config.timeoutMs)
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Encoded>
  private val description = config.toString()

  /** The clock for each message's sentAt. */
  internal var now: () -> Instant = Instant::now

  init {
    require(config.apiKey.isNotEmpty()) {
      "rudderstack: apiKey is required: the RudderStack source's write key"
    }
    auth =
        "Basic " +
            Base64.getEncoder().encodeToString("${config.apiKey}:".toByteArray(Charsets.UTF_8))
    val raw = config.dataPlaneUrl.trim()
    require(raw.isNotEmpty()) {
      "rudderstack: dataPlaneUrl is required: the workspace's data plane, from RudderStack's Connections page"
    }
    val u = runCatching { URI(raw) }.getOrNull()
    require(u != null && (u.scheme == "http" || u.scheme == "https") && !u.host.isNullOrEmpty()) {
      "rudderstack: dataPlaneUrl: want an http or https URL"
    }
    // Not quoted: the URL holds credentials.
    require(u.rawUserInfo == null) {
      "rudderstack: dataPlaneUrl: credentials don't go in the URL; set apiKey to the write key"
    }
    require(u.rawQuery == null) { "rudderstack: dataPlaneUrl: want a URL without a query" }
    host = "${u.scheme}://${u.rawAuthority}${u.rawPath.orEmpty()}".trimEnd('/')
    endpoint = host + BATCH_PATH
    channel = config.channel.trim().ifEmpty { RudderStackConfig.DEFAULT_CHANNEL }

    val pc = config.providerConfig
    rateLimiter = RateLimiter(pc.rateLimitConfig.requestsPerSecond, pc.rateLimitConfig.burstSize)
    queue =
        EventQueue(
            onFlush = ::sendBatch,
            opts =
                QueueOptions(
                    batchSize = if (pc.batchSize > 0) pc.batchSize else 100,
                    flushIntervalMs = pc.flushIntervalMs,
                    maxSize = pc.maxQueueSize,
                    overflowPolicy = pc.overflowPolicy,
                ),
            scope = scope,
        )
  }

  override fun metadata() =
      ProviderMetadata(
          name = "rudderstack",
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

  /** Queues a track call as a RudderStack track message. */
  override suspend fun track(msg: TrackMessage) = enqueue(Queued.Track(msg))

  /** Queues an identify call as a RudderStack identify message. */
  override suspend fun identify(msg: IdentifyMessage) = enqueue(Queued.Identify(msg))

  /** Queues a group call as a RudderStack group message. */
  override suspend fun group(msg: GroupMessage) = enqueue(Queued.Group(msg))

  /** Queues a page call as a RudderStack page message. */
  override suspend fun page(msg: PageMessage) = enqueue(Queued.Page(msg))

  /** Queues an alias call as a RudderStack alias message, which links previousId to userId. */
  override suspend fun alias(msg: AliasMessage) = enqueue(Queued.Alias(msg))

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with the secrets redacted. */
  override fun toString(): String =
      description.replaceFirst("RudderStackConfig", "RudderStackProvider")

  /**
   * Checks the call and encodes it now, so a call RudderStack would reject is reported for that
   * call instead of failing a whole batch later.
   */
  private suspend fun enqueue(q: Queued) {
    q.problem()?.let { throw IllegalArgumentException("rudderstack: $it") }
    val e = q.encodeMessage(channel)
    require(e.bytes <= RudderStackConfig.MAX_MESSAGE_BYTES) {
      "rudderstack: the ${q.type} call is ${e.bytes} bytes as JSON; " +
          "the most a message may be is ${RudderStackConfig.MAX_MESSAGE_BYTES}"
    }
    queue.enqueue(e)
  }

  /**
   * Sends the queued calls in order, in requests whose body stays within
   * [RudderStackConfig.MAX_REQUEST_BYTES]; the queue hands over at most batchSize calls at a time.
   * Every message of a flush carries the same sentAt. Every request is attempted; a failure is
   * thrown, and several are thrown as one exception naming each, with the others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Encoded>) {
    val sentAt = timestamp(now())
    val errors = mutableListOf<Exception>()
    var chunk = mutableListOf<String>()
    var size = OVERHEAD
    suspend fun send() {
      if (chunk.isNotEmpty()) {
        try {
          post(chunk)
        } catch (e: IOException) {
          errors += e
        }
      }
      chunk = mutableListOf()
      size = OVERHEAD
    }
    for (item in items) {
      // The comma before every message but the first.
      var add = if (chunk.isNotEmpty()) item.bytes + 1 else item.bytes
      if (chunk.isNotEmpty() && size + add > RudderStackConfig.MAX_REQUEST_BYTES) {
        send()
        add = item.bytes
      }
      chunk += item.withSentAt(sentAt)
      size += add
    }
    send()
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "rudderstack: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  /** Posts one batch with the transport's retries. */
  private suspend fun post(messages: List<String>) {
    val body = """{"batch":[${messages.joinToString(",")}]}"""
    rateLimiter.acquire()
    val label = "rudderstack: batch to $host"
    val resp =
        transport.send(
            transport.rewrite(endpoint),
            mapOf("Content-Type" to "application/json", "Authorization" to auth),
            body.toByteArray(Charsets.UTF_8),
            label,
            RETRYABLE,
        )
    if (resp.status in 200..299) return
    val reason =
        when (resp.status) {
          in 300..399 -> ": redirects are not followed"
          400 -> ": RudderStack rejected the batch as malformed"
          401 ->
              ": RudderStack rejected the write key; check apiKey and that it belongs to this data plane's workspace"
          404 -> ": the source is disabled, or the URL is not a RudderStack data plane"
          413 -> ": the request is too large; lower batchSize"
          else -> ""
        }
    throw HttpStatusException("$label: HTTP ${resp.status}$reason", resp.status)
  }
}
