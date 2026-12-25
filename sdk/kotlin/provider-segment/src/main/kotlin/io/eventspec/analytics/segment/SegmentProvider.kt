package io.eventspec.analytics.segment

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import java.time.Instant
import java.util.Base64
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers

private const val VERSION = "0.1.0"

private const val BATCH_PATH = "/v1/batch"

/**
 * The statuses Segment's own libraries send again: the server errors other than 501 and 505, rate
 * limiting (429), and 408, 410 and 460, which Segment uses for transient failures. Every other
 * status fails without a retry.
 */
private val RETRYABLE = setOf(408, 410, 429, 460, 500, 502, 503, 504)

/** The body is {"batch":[...],"sentAt":"2006-01-02T15:04:05.000Z"}. */
private val OVERHEAD = """{"batch":[],"sentAt":""}""".length + "2006-01-02T15:04:05.000Z".length

/** One call, encoded as the JSON of its Segment message. */
internal class Encoded(val json: String, val bytes: Int)

/**
 * Sends analytics calls to Segment. Capabilities: track, identify, group, page and alias. Every
 * call is queued and sent to /v1/batch in the order the calls were made, in requests of up to
 * batchSize messages and [SegmentConfig.MAX_REQUEST_BYTES]. A call larger than
 * [SegmentConfig.MAX_MESSAGE_BYTES] is rejected when it is made.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class SegmentProvider(
    config: SegmentConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val auth: String
  private val host: String
  private val endpoint: String
  private val transport = Transport(config.providerConfig, config.timeoutMs)
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Encoded>
  private val description = config.toString()

  /** The clock for sentAt. */
  internal var now: () -> Instant = Instant::now

  init {
    require(config.apiKey.isNotEmpty()) {
      "segment: apiKey is required: the Segment source's write key"
    }
    auth =
        "Basic " +
            Base64.getEncoder().encodeToString("${config.apiKey}:".toByteArray(Charsets.UTF_8))
    val raw = config.host.trim().ifEmpty { SegmentConfig.US_HOST }
    val u = runCatching { URI(raw) }.getOrNull()
    require(u != null && (u.scheme == "http" || u.scheme == "https") && !u.host.isNullOrEmpty()) {
      "segment: host: want an http or https URL such as ${SegmentConfig.US_HOST}"
    }
    // Not quoted: the URL holds credentials.
    require(u.rawUserInfo == null) {
      "segment: host: credentials don't go in the host; set apiKey to the write key"
    }
    require(u.rawQuery == null) { "segment: host: want a URL without a query" }
    host = "${u.scheme}://${u.rawAuthority}${u.rawPath.orEmpty()}".trimEnd('/')
    endpoint = host + BATCH_PATH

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
          name = "segment",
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

  /** Queues a track call as a Segment track message. */
  override suspend fun track(msg: TrackMessage) = enqueue(Queued.Track(msg))

  /** Queues an identify call as a Segment identify message. */
  override suspend fun identify(msg: IdentifyMessage) = enqueue(Queued.Identify(msg))

  /** Queues a group call as a Segment group message. */
  override suspend fun group(msg: GroupMessage) = enqueue(Queued.Group(msg))

  /** Queues a page call as a Segment page message. */
  override suspend fun page(msg: PageMessage) = enqueue(Queued.Page(msg))

  /** Queues an alias call as a Segment alias message, which links previousId to userId. */
  override suspend fun alias(msg: AliasMessage) = enqueue(Queued.Alias(msg))

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with the secrets redacted. */
  override fun toString(): String = description.replaceFirst("SegmentConfig", "SegmentProvider")

  /**
   * Checks the call and encodes it now, so a call Segment would reject is reported for that call
   * instead of failing a whole batch later.
   */
  private suspend fun enqueue(q: Queued) {
    q.problem()?.let { throw IllegalArgumentException("segment: $it") }
    val json = encode(q.toMessage())
    val bytes = json.toByteArray(Charsets.UTF_8).size
    require(bytes <= SegmentConfig.MAX_MESSAGE_BYTES) {
      "segment: the ${q.type} call is $bytes bytes as JSON; " +
          "Segment takes at most ${SegmentConfig.MAX_MESSAGE_BYTES}"
    }
    queue.enqueue(Encoded(json, bytes))
  }

  /**
   * Sends the queued calls in order, in requests whose body stays within
   * [SegmentConfig.MAX_REQUEST_BYTES]. The queue hands over at most batchSize calls at a time.
   * Every request is attempted; a failure is thrown, and several are thrown as one exception naming
   * each, with the others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Encoded>) {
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
      if (chunk.isNotEmpty() && size + add > SegmentConfig.MAX_REQUEST_BYTES) {
        send()
        add = item.bytes
      }
      chunk += item.json
      size += add
    }
    send()
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "segment: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  /** Posts one batch with the transport's retries. */
  private suspend fun post(messages: List<String>) {
    val body = """{"batch":[${messages.joinToString(",")}],"sentAt":"${timestamp(now())}"}"""
    rateLimiter.acquire()
    val label = "segment: batch to $host"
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
          400 -> ": Segment rejected the batch as malformed or too large"
          401,
          403 ->
              ": Segment rejected the write key; check apiKey and that host is the workspace's region"
          413 -> ": the request is too large; lower batchSize"
          else -> ""
        }
    throw HttpStatusException("$label: HTTP ${resp.status}$reason", resp.status)
  }
}
