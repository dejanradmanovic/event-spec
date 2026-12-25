package io.eventspec.analytics

import java.time.Instant
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.logging.Logger
import kotlinx.coroutines.*

/** An event's lifecycle status, from its spec. */
enum class EventStatus {
  DRAFT,
  ACTIVE,
  DEPRECATED,
  DELETED,
}

/**
 * The canonical event passed to [Client.track]. Generated wrappers for draft events set [status] to
 * [EventStatus.DRAFT], which the client drops unless [ClientOptions.allowDraftDispatch] is set.
 */
data class Event(
    val name: String,
    val properties: Map<String, Any?> = emptyMap(),
    val status: EventStatus = EventStatus.ACTIVE,
)

/** Per-call options for `track`, `identify`, `group`, `page` and `alias`. */
data class TrackOptions(
    val contextOverride: AnalyticsContext? = null,
    /** Drop the call before any hook or provider runs, even when draft dispatch is allowed. */
    val noop: Boolean = false,
    /**
     * The event's lifecycle status, for a call with no [Event] to carry it: `identify`, `group`,
     * `page` and `alias`. A draft call is dropped unless [ClientOptions.allowDraftDispatch] is set,
     * as a draft `track` is. Generated wrappers for draft events of these types set it; `track`
     * takes the status from [Event.status].
     */
    val status: EventStatus? = null,
    /**
     * Send the call only to the providers with these destination names: the key in
     * [ClientOptions.namedProviders], or else the provider's type name, `metadata().name`. Null or
     * empty: every provider. Generated wrappers set it from the event spec's `destinations` when
     * the caller hasn't.
     */
    val destinations: List<String>? = null,
    /**
     * Attach only these context attributes to the call: the merged context's other attributes are
     * dropped before hooks and providers see it. The context's `userId` and `anonymousId` are
     * always kept. Null or empty: every attribute. Generated wrappers set it from the event spec's
     * `context_properties` when the caller hasn't.
     */
    val contextProperties: List<String>? = null,
    /**
     * How a property that is also a context attribute is resolved, for the properties every
     * provider gets. Null means [PropertyPriority.EVENT_WINS]. Hooks see the event's own
     * properties. Generated wrappers set it from the event spec's `property_priority`.
     */
    val propertyPriority: PropertyPriority? = null,
    /**
     * What a destination gets under other names, keyed by destination name or by provider type
     * name, `metadata().name`. A provider takes the override under its destination name when there
     * is one, else the one under its type name; with neither it gets the call unchanged. Hooks see
     * the event spec's own names. Empty: no overrides. Generated wrappers set it from the event
     * spec's `provider_overrides`.
     */
    val providerOverrides: Map<String, ProviderOverride> = emptyMap(),
)

/**
 * Renames what one destination gets for a call. [eventName], when set, replaces a `track` call's
 * event name. [propertyMap] renames the properties (or traits) the provider gets, from the name the
 * event spec declares to the provider's name; a property it doesn't list keeps its name. A key with
 * a dot is a path into an object property, such as `shipping_address.city`: that field moves to a
 * top-level property of the new name, and an object the move leaves empty is removed. A path whose
 * field is missing, or that goes through a value that isn't a map, is ignored.
 */
data class ProviderOverride(
    val eventName: String? = null,
    val propertyMap: Map<String, String> = emptyMap(),
)

// applyOverride returns the envelope a provider gets under the override for its destination name,
// else for its type name, or env itself without one. A renamed property replaces one the call
// sends under the new name. A propertyMap key with a dot is a path into an object property: that
// field moves to a top-level property of the new name. env and its properties are not changed.
internal fun applyOverride(
    env: EventEnvelope,
    operation: String,
    overrides: Map<String, ProviderOverride>,
    destination: String,
    typeName: String,
): EventEnvelope {
  val o = overrides[destination] ?: overrides[typeName] ?: return env
  var out = env
  if (!o.eventName.isNullOrEmpty() && operation == "track") out = out.copy(eventName = o.eventName)
  if (o.propertyMap.isNotEmpty())
      out = out.copy(properties = renameProperties(env.properties, o.propertyMap))
  return out
}

// renameProperties applies a propertyMap to props: first the dotted paths, in sorted order, then
// the plain renames, then the moved fields, which replace a property of the same name.
internal fun renameProperties(
    props: Map<String, Any?>,
    propertyMap: Map<String, String>,
): Map<String, Any?> {
  val work = LinkedHashMap<String, Any?>(props)
  val moved = LinkedHashMap<String, Any?>()
  for (path in propertyMap.keys.filter { '.' in it }.sorted()) {
    val taken = takePath(work, path.split('.'))
    if (taken != null) moved[propertyMap.getValue(path)] = taken.value
  }
  val out = LinkedHashMap<String, Any?>(work.size + moved.size)
  for ((k, v) in work) if (k !in propertyMap) out[k] = v
  for ((k, v) in work) propertyMap[k]?.let { out[it] = v }
  out.putAll(moved)
  return out
}

private class Taken(val value: Any?)

// takePath removes the value at path from m and returns it. Each map on the path is copied before
// it is changed, so the caller's maps are not, and a map left empty is removed from its parent. It
// returns null, changing nothing, when a map on the path is missing or isn't a Map, or the field
// isn't there.
private fun takePath(m: MutableMap<String, Any?>, path: List<String>): Taken? {
  val key = path[0]
  if (path.size == 1) {
    if (!m.containsKey(key)) return null
    return Taken(m.remove(key))
  }
  val child = m[key] as? Map<*, *> ?: return null
  val cp = LinkedHashMap<String, Any?>(child.size)
  for ((k, v) in child) cp[k.toString()] = v
  val taken = takePath(cp, path.subList(1, path.size)) ?: return null
  if (cp.isEmpty()) m.remove(key) else m[key] = cp
  return taken
}

/** Which value providers get when an event property and a context attribute share a name. */
enum class PropertyPriority {
  /** The event's value (the default). */
  EVENT_WINS,
  /** The context's value. */
  CONTEXT_WINS,
  /**
   * Two objects merged key by key, recursively, the event's values winning on conflicts. When
   * either value isn't an object, the event's value wins.
   */
  MERGE,
}

// resolveCollisions returns props with each key that is also a context attribute set to the value
// priority picks.
internal fun resolveCollisions(
    props: Map<String, Any?>,
    attrs: Map<String, Any?>,
    priority: PropertyPriority,
): Map<String, Any?> {
  if (priority == PropertyPriority.EVENT_WINS) return props
  return props.mapValues { (k, v) ->
    when {
      k !in attrs -> v
      priority == PropertyPriority.CONTEXT_WINS -> attrs[k]
      else -> deepMerge(attrs[k], v)
    }
  }
}

// deepMerge merges two maps key by key, recursively, top winning on conflicts. When either isn't
// a map, top wins.
private fun deepMerge(base: Any?, top: Any?): Any? {
  if (base !is Map<*, *> || top !is Map<*, *>) return top
  val out = LinkedHashMap<Any?, Any?>(base)
  for ((k, v) in top) out[k] = if (k in out) deepMerge(out[k], v) else v
  return out
}

data class ProviderResult(
    val providerName: String,
    val error: Throwable? = null,
    val latencyMs: Long = 0,
)

/**
 * The outcome of one call, per provider. [dropped] is set when a `before` hook dropped the event by
 * throwing an [EventDroppedError]: no provider was called, and [dropReason] is that error's
 * [EventDroppedError.reason].
 */
data class DispatchResult(
    val success: List<ProviderResult>,
    val failed: List<ProviderResult>,
    val dropped: Boolean = false,
    val dropReason: String = "",
) {
  val partialSuccess: Boolean
    get() = success.isNotEmpty()
}

private var globalContext = AnalyticsContext()
private var globalProviders: List<Provider> = emptyList()
private val globalHooks = mutableListOf<Hook>()

fun setGlobalContext(ctx: AnalyticsContext) {
  globalContext = ctx
}

fun setGlobalProvider(vararg providers: Provider) {
  globalProviders = providers.toList()
}

fun addGlobalHooks(vararg hooks: Hook) {
  globalHooks.addAll(hooks)
}

data class ClientOptions(
    /** Providers matched against an event's destinations by their type name, `metadata().name`. */
    val providers: List<Provider> = emptyList(),
    /**
     * Providers keyed by destination name, which an event's destinations match instead of the type
     * name, so two providers of the same type can be told apart.
     */
    val namedProviders: Map<String, Provider> = emptyMap(),
    val hooks: List<Hook> = emptyList(),
    val context: AnalyticsContext = AnalyticsContext(),
    /** Send draft events to the providers. Off by default, so drafts are dropped. */
    val allowDraftDispatch: Boolean = false,
    /**
     * Receives the client's warnings, for example about an event's destination that no provider is
     * registered under. Null logs them through `java.util.logging`, as logger
     * `io.eventspec.analytics`.
     */
    val onWarning: ((message: String) -> Unit)? = null,
)

class Client(private var options: ClientOptions = ClientOptions()) {
  private var clientCtx: AnalyticsContext = options.context
  private var transactionCtx: AnalyticsContext? = null
  // The destination names this client has warned about; shared with its transactions.
  private var warned: MutableSet<String> = ConcurrentHashMap.newKeySet()

  fun setContext(ctx: AnalyticsContext) {
    clientCtx = ctx
  }

  fun withTransaction(tx: AnalyticsContext): Client {
    val clone = Client(options)
    clone.clientCtx = clientCtx
    clone.transactionCtx = tx
    clone.warned = warned
    return clone
  }

  private fun mergedContext(override: AnalyticsContext?): AnalyticsContext {
    var ctx = merge(globalContext, transactionCtx ?: AnalyticsContext())
    ctx = merge(ctx, clientCtx)
    if (override != null) ctx = merge(ctx, override)
    return ctx
  }

  private fun allHooks(providers: List<Provider>): List<Hook> {
    val providerHooks = providers.flatMap { it.hooks() }
    return globalHooks + options.hooks + providerHooks
  }

  // Each provider with the destination name it's matched by.
  private fun activeProviders(): List<Pair<String, Provider>> =
      if (options.providers.isNotEmpty() || options.namedProviders.isNotEmpty())
          options.providers.map { it.metadata().name to it } + options.namedProviders.toList()
      else globalProviders.map { it.metadata().name to it }

  /**
   * Sends [event] to the providers. A provider's failure does not throw; see [trackDetailed]. A
   * `before` hook that throws an [EventDroppedError] drops the event, and the call returns
   * normally; any other exception a hook throws is rethrown.
   */
  suspend fun track(event: Event, opts: TrackOptions? = null): Unit {
    trackDetailed(event, opts)
  }

  /**
   * Sends [event] as [track] does and returns each provider's outcome. When a `before` hook dropped
   * the event, the result has [DispatchResult.dropped] set and the drop's reason in
   * [DispatchResult.dropReason].
   */
  suspend fun trackDetailed(event: Event, opts: TrackOptions? = null): DispatchResult =
      dispatchAll("track", event.name, event.status, event.properties, opts) { p, env ->
        p.track(
            TrackMessage(
                messageId = UUID.randomUUID().toString(),
                timestamp = Instant.now(),
                eventName = env.eventName,
                properties = env.properties,
                userId = env.context.userId,
                anonymousId = env.context.anonymousId,
                context = buildMessageContext(env.context),
            ),
        )
      }

  suspend fun identify(
      userId: String,
      traits: Map<String, Any?> = emptyMap(),
      opts: TrackOptions? = null,
  ) {
    dispatchAll(
            "identify",
            "\$identify",
            opts?.status ?: EventStatus.ACTIVE,
            traits,
            opts,
            identity = userId,
        ) { p, env ->
          p.identify(
              IdentifyMessage(
                  messageId = UUID.randomUUID().toString(),
                  timestamp = Instant.now(),
                  userId = userId,
                  anonymousId = env.context.anonymousId,
                  traits = env.properties,
                  context = buildMessageContext(env.context),
              ),
          )
        }
        .throwFirstFailure()
  }

  suspend fun group(
      groupId: String,
      traits: Map<String, Any?> = emptyMap(),
      opts: TrackOptions? = null,
  ) {
    dispatchAll("group", "\$group", opts?.status ?: EventStatus.ACTIVE, traits, opts) { p, env ->
          p.group(
              GroupMessage(
                  messageId = UUID.randomUUID().toString(),
                  timestamp = Instant.now(),
                  userId = env.context.userId,
                  anonymousId = env.context.anonymousId,
                  groupId = groupId,
                  traits = env.properties,
                  context = buildMessageContext(env.context),
              ),
          )
        }
        .throwFirstFailure()
  }

  suspend fun page(
      name: String,
      properties: Map<String, Any?> = emptyMap(),
      opts: TrackOptions? = null,
  ) {
    dispatchAll("page", "\$page", opts?.status ?: EventStatus.ACTIVE, properties, opts) { p, env ->
          p.page(
              PageMessage(
                  messageId = UUID.randomUUID().toString(),
                  timestamp = Instant.now(),
                  userId = env.context.userId,
                  anonymousId = env.context.anonymousId,
                  name = name,
                  properties = env.properties,
                  context = buildMessageContext(env.context),
              ),
          )
        }
        .throwFirstFailure()
  }

  suspend fun alias(userId: String, previousId: String, opts: TrackOptions? = null) {
    // The message keeps the explicit userId: it is the identity being aliased to.
    dispatchAll(
            "alias",
            "\$alias",
            opts?.status ?: EventStatus.ACTIVE,
            emptyMap(),
            opts,
            identity = userId,
        ) { p, env ->
          p.alias(
              AliasMessage(
                  messageId = UUID.randomUUID().toString(),
                  timestamp = Instant.now(),
                  userId = userId,
                  previousId = previousId,
                  context = buildMessageContext(env.context),
              ),
          )
        }
        .throwFirstFailure()
  }

  // warnUnregistered warns, once per name for the client, about each destination that no provider
  // is registered under: the event isn't sent there.
  private fun warnUnregistered(eventName: String, wanted: Set<String>, registered: Set<String>) {
    for (name in wanted.sorted()) {
      if (name in registered || !warned.add(name)) continue
      val message =
          "event-spec: no provider is registered under destination \"$name\"; events sent there " +
              "are dropped (event \"$eventName\")"
      options.onWarning?.invoke(message) ?: warningLogger.warning(message)
    }
  }

  // dispatchAll is the pipeline shared by every operation, as in the Go and TypeScript SDKs:
  //  1. merge the context chain and build the event envelope (properties copied, so a hook
  //     cannot change the caller's map)
  //  2. run the before hooks once; each sees the envelope the previous one returned as
  //     hc.message. A thrown EventDroppedError drops the event: complete gets it and the call
  //     returns a dropped result. Any other throw cancels the call with that error
  //  3. send to every provider concurrently, built from the final envelope
  //  4. run after or error, then finally, per provider, with the final envelope as hc.message
  //
  // identity is the user an identify or alias call names. When the merged context has no user
  // ID it becomes the context's, so hooks see the identified user; an ambient one is kept.
  private suspend fun dispatchAll(
      operation: String,
      eventName: String,
      status: EventStatus,
      properties: Map<String, Any?>,
      opts: TrackOptions?,
      identity: String = "",
      send: suspend (Provider, EventEnvelope) -> Unit,
  ): DispatchResult {
    // An explicit noop always wins; draft dispatch only lifts the draft gate.
    if (opts?.noop == true || (status == EventStatus.DRAFT && !options.allowDraftDispatch)) {
      return DispatchResult(success = emptyList(), failed = emptyList())
    }
    val registered = activeProviders()
    val hooks = allHooks(registered.map { it.second })
    val wanted = opts?.destinations.orEmpty().toSet()
    val providers = registered.filter { wanted.isEmpty() || it.first in wanted }
    warnUnregistered(eventName, wanted, registered.map { it.first }.toSet())
    val chain = HookChain(hooks)
    val merged =
        mergedContext(opts?.contextOverride)
            .let {
              if (it.userId.isEmpty() && identity.isNotEmpty()) it.copy(userId = identity) else it
            }
            .let { ctx ->
              val keep = opts?.contextProperties.orEmpty().toSet()
              if (keep.isEmpty()) ctx
              else ctx.copy(attributes = ctx.attributes.filterKeys { it in keep })
            }

    var env = EventEnvelope(eventName, properties.toMap(), merged)
    var hc = HookContext(operation, eventName, merged, env)
    // The hooks whose before has run, for complete.
    val ran = ArrayList<Hook>(hooks.size)
    fun complete(at: HookContext, error: Throwable?) {
      for (h in ran.asReversed()) {
        // complete must not throw; one that does cannot stop the others.
        runCatching { h.complete(at, error) }
      }
    }

    // before runs once, gating every provider; a thrown exception cancels the call. A hook's
    // withCall runs the rest of the call, from the next hook on, inside it.
    // Every hook has a withCall (the default just runs the block), so the call nests once per
    // hook.
    suspend fun runFrom(i: Int): DispatchResult {
      if (i == hooks.size) {
        val priority = opts?.propertyPriority ?: PropertyPriority.EVENT_WINS
        val sent =
            env.copy(
                properties = resolveCollisions(env.properties, env.context.attributes, priority),
            )
        val overrides = opts?.providerOverrides.orEmpty()
        val result =
            dispatchProviders(providers, hooks, chain, hc, send) { dest, p ->
              applyOverride(sent, operation, overrides, dest, p.metadata().name)
            }
        complete(hc, null)
        return result
      }
      val h = hooks[i]
      ran += h
      val replaced =
          try {
            h.before(hc)
          } catch (e: Throwable) {
            complete(hc, e)
            // A drop is not a failure: the call returns, reporting it.
            if (e is EventDroppedError) {
              return DispatchResult(
                  success = emptyList(),
                  failed = emptyList(),
                  dropped = true,
                  dropReason = e.reason,
              )
            }
            throw e
          }
      if (replaced != null) {
        env = replaced
        hc = hc.copy(eventName = replaced.eventName, context = replaced.context, message = replaced)
      }
      return h.withCall(hc) { runFrom(i + 1) }
    }
    return runFrom(0)
  }

  private suspend fun dispatchProviders(
      providers: List<Pair<String, Provider>>,
      hooks: List<Hook>,
      chain: HookChain,
      hc: HookContext,
      send: suspend (Provider, EventEnvelope) -> Unit,
      // The envelope each provider gets, by its destination name.
      envFor: (String, Provider) -> EventEnvelope,
  ): DispatchResult = coroutineScope {
    val results =
        providers
            .map { (dest, p) ->
              async {
                val name = p.metadata().name
                val providerHC = hc.copy(provider = name)
                val call: suspend () -> ProviderResult = {
                  val start = System.currentTimeMillis()
                  val err = runCatching { send(p, envFor(dest, p)) }.exceptionOrNull()
                  val latencyMs = System.currentTimeMillis() - start
                  if (err == null) {
                    val result = HookResult(delivered = true, dropped = false)
                    chain.after(providerHC, result)
                    chain.finally(providerHC, result)
                  } else {
                    chain.error(providerHC, err)
                    chain.finally(
                        providerHC,
                        HookResult(delivered = false, dropped = false, error = err),
                    )
                  }
                  ProviderResult(name, error = err, latencyMs = latencyMs)
                }
                // The first hook's withProvider is the outermost.
                hooks.foldRight(call) { h, inner -> { h.withProvider(providerHC, inner) } }()
              }
            }
            .awaitAll()
    DispatchResult(results.filter { it.error == null }, results.filter { it.error != null })
  }

  // identify, group, page and alias report a provider failure by throwing its error, once
  // every provider has finished.
  private fun DispatchResult.throwFirstFailure() {
    failed.firstOrNull()?.error?.let { throw it }
  }

  suspend fun flush() {
    coroutineScope { activeProviders().map { (_, p) -> async { p.flush() } }.awaitAll() }
  }
}

private val stringFields = setOf("ip_address", "ip", "user_agent", "locale", "timezone")
private val mapFields = setOf("library", "app", "device", "os", "network", "screen")

/**
 * Promotes a context's attributes to the typed [MessageContext] fields, as the other SDKs do:
 * `ip_address` (or `ip`), `user_agent`, `locale` and `timezone` when they are strings, and
 * `library`, `app`, `device`, `os`, `network` and `screen` when they are maps with string keys.
 * Every other attribute, and a known one with another type, goes to [MessageContext.extra]. Null
 * values are left out, since [MessageContext] holds none.
 */
fun buildMessageContext(ctx: AnalyticsContext): MessageContext {
  if (ctx.attributes.isEmpty()) return MessageContext()
  val strings = mutableMapOf<String, String>()
  val maps = mutableMapOf<String, Map<String, Any>>()
  val extra = mutableMapOf<String, Any>()
  for ((key, value) in ctx.attributes) {
    when {
      value == null -> {}
      key in stringFields && value is String ->
          strings[if (key == "ip") "ip_address" else key] = value
      key in mapFields && value is Map<*, *> && value.keys.all { it is String } ->
          maps[key] = value.entries.mapNotNull { (k, v) -> v?.let { k as String to it } }.toMap()
      else -> extra[key] = value
    }
  }
  return MessageContext(
      ipAddress = strings["ip_address"],
      userAgent = strings["user_agent"],
      locale = strings["locale"],
      timezone = strings["timezone"],
      library = maps["library"],
      app = maps["app"],
      device = maps["device"],
      os = maps["os"],
      network = maps["network"],
      screen = maps["screen"],
      extra = extra.ifEmpty { null },
  )
}

private val warningLogger: Logger = Logger.getLogger("io.eventspec.analytics")
