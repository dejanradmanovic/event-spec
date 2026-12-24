package io.eventspec.analytics

import java.time.Instant
import java.util.UUID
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
     * Hooks for this call only. They run after the client's hooks and before provider hooks, and in
     * reverse order for `after`, `error` and `complete`. Generated wrappers use them to validate
     * events when a source sets `client_validation`.
     */
    val hooks: List<Hook> = emptyList(),
)

data class ProviderResult(
    val providerName: String,
    val error: Throwable? = null,
    val latencyMs: Long = 0,
)

data class DispatchResult(
    val success: List<ProviderResult>,
    val failed: List<ProviderResult>,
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
    val providers: List<Provider> = emptyList(),
    val hooks: List<Hook> = emptyList(),
    val context: AnalyticsContext = AnalyticsContext(),
    /** Send draft events to the providers. Off by default, so drafts are dropped. */
    val allowDraftDispatch: Boolean = false,
)

class Client(private var options: ClientOptions = ClientOptions()) {
  private var clientCtx: AnalyticsContext = options.context
  private var transactionCtx: AnalyticsContext? = null

  fun setContext(ctx: AnalyticsContext) {
    clientCtx = ctx
  }

  fun withTransaction(tx: AnalyticsContext): Client {
    val clone = Client(options)
    clone.clientCtx = clientCtx
    clone.transactionCtx = tx
    return clone
  }

  private fun mergedContext(override: AnalyticsContext?): AnalyticsContext {
    var ctx = merge(globalContext, transactionCtx ?: AnalyticsContext())
    ctx = merge(ctx, clientCtx)
    if (override != null) ctx = merge(ctx, override)
    return ctx
  }

  /** One call's hooks in before order: global, the client's, the call's, then providers'. */
  private fun allHooks(providers: List<Provider>, invocation: List<Hook>): List<Hook> {
    val providerHooks = providers.flatMap { it.hooks() }
    return globalHooks + options.hooks + invocation + providerHooks
  }

  private fun activeProviders(): List<Provider> =
      if (options.providers.isNotEmpty()) options.providers else globalProviders

  suspend fun track(event: Event, opts: TrackOptions? = null): Unit {
    trackDetailed(event, opts)
  }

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
        ) { p, _ ->
          p.alias(
              AliasMessage(
                  messageId = UUID.randomUUID().toString(),
                  timestamp = Instant.now(),
                  userId = userId,
                  previousId = previousId,
              ),
          )
        }
        .throwFirstFailure()
  }

  // dispatchAll is the pipeline shared by every operation, as in the Go and TypeScript SDKs:
  //  1. merge the context chain and build the event envelope (properties copied, so a hook
  //     cannot change the caller's map)
  //  2. run the before hooks once; each sees the envelope the previous one returned as
  //     hc.message, and a throw cancels the call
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
    val providers = activeProviders()
    val hooks = allHooks(providers, opts?.hooks.orEmpty())
    val chain = HookChain(hooks)
    val merged =
        mergedContext(opts?.contextOverride).let {
          if (it.userId.isEmpty() && identity.isNotEmpty()) it.copy(userId = identity) else it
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
        val result = dispatchProviders(providers, hooks, chain, hc, env, send)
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
      providers: List<Provider>,
      hooks: List<Hook>,
      chain: HookChain,
      hc: HookContext,
      env: EventEnvelope,
      send: suspend (Provider, EventEnvelope) -> Unit,
  ): DispatchResult = coroutineScope {
    val results =
        providers
            .map { p ->
              async {
                val name = p.metadata().name
                val providerHC = hc.copy(provider = name)
                val call: suspend () -> ProviderResult = {
                  val start = System.currentTimeMillis()
                  val err = runCatching { send(p, env) }.exceptionOrNull()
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
    coroutineScope { activeProviders().map { p -> async { p.flush() } }.awaitAll() }
  }
}
