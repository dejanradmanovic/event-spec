package io.eventspec.analytics.generichttp

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

private val HEADER_NAME = Regex("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")

/**
 * Sends analytics calls as JSON to configurable HTTP endpoints. Capabilities: track, identify,
 * group, page and alias. Every call is queued and sent in batches, one request per operation.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class GenericHttpProvider(
    config: GenericHttpConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val endpoints: Map<Operation, URI>
  private val method: String
  private val headers: Map<String, String>
  private val apiKey: String?
  private val tokens: TokenCache?
  private val singleEvent = config.singleEvent
  private val transport: Transport
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Queued>
  private val description = config.toString()

  init {
    val base = parseAbsolute("baseUrl", config.baseUrl)
    endpoints =
        Operation.entries.associateWith { op ->
          val value = config.endpoints.of(op)?.takeIf { it.isNotEmpty() } ?: op.defaultEndpoint
          resolveEndpoint("endpoints.${op.wireName}", base, value)
        }

    method = config.method.uppercase()
    require(method == "POST" || method == "PUT") {
      "generic-http: method: want POST or PUT, got \"${config.method}\""
    }

    val sources = listOfNotNull(config.apiKey, config.auth, config.tokenSource).size
    require(sources <= 1) { "generic-http: set only one of apiKey, auth and tokenSource" }

    config.headers.forEach { (name, value) ->
      require(HEADER_NAME.matches(name)) {
        "generic-http: headers: \"$name\" is not a valid header name"
      }
      require(value.none { it == '\r' || it == '\n' || it == '\u0000' }) {
        "generic-http: headers.$name: the value contains a line break"
      }
      require(!name.equals("Content-Type", ignoreCase = true)) {
        "generic-http: headers: Content-Type is always application/json and can't be set"
      }
      require(!(name.equals("Authorization", ignoreCase = true) && sources > 0)) {
        "generic-http: headers: Authorization can't be set together with apiKey, auth or tokenSource"
      }
    }
    headers = config.headers

    transport = Transport(config.providerConfig, config.timeoutMs)
    apiKey = config.apiKey?.takeIf { it.isNotEmpty() }
    val rl = config.providerConfig.rateLimitConfig
    rateLimiter = RateLimiter(rl.requestsPerSecond, rl.burstSize)

    tokens =
        when {
          config.tokenSource != null -> TokenCache(config.tokenSource)
          config.auth != null -> {
            val a = config.auth
            val tokenUrl = parseAbsolute("auth.tokenUrl", a.tokenUrl)
            require(a.clientId.isNotEmpty()) { "generic-http: auth.clientId is required" }
            require(a.grantType != GrantType.REFRESH_TOKEN || !a.refreshToken.isNullOrEmpty()) {
              "generic-http: auth.refreshToken is required for the refresh_token grant"
            }
            val source = OAuth2Source(a, tokenUrl, transport)
            TokenCache({ source.token() })
          }
          else -> null
        }

    val pc = config.providerConfig
    queue =
        EventQueue(
            onFlush = ::sendBatch,
            opts =
                QueueOptions(
                    batchSize = pc.batchSize,
                    flushIntervalMs = pc.flushIntervalMs,
                    maxSize = pc.maxQueueSize,
                    overflowPolicy = pc.overflowPolicy,
                ),
            scope = scope,
        )
  }

  override fun metadata() =
      ProviderMetadata(
          name = "generic-http",
          version = "0.1.0",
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

  override suspend fun track(msg: TrackMessage) = queue.enqueue(Queued.Track(msg))

  override suspend fun identify(msg: IdentifyMessage) = queue.enqueue(Queued.Identify(msg))

  override suspend fun group(msg: GroupMessage) = queue.enqueue(Queued.Group(msg))

  override suspend fun page(msg: PageMessage) = queue.enqueue(Queued.Page(msg))

  override suspend fun alias(msg: AliasMessage) = queue.enqueue(Queued.Alias(msg))

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with every secret redacted. */
  override fun toString(): String =
      description.replaceFirst("GenericHttpConfig", "GenericHttpProvider")

  /**
   * Sends a batch's messages, one operation at a time: in one request per operation, or one by one
   * in single-event mode. Every request is attempted; a failure is thrown, and several are thrown
   * as one exception naming each, with the others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Queued>) {
    val errors = mutableListOf<Exception>()
    for (op in Operation.entries) {
      val events = items.filter { it.op == op }.map { it.toWireEvent() }
      if (events.isEmpty()) continue
      val payloads: List<JsonElement> =
          if (singleEvent) events else listOf(JsonObject(mapOf("batch" to JsonArray(events))))
      for (payload in payloads) {
        try {
          send(op, payload)
        } catch (e: IOException) {
          errors += e
        }
      }
    }
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "generic-http: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  /** Makes one request to [op]'s endpoint. With a token, a 401 refreshes it and resends once. */
  private suspend fun send(op: Operation, payload: JsonElement) {
    val body = encode(payload).toByteArray(Charsets.UTF_8)
    val endpoint = endpoints.getValue(op)
    val target = transport.rewrite(endpoint)
    val label = "generic-http: ${op.wireName} to ${redactUrl(endpoint.toString())}"

    var attempt = 0
    while (true) {
      val token = tokens?.let {
        try {
          it.get()
        } catch (e: Exception) {
          throw IOException("generic-http: ${op.wireName}: access token: ${e.message}")
        }
      }
      rateLimiter.acquire()
      val requestHeaders = LinkedHashMap(headers)
      requestHeaders["Content-Type"] = "application/json"
      when {
        token != null -> requestHeaders["Authorization"] = "Bearer $token"
        apiKey != null -> requestHeaders["Authorization"] = apiKey
      }
      val resp = transport.send(target, method, requestHeaders, body, label)

      if (resp.status == 401 && tokens != null && token != null) {
        tokens.invalidate(token)
        if (attempt++ == 0) continue
      }
      when (resp.status) {
        in 200..299 -> return
        in 300..399 ->
            throw HttpStatusException(
                "$label: HTTP ${resp.status}: redirects are not followed",
                resp.status,
            )
        else -> throw HttpStatusException("$label: HTTP ${resp.status}", resp.status)
      }
    }
  }
}
