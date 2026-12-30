package io.eventspec.analytics.eventspec

import io.eventspec.analytics.*
import java.io.OutputStreamWriter
import java.net.HttpURLConnection
import java.net.URL
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.min
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive

// These keep a request below what servers accept: event-spec Cloud takes 500 events and 1 MiB.
internal const val MAX_REQUEST_EVENTS = 500
private const val MAX_REQUEST_BYTES = 900_000

private val RETRYABLE_STATUSES = setOf(429, 500, 502, 503, 504)

// StatusException is an answer other than 2xx.
private class StatusException(val status: Int, url: String) :
    Exception("event-spec provider: unexpected status $status from $url")

// canSucceedLater is true for network errors and for answers that are worth another try.
private fun canSucceedLater(e: Exception) = e !is StatusException || e.status in RETRYABLE_STATUSES

// QueuedEvent is a call as it goes into a batch: its JSON, and how many bytes that is.
private class QueuedEvent(val event: StoredEvent) {
  val json = event.json
  val bytes = json.encodeToByteArray().size
}

// EventSpecProvider is a thin-client Provider that forwards every analytics call
// to an event-spec runtime ingestion server over HTTP.
//
// Calls are queued and sent in batches: when a batch is full, by the call that fills it, and
// every flushIntervalMs, in scope. Call shutdown() before the program ends, or the events
// still in the queue are lost.
//
// With an eventStore, events that can't be sent go there and are sent later.
//
// Capabilities: Track ?, Identify ?, Group ?, Page ?, Alias ?.
class EventSpecProvider(
    private val config: EventSpecConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {

  private val json = Json { encodeDefaults = false }
  private val pc = config.providerConfig
  private val rc = pc.retryConfig
  private val rl = pc.rateLimitConfig
  private val effectiveBaseUrl = resolveEndpoint(config.baseUrl, pc)
  private val rateLimitIntervalMs: Long =
      if (rl.requestsPerSecond > 0) 1000L / rl.requestsPerSecond else 0L
  private val rateMutex = Mutex()
  private var nextSendTime = 0L
  private val closed = AtomicBoolean(false)
  private val lastQueued = AtomicLong(0)
  private val queue =
      EventQueue<QueuedEvent>(
          onFlush = ::sendBatch,
          opts =
              QueueOptions(
                  maxSize = pc.maxQueueSize,
                  batchSize = min(pc.batchSize, MAX_REQUEST_EVENTS),
                  flushIntervalMs = pc.flushIntervalMs,
                  overflowPolicy = pc.overflowPolicy,
              ),
          scope = scope,
      )
  // Null without a store, as on a server.
  private val unsent: UnsentEvents? =
      config.eventStore?.let { store ->
        UnsentEvents(
            store = store,
            scope = scope,
            retryMs = if (pc.flushIntervalMs > 0) pc.flushIntervalMs else 10_000,
            drain = { queue.drain().map { it.event } },
            send = { events -> sendBatch(events.map(::QueuedEvent)) },
        )
      }

  init {
    unsent?.let { config.eventStore?.connect(it) }
  }

  override fun metadata() =
      ProviderMetadata(
          name = "event-spec",
          version = "1.0.0",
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

  override suspend fun track(msg: TrackMessage) {
    checkOpen()
    enqueue(
        msg.messageId,
        json.encodeToString(
            TrackItem(
                type = "track",
                messageId = msg.messageId.ifEmpty { null },
                eventName = msg.eventName,
                properties = toJson(msg.properties, "properties"),
                context =
                    ContextPayload(
                        userId = msg.userId.ifEmpty { null },
                        anonymousId = msg.anonymousId.ifEmpty { null },
                        attributes = buildAttributes(msg.context),
                    ),
                timestamp = msg.timestamp.toString(),
            ),
        ),
    )
  }

  override suspend fun identify(msg: IdentifyMessage) {
    checkOpen()
    enqueue(
        msg.messageId,
        json.encodeToString(
            IdentifyItem(
                type = "identify",
                messageId = msg.messageId.ifEmpty { null },
                userId = msg.userId.ifEmpty { null },
                traits = toJson(msg.traits, "traits"),
                context =
                    ContextPayload(
                        anonymousId = msg.anonymousId.ifEmpty { null },
                        attributes = buildAttributes(msg.context),
                    ),
                timestamp = msg.timestamp.toString(),
            ),
        ),
    )
  }

  override suspend fun group(msg: GroupMessage) {
    checkOpen()
    enqueue(
        msg.messageId,
        json.encodeToString(
            GroupItem(
                type = "group",
                messageId = msg.messageId.ifEmpty { null },
                groupId = msg.groupId,
                traits = toJson(msg.traits, "traits"),
                context =
                    ContextPayload(
                        userId = msg.userId.ifEmpty { null },
                        anonymousId = msg.anonymousId.ifEmpty { null },
                        attributes = buildAttributes(msg.context),
                    ),
                timestamp = msg.timestamp.toString(),
            ),
        ),
    )
  }

  override suspend fun page(msg: PageMessage) {
    checkOpen()
    enqueue(
        msg.messageId,
        json.encodeToString(
            PageItem(
                type = "page",
                messageId = msg.messageId.ifEmpty { null },
                name = msg.name,
                properties = toJson(msg.properties, "properties"),
                context =
                    ContextPayload(
                        userId = msg.userId.ifEmpty { null },
                        anonymousId = msg.anonymousId.ifEmpty { null },
                        attributes = buildAttributes(msg.context),
                    ),
                timestamp = msg.timestamp.toString(),
            ),
        ),
    )
  }

  override suspend fun alias(msg: AliasMessage) {
    checkOpen()
    enqueue(
        msg.messageId,
        json.encodeToString(
            AliasItem(
                type = "alias",
                messageId = msg.messageId.ifEmpty { null },
                userId = msg.userId.ifEmpty { null },
                previousId = msg.previousId.ifEmpty { null },
                timestamp = msg.timestamp.toString(),
            ),
        ),
    )
  }

  // flush sends every queued call, then asks the server to send on what it holds itself.
  override suspend fun flush() {
    checkOpen()
    queue.flushAll()
    unsent?.sendStored(wait = true)?.let { throw it }
    post("/v1/flush", json.encodeToString(FlushRequest(source = config.source)))
  }

  // shutdown does what flush does, then every later call throws.
  override suspend fun shutdown() {
    if (!closed.compareAndSet(false, true)) {
      throw IllegalStateException("event-spec provider: already shut down")
    }
    unsent?.close()
    queue.shutdown()
    unsent?.sendStored(wait = true)?.let { throw it }
    post("/v1/flush", json.encodeToString(FlushRequest(source = config.source)))
  }

  private suspend fun enqueue(messageId: String, event: String) {
    // Later than the one before it, as stored events are sent in this order.
    val time = lastQueued.updateAndGet { maxOf(System.currentTimeMillis(), it + 1) }
    val id = messageId.ifEmpty { UUID.randomUUID().toString() }
    queue.enqueue(QueuedEvent(StoredEvent(id, time, event)))
  }

  // sendBatch sends queued calls in as many requests as their size needs.
  private suspend fun sendBatch(events: List<QueuedEvent>) {
    unsent?.starts(events.map { it.event })
    val requests = mutableListOf<MutableList<QueuedEvent>>()
    var size = MAX_REQUEST_BYTES
    for (event in events) {
      if (size + event.bytes > MAX_REQUEST_BYTES) {
        requests += mutableListOf<QueuedEvent>()
        size = 0
      }
      requests.last() += event
      size += event.bytes + 1 // the comma
    }
    try {
      sendEach(requests)
    } catch (e: CancellationException) {
      unsent?.unsent(events.map { it.event }, noNetwork = false)
      throw e
    }
  }

  // sendEach sends every request, also after one that fails; the first error is thrown at the
  // end.
  private suspend fun sendEach(requests: List<List<QueuedEvent>>) {
    var firstError: Exception? = null
    for (events in requests) {
      try {
        sendEvents(events)
      } catch (e: CancellationException) {
        throw e
      } catch (e: Exception) {
        firstError = firstError ?: e
      }
    }
    firstError?.let { throw it }
  }

  // sendEvents sends one request. A server can refuse a whole request because of one event in
  // it, so a refused request is sent again as two halves, down to the event at fault. The
  // events keep their message IDs, so one that did arrive the first time isn't counted twice.
  private suspend fun sendEvents(events: List<QueuedEvent>) {
    val source = JsonPrimitive(config.source)
    try {
      post(
          "/v1/batch",
          events.joinToString(",", """{"source":$source,"events":[""", "]}") { it.json },
      )
      unsent?.settled(events.map { it.event })
    } catch (e: CancellationException) {
      throw e
    } catch (e: Exception) {
      val refused = e is StatusException && e.status in setOf(400, 413)
      if (!refused || events.size < 2) {
        if (canSucceedLater(e)) unsent?.unsent(events.map { it.event })
        else unsent?.settled(events.map { it.event })
        throw e
      }
      val half = events.size / 2
      sendEach(listOf(events.take(half), events.drop(half)))
    }
  }

  private fun checkOpen() {
    if (closed.get()) throw IllegalStateException("event-spec provider: already shut down")
  }

  // post is the internal dispatch — does not check the closed state. Callers are responsible.
  private suspend fun post(path: String, body: String) {
    if (rateLimitIntervalMs > 0) {
      val waitUntil = rateMutex.withLock {
        val now = System.currentTimeMillis()
        val next = maxOf(now, nextSendTime)
        nextSendTime = next + rateLimitIntervalMs
        next
      }
      val now = System.currentTimeMillis()
      if (waitUntil > now) delay(waitUntil - now)
    }

    var lastError: Exception? = null
    var backoff = rc.initialBackoffMs
    for (attempt in 0..rc.maxRetries) {
      if (attempt > 0) {
        val delayMs = if (rc.jitter) (backoff * (0.5 + Math.random() * 0.5)).toLong() else backoff
        delay(delayMs)
        backoff = min((backoff.toDouble() * rc.multiplier).toLong(), rc.maxBackoffMs)
      }
      try {
        postJson(effectiveBaseUrl + path, body)
        return
      } catch (e: CancellationException) {
        throw e
      } catch (e: Exception) {
        lastError = e
        if (!canSucceedLater(e)) break
      }
    }
    throw lastError ?: Exception("event-spec provider: request to $path failed")
  }

  private suspend fun postJson(url: String, body: String) =
      withContext(Dispatchers.IO) {
        val conn = URL(url).openConnection() as HttpURLConnection
        try {
          conn.requestMethod = "POST"
          pc.requestHeaders?.invoke()?.forEach { (k, v) -> conn.setRequestProperty(k, v) }
          conn.setRequestProperty("Content-Type", "application/json")
          conn.setRequestProperty("Accept", "application/json")
          conn.setRequestProperty("Authorization", "Bearer ${config.apiKey}")
          conn.doOutput = true
          conn.connectTimeout = 10_000
          conn.readTimeout = 30_000

          OutputStreamWriter(conn.outputStream, Charsets.UTF_8).use { it.write(body) }

          val status = conn.responseCode
          if (status < 200 || status >= 300) {
            throw StatusException(status, url)
          }
        } finally {
          conn.disconnect()
        }
      }

  // toJson keeps every value's JSON type, as the Go and TypeScript providers do. Strings are
  // not truncated: length limits are a vendor concern, not the server's. An empty map is
  // omitted, like Go's omitempty.
  private fun toJson(values: Map<String, Any?>, path: String): JsonObject? =
      if (values.isEmpty()) null else JsonValues.toJsonObject(values, path)

  // buildAttributes puts the message context back into one attributes map, each field under the
  // attribute name the client took it from, so the relay's client sees the attributes the app
  // set and gives its providers the same context. extra values keep their JSON types.
  private fun buildAttributes(mc: MessageContext): JsonObject? {
    val attrs = mutableMapOf<String, JsonElement>()
    for ((name, value) in
        listOf(
            "user_agent" to mc.userAgent,
            "ip_address" to mc.ipAddress,
            "locale" to mc.locale,
            "timezone" to mc.timezone,
        )) {
      value?.takeIf { it.isNotEmpty() }?.let { attrs[name] = JsonPrimitive(it) }
    }
    for ((name, value) in
        listOf(
            "library" to mc.library,
            "app" to mc.app,
            "device" to mc.device,
            "os" to mc.os,
            "network" to mc.network,
            "screen" to mc.screen,
        )) {
      value
          ?.takeIf { it.isNotEmpty() }
          ?.let { attrs[name] = JsonValues.toJsonObject(it, "context.$name") }
    }
    mc.extra?.let { attrs.putAll(JsonValues.toJsonObject(it, "context.extra")) }
    return if (attrs.isEmpty()) null else JsonObject(attrs)
  }
}

// resolveEndpoint computes the effective base URL, applying proxy rewriting from pc.
internal fun resolveEndpoint(baseUrl: String, pc: ProviderConfig): String {
  val proxyUrl = pc.proxyUrl ?: return baseUrl
  return when (pc.proxyMode) {
    ProxyMode.REVERSE_PROXY -> {
      try {
        val proxy = URL(proxyUrl)
        val target = URL(baseUrl)
        val basePath = proxy.path.trimEnd('/')
        val provPath = target.path.trimStart('/')
        val newPath =
            when {
              basePath.isEmpty() && provPath.isEmpty() -> ""
              basePath.isEmpty() -> "/$provPath"
              provPath.isEmpty() -> basePath
              else -> "$basePath/$provPath"
            }
        val port = if (proxy.port != -1) ":${proxy.port}" else ""
        val query = target.query?.let { "?$it" }.orEmpty()
        "${proxy.protocol}://${proxy.host}${port}${newPath}$query"
      } catch (e: Exception) {
        baseUrl
      }
    }
    ProxyMode.CUSTOM -> proxyUrl
    ProxyMode.DIRECT -> baseUrl
  }
}
