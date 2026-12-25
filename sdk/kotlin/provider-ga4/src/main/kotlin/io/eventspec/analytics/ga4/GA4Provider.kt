package io.eventspec.analytics.ga4

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import java.net.URLEncoder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

private const val VERSION = "0.1.0"
private const val GLOBAL_HOST = "https://www.google-analytics.com"
private const val EU_HOST = "https://region1.google-analytics.com"
private const val COLLECT_PATH = "/mp/collect"
private const val DEBUG_PATH = "/debug/mp/collect"

private val RETRYABLE = setOf(429, 500, 502, 503, 504)

private fun utf8(s: String) = s.toByteArray(Charsets.UTF_8).size

/**
 * Sends analytics calls to Google Analytics 4 through the Measurement Protocol.
 *
 * Capabilities: track and page, and identify unless [GA4Config.disableIdentifyUserProperties] is
 * set. group and alias throw [UnsupportedOperationException]. A page call is sent as a page_view
 * event. Every call is queued; a flush sends each user's events in requests of up to
 * [GA4Config.MAX_EVENTS_PER_REQUEST] events and [GA4Config.MAX_REQUEST_BYTES]. A call GA4 would
 * drop fails when it is made.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class GA4Provider(
    config: GA4Config,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val endpoint: String
  private val query: List<Pair<String, String>>
  private val host: String
  private val web: Boolean
  private val debug = config.debug
  private val identify = !config.disableIdentifyUserProperties
  private val maxValue =
      if (config.analytics360) GA4Config.MAX_VALUE_LENGTH_360 else GA4Config.MAX_VALUE_LENGTH
  private val batchSize: Int
  private val users = Users(GA4Config.MAX_REMEMBERED_USERS)
  private val transport = Transport(config.providerConfig, config.timeoutMs)
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Queued>
  private val description = config.toString().replaceFirst("GA4Config", "GA4Provider")

  init {
    require(config.apiKey.isNotEmpty()) {
      "ga4: apiKey is required: the data stream's Measurement Protocol API secret"
    }
    val measurementId = config.measurementId.trim()
    val firebaseAppId = config.firebaseAppId.trim()
    require(measurementId.isEmpty() || firebaseAppId.isEmpty()) {
      "ga4: set measurementId for a web data stream or firebaseAppId for an app data stream, not both"
    }
    require(measurementId.isNotEmpty() || firebaseAppId.isNotEmpty()) {
      "ga4: measurementId (a web data stream) or firebaseAppId (an app data stream) is required"
    }
    web = measurementId.isNotEmpty()
    query =
        listOf(
            "api_secret" to config.apiKey,
            if (web) "measurement_id" to measurementId else "firebase_app_id" to firebaseAppId,
        )
    val base = if (config.region == Region.EU) EU_HOST else GLOBAL_HOST
    endpoint = base + if (debug) DEBUG_PATH else COLLECT_PATH
    host = base.removePrefix("https://")

    val pc = config.providerConfig
    batchSize =
        if (pc.batchSize in 1..GA4Config.MAX_EVENTS_PER_REQUEST) pc.batchSize
        else GA4Config.MAX_EVENTS_PER_REQUEST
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
          name = "ga4",
          version = VERSION,
          capabilities =
              ProviderCapabilities(
                  track = true,
                  identify = identify,
                  group = false,
                  page = true,
                  alias = false,
              ),
      )

  override fun hooks(): List<Hook> = emptyList()

  /** Queues a track call as a GA4 event of the same name. */
  override suspend fun track(msg: TrackMessage) = enqueue(Queued.Track(msg))

  /**
   * Keeps the user's traits, to send as user_properties with the user's later events, which are
   * matched by user ID, or by anonymous ID when the call has none. The traits are checked now;
   * nothing is sent until the user's next event. With [GA4Config.disableIdentifyUserProperties] it
   * throws [UnsupportedOperationException].
   */
  override suspend fun identify(msg: IdentifyMessage) {
    if (!identify) throw UnsupportedOperationException("identify")
    require(userKey(msg.userId, msg.anonymousId).isNotEmpty()) {
      "ga4: the identify call has neither a user ID nor an anonymous ID"
    }
    val traits = checkUserProperties(msg.traits)
    require(traits.size <= GA4Config.MAX_USER_PROPERTIES) {
      "ga4: the identify call has ${traits.size} user properties; GA4 takes at most ${GA4Config.MAX_USER_PROPERTIES}"
    }
    // Queued, so the traits reach the events that follow the call, and not those before it.
    queue.enqueue(Queued.Identify(msg, traits))
  }

  /** Throws: GA4 has no group call. */
  override suspend fun group(msg: GroupMessage) = throw UnsupportedOperationException("group")

  /**
   * Queues a page call as a page_view event. Its name is the page_title, and the url, referrer and
   * title properties are sent as page_location, page_referrer and page_title.
   */
  override suspend fun page(msg: PageMessage) = enqueue(Queued.Page(msg))

  /** Throws: GA4 has no alias call. */
  override suspend fun alias(msg: AliasMessage) = throw UnsupportedOperationException("alias")

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with the secrets redacted. */
  override fun toString(): String = description

  /** Checks the call now, so a call GA4 would drop is reported for that call. */
  private suspend fun enqueue(q: Queued) {
    val m = mapCall(q, web, maxValue)
    val size = utf8(m.head.body(listOf(m.event)))
    require(size <= GA4Config.MAX_REQUEST_BYTES) {
      "ga4: the ${q.type} call is $size bytes as JSON; a GA4 request must be under 130 kB"
    }
    queue.enqueue(q)
  }

  /**
   * Sends the queued calls. Identify calls update their user's user properties in call order, so an
   * event gets the traits identified before it. Events are grouped by request head (the IDs, IP and
   * user properties), each group in call order, and each group is sent in requests of up to
   * batchSize events within [GA4Config.MAX_REQUEST_BYTES]. Every request is attempted; a failure is
   * thrown, and several are thrown as one exception naming each, with the others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Queued>) {
    val errors = mutableListOf<Exception>()
    val groups = LinkedHashMap<Head, MutableList<String>>()
    for (q in items) {
      val (userId, anonymousId) =
          when (q) {
            is Queued.Identify -> {
              users.merge(userKey(q.msg.userId, q.msg.anonymousId), q.traits)
              continue
            }
            is Queued.Track -> q.msg.userId to q.msg.anonymousId
            is Queued.Page -> q.msg.userId to q.msg.anonymousId
          }
      try {
        val m = mapCall(q, web, maxValue)
        val head = m.head.copy(userProperties = users.get(userKey(userId, anonymousId)))
        groups.getOrPut(head) { mutableListOf() } += m.event
      } catch (e: IllegalArgumentException) {
        errors += e
      }
    }
    for ((head, events) in groups) {
      // The head with "events":[] once, then each event and its comma.
      val overhead = utf8(head.body(emptyList()))
      var chunk = mutableListOf<String>()
      var size = overhead
      for (e in events) {
        var add = utf8(e) + if (chunk.isNotEmpty()) 1 else 0
        if (
            chunk.isNotEmpty() &&
                (chunk.size == batchSize || size + add > GA4Config.MAX_REQUEST_BYTES)
        ) {
          trySend(head, chunk, errors)
          chunk = mutableListOf()
          size = overhead
          add = utf8(e)
        }
        chunk += e
        size += add
      }
      if (chunk.isNotEmpty()) trySend(head, chunk, errors)
    }
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "ga4: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  private suspend fun trySend(head: Head, events: List<String>, errors: MutableList<Exception>) {
    try {
      post(head, events)
    } catch (e: IOException) {
      errors += e
    }
  }

  /** Posts one request with the transport's retries. */
  private suspend fun post(head: Head, events: List<String>) {
    val body = head.body(events)
    rateLimiter.acquire()
    val label =
        if (events.size == 1) "ga4: 1 event to $host" else "ga4: ${events.size} events to $host"
    val resp =
        transport.send(
            target(),
            mapOf("Content-Type" to "application/json"),
            body.toByteArray(Charsets.UTF_8),
            label,
            RETRYABLE,
        )
    if (resp.status !in 200..299) {
      val reason = if (resp.status in 300..399) ": redirects are not followed" else ""
      throw HttpStatusException("$label: HTTP ${resp.status}$reason", resp.status)
    }
    if (debug) validationError(label, resp.body)
  }

  /**
   * The request URL: the endpoint through the proxy settings, with the stream's query added to any
   * query the proxy URL has, sorted by name.
   */
  private fun target(): String {
    val u = URI(transport.rewrite(endpoint))
    val params = linkedMapOf<String, String>()
    u.rawQuery
        ?.split('&')
        ?.filter { it.isNotEmpty() }
        ?.forEach {
          val i = it.indexOf('=')
          if (i < 0) params[it] = "" else params[it.substring(0, i)] = it.substring(i + 1)
        }
    for ((k, v) in query) params[escape(k)] = escape(v)
    val q = params.toSortedMap().entries.joinToString("&") { "${it.key}=${it.value}" }
    return "${u.scheme}://${u.rawAuthority}${u.rawPath.orEmpty()}?$q"
  }
}

/** Escapes a query component as Go's url.QueryEscape does. */
private fun escape(s: String): String =
    URLEncoder.encode(s, Charsets.UTF_8).replace("*", "%2A").replace("%7E", "~")

/** Throws the validation server's messages, if any. */
private fun validationError(label: String, body: String) {
  val msgs =
      try {
        Json.parseToJsonElement(body).jsonObject["validationMessages"]?.jsonArray.orEmpty()
      } catch (e: IllegalArgumentException) {
        throw IOException("$label: the validation server's response is not JSON")
      }
  if (msgs.isEmpty()) return
  val text =
      msgs.joinToString("; ") {
        val m = it.jsonObject
        fun str(k: String) = m[k]?.jsonPrimitive?.content.orEmpty()
        val s = "${str("validationCode")}: ${str("description")}"
        if (str("fieldPath").isNotEmpty()) "${str("fieldPath")}: $s" else s
      }
  throw IOException("$label: the validation server reports $text")
}
