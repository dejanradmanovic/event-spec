package io.eventspec.analytics.mixpanel

import io.eventspec.analytics.*
import java.io.IOException
import java.net.URI
import java.net.URLEncoder
import java.util.Base64
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

private const val VERSION = "0.1.0"

/** The most events or profile updates Mixpanel takes in one request. */
private const val MAX_BATCH_SIZE = 2000

private val RETRYABLE = setOf(429, 500, 502, 503, 504)

/**
 * Sends analytics calls to Mixpanel. Capabilities: track, identify and group. page and alias throw
 * [UnsupportedOperationException]: Mixpanel has no page concept, and links an anonymous user to an
 * identified one through the `$device_id` and `$user_id` that every event carries. Every call is
 * queued and sent in batches of up to batchSize, at most 2000, one request per Mixpanel API.
 *
 * With the track API every request is a form post with the token in its body, as Mixpanel's client
 * SDKs send; with the import API every request is JSON, and events are authenticated.
 *
 * @throws IllegalArgumentException when [config] is invalid.
 */
class MixpanelProvider(
    config: MixpanelConfig,
    scope: CoroutineScope = CoroutineScope(Dispatchers.Default),
) : Provider {
  private val token: String
  private val host: String
  private val api: MixpanelApi
  private val eventsUrl: String
  private val engageUrl: String
  private val groupsUrl: String
  private val eventsAuth: String?
  private val groupKey: String
  private val batchSize: Int
  private val transport = Transport(config.providerConfig, config.timeoutMs)
  private val rateLimiter: RateLimiter
  private val queue: EventQueue<Queued>
  private val description = config.toString()

  init {
    require(config.apiKey.isNotEmpty()) {
      "mixpanel: apiKey is required: the Mixpanel project token"
    }
    token = config.apiKey
    val raw = config.host.trim().ifEmpty { MixpanelConfig.US_HOST }
    val u = runCatching { URI(raw) }.getOrNull()
    require(u != null && (u.scheme == "http" || u.scheme == "https") && !u.host.isNullOrEmpty()) {
      "mixpanel: host: want an http or https URL such as ${MixpanelConfig.US_HOST}"
    }
    // Not quoted: the URL holds credentials.
    require(u.rawUserInfo == null) {
      "mixpanel: host: credentials don't go in the host; set apiKey or the service account"
    }
    require(u.rawQuery == null) { "mixpanel: host: want a URL without a query" }
    host = "${u.scheme}://${u.rawAuthority}${u.rawPath.orEmpty()}".trimEnd('/')

    val sa = config.serviceAccount
    api = config.api ?: if (sa != null) MixpanelApi.IMPORT else MixpanelApi.TRACK
    // An app would carry the secret, and /track doesn't take it.
    require(api == MixpanelApi.IMPORT || sa == null) {
      "mixpanel: service account: it authenticates /import; set api to IMPORT"
    }
    // /track and the profile APIs take ip=1 to place the update at the request's address: in an
    // app, the user's.
    var query = "?ip=1&verbose=1"
    var events = "$host/track$query"
    var auth: String? = null
    if (api == MixpanelApi.IMPORT) {
      query = "?verbose=1"
      events = "$host/import?strict=1"
      auth = basicAuth(token, "")
    }
    if (sa != null) {
      require(sa.username.isNotEmpty()) { "mixpanel: service account: the username is required" }
      require(sa.secret.isNotEmpty()) { "mixpanel: service account: the secret is required" }
      require(sa.projectId.isNotEmpty()) { "mixpanel: service account: the project ID is required" }
      events += "&project_id=" + URLEncoder.encode(sa.projectId, Charsets.UTF_8)
      auth = basicAuth(sa.username, sa.secret)
    }
    eventsUrl = events
    eventsAuth = auth
    engageUrl = "$host/engage$query"
    groupsUrl = "$host/groups$query"
    groupKey = config.groupKey.trim().ifEmpty { MixpanelConfig.DEFAULT_GROUP_KEY }

    val pc = config.providerConfig
    val size = if (pc.batchSize > 0) pc.batchSize else 100
    batchSize = minOf(size, MAX_BATCH_SIZE)
    rateLimiter = RateLimiter(pc.rateLimitConfig.requestsPerSecond, pc.rateLimitConfig.burstSize)
    queue =
        EventQueue(
            onFlush = ::sendBatch,
            opts =
                QueueOptions(
                    batchSize = size,
                    flushIntervalMs = pc.flushIntervalMs,
                    maxSize = pc.maxQueueSize,
                    overflowPolicy = pc.overflowPolicy,
                ),
            scope = scope,
        )
  }

  override fun metadata() =
      ProviderMetadata(
          name = "mixpanel",
          version = VERSION,
          capabilities =
              ProviderCapabilities(
                  track = true,
                  identify = true,
                  group = true,
                  page = false,
                  alias = false,
              ),
      )

  override fun hooks(): List<Hook> = emptyList()

  /** Queues a track call as a Mixpanel event of the same name. */
  override suspend fun track(msg: TrackMessage) = enqueue(Queued.Track(msg))

  /** Queues an identify call, which sets the traits on the user's profile. */
  override suspend fun identify(msg: IdentifyMessage) = enqueue(Queued.Identify(msg))

  /**
   * Queues a group call, which sets the traits on the group's profile and, with a user ID, adds the
   * group to the user's profile.
   */
  override suspend fun group(msg: GroupMessage) = enqueue(Queued.Group(msg))

  /** Throws [UnsupportedOperationException]: Mixpanel has no page concept. */
  override suspend fun page(msg: PageMessage) {
    throw UnsupportedOperationException("page")
  }

  /**
   * Throws [UnsupportedOperationException]: Mixpanel links an anonymous user to an identified one
   * through the `$device_id` and `$user_id` that every event carries.
   */
  override suspend fun alias(msg: AliasMessage) {
    throw UnsupportedOperationException("alias")
  }

  /** Sends everything queued and waits for it. */
  override suspend fun flush() = queue.flushAll()

  /** Sends everything queued and stops the flush timer. */
  override suspend fun shutdown() = queue.shutdown()

  /** Describes the configuration with the secrets redacted. */
  override fun toString(): String = description.replaceFirst("MixpanelConfig", "MixpanelProvider")

  private suspend fun enqueue(q: Queued) {
    q.problem()?.let { throw IllegalArgumentException("mixpanel: $it") }
    queue.enqueue(q)
  }

  /**
   * Sends the queued calls: events to /track or /import, user profile updates to /engage and group
   * profile updates to /groups, each in requests of up to batchSize and in call order. Every
   * request is attempted; a failure is thrown, and several are thrown as one exception naming each,
   * with the others suppressed in it.
   */
  private suspend fun sendBatch(items: List<Queued>) {
    val m = mapBatch(items, token, groupKey, api)
    val errors = mutableListOf<Exception>()
    suspend fun each(list: List<JsonObject>, send: suspend (List<JsonObject>) -> Unit) {
      for (chunk in list.chunked(batchSize)) {
        try {
          send(chunk)
        } catch (e: IOException) {
          errors += e
        }
      }
    }
    each(m.events) {
      if (api == MixpanelApi.TRACK) sendVerbose("events", eventsUrl, it) else sendImport(it)
    }
    each(m.profiles) { sendVerbose("user profiles", engageUrl, it) }
    each(m.groups) { sendVerbose("group profiles", groupsUrl, it) }
    when (errors.size) {
      0 -> return
      1 -> throw errors[0]
      else ->
          throw IOException(
                  "mixpanel: ${errors.size} requests failed: ${errors.joinToString("; ") { it.message.orEmpty() }}",
              )
              .apply { errors.forEach(::addSuppressed) }
    }
  }

  /**
   * Sends events to /import. With strict validation Mixpanel stores the valid events of a batch and
   * reports the others, which are not sent again: they would fail the same way.
   */
  private suspend fun sendImport(events: List<JsonObject>) {
    val label = "import to $host"
    val resp = post(label, eventsUrl, eventsAuth, events)
    if (resp.status in 200..299) return
    if (resp.status == 400) {
      val failed = runCatching {
        Json.parseToJsonElement(resp.body).jsonObject["failed_records"]?.jsonArray
      }
          .getOrNull()
      if (!failed.isNullOrEmpty()) {
        val reasons = sortedSetOf<String>()
        for (r in failed) {
          val o = r as? JsonObject ?: continue
          val field = o["field"]?.jsonPrimitive?.contentOrNull.orEmpty()
          val message = o["message"]?.jsonPrimitive?.contentOrNull.orEmpty()
          reasons += if (field.isNotEmpty()) "$field: $message" else message
        }
        throw HttpStatusException(
            "mixpanel: Mixpanel rejected ${failed.size} of ${events.size} events: " +
                reasons.joinToString("; "),
            400,
        )
      }
    }
    throw statusError(label, resp.status)
  }

  /**
   * Sends /track events, or user or group profile updates. Mixpanel answers 200 either way, and
   * says in the body whether it took them.
   */
  private suspend fun sendVerbose(what: String, endpoint: String, updates: List<JsonObject>) {
    val label = "$what to $host"
    val resp = post(label, endpoint, null, updates)
    if (resp.status !in 200..299) throw statusError(label, resp.status)
    val body =
        runCatching { Json.parseToJsonElement(resp.body) as? JsonObject }.getOrNull()
            ?: throw IOException(
                "mixpanel: $label: unexpected response; check that host is a Mixpanel API host",
            )
    if (body["status"]?.jsonPrimitive?.intOrNull != 1) {
      val noun = if (what == "events") "events" else "updates"
      val error = body["error"]?.jsonPrimitive?.contentOrNull
      throw IOException("mixpanel: $label: Mixpanel rejected the $noun: $error")
    }
  }

  private suspend fun post(
      label: String,
      endpoint: String,
      auth: String?,
      items: List<JsonObject>,
  ): Response {
    rateLimiter.acquire()
    val json = encode(JsonArray(items))
    // For /track, a form with the JSON in its data field, as Mixpanel's client SDKs send.
    val body =
        if (api == MixpanelApi.TRACK) "data=" + URLEncoder.encode(json, Charsets.UTF_8) else json
    val headers = buildMap {
      put(
          "Content-Type",
          if (api == MixpanelApi.TRACK) "application/x-www-form-urlencoded" else "application/json",
      )
      if (auth != null) put("Authorization", auth)
    }
    return transport.send(
        transport.rewrite(endpoint),
        headers,
        body.toByteArray(Charsets.UTF_8),
        "mixpanel: $label",
        RETRYABLE,
    )
  }

  private fun statusError(label: String, status: Int): HttpStatusException {
    val reason =
        when (status) {
          in 300..399 -> ": redirects are not followed"
          401 -> ": Mixpanel rejected the credentials; check the project token or service account"
          403 ->
              ": Mixpanel refused the request; check that host is the project's region " +
                  "and that the service account can reach the project"
          413 -> ": the request is too large; lower batchSize"
          else -> ""
        }
    return HttpStatusException("mixpanel: $label: HTTP $status$reason", status)
  }
}

private fun basicAuth(user: String, password: String) =
    "Basic " + Base64.getEncoder().encodeToString("$user:$password".toByteArray(Charsets.UTF_8))
