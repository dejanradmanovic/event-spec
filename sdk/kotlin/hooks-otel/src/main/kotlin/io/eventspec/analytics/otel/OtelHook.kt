package io.eventspec.analytics.otel

import io.eventspec.analytics.EventDroppedError
import io.eventspec.analytics.HookContext
import io.eventspec.analytics.HookHints
import io.eventspec.analytics.HookResult
import io.eventspec.analytics.UnimplementedHook
import io.opentelemetry.api.GlobalOpenTelemetry
import io.opentelemetry.api.trace.Span
import io.opentelemetry.api.trace.SpanKind
import io.opentelemetry.api.trace.StatusCode
import io.opentelemetry.api.trace.Tracer
import io.opentelemetry.api.trace.TracerProvider
import io.opentelemetry.context.Context
import io.opentelemetry.context.ContextKey
import io.opentelemetry.context.propagation.TextMapPropagator
import io.opentelemetry.extension.kotlin.asContextElement
import kotlinx.coroutines.withContext

// Span attribute keys. They are the same in every event-spec SDK.
object Attributes {
  // Event name; $identify, $group, $page or $alias for the other operations.
  const val EVENT_NAME = "analytics.event.name"
  // track, identify, group, page or alias.
  const val OPERATION = "analytics.operation"
  // Provider name, on provider spans.
  const val PROVIDER = "analytics.provider"
  // delivered, failed or dropped.
  const val OUTCOME = "analytics.outcome"
  // Why a hook dropped the event, on call spans.
  const val DROP_REASON = "analytics.drop_reason"
  // Semantic convention: the type of a provider's error.
  const val ERROR_TYPE = "error.type"
  // Semantic convention: the user ID, only with recordUserId = true.
  const val USER_ID = "user.id"
}

// OtelHook traces analytics calls with OpenTelemetry: a span per call, a child of the current
// span, and a child span per provider. Providers, and the requests they make, run with their
// span current. Without an OpenTelemetry SDK, the spans are no-ops.
//
// tracerProvider defaults to the global one, looked up on each call so an SDK registered after
// the hook is created is used. The lookup never registers a global itself, so it can't stop the
// application from registering its SDK later. recordUserId records the merged analytics context's
// user ID as
// user.id on call spans; it is off by default, as a user ID is personal data and traces are often
// kept and shared more widely than analytics data.
class OtelHook(
    private val tracerProvider: TracerProvider? = null,
    private val recordUserId: Boolean = false,
) : UnimplementedHook() {
  // The hook's spans are kept under keys of its own, so its later stages find them even if
  // another hook makes its own span the current one.
  private val callSpan = ContextKey.named<Span>("event-spec.otel.call")
  private val providerSpan = ContextKey.named<Span>("event-spec.otel.provider")

  // Without an SDK, a span neither records nor carries a trace: there is nothing to make current,
  // so the call runs as it would without the hook.
  private fun inert(span: Span): Boolean = !span.isRecording && !span.spanContext.isValid

  private fun tracer(): Tracer =
      (tracerProvider ?: GlobalOpenTelemetry.getOrNoop().tracerProvider).get(SCOPE_NAME)

  override suspend fun <T> withCall(hc: HookContext, block: suspend () -> T): T {
    val span =
        tracer().spanBuilder("analytics ${hc.operation}").setSpanKind(SpanKind.INTERNAL).startSpan()
    if (span.isRecording) {
      span.setAttribute(Attributes.EVENT_NAME, hc.eventName)
      span.setAttribute(Attributes.OPERATION, hc.operation)
      val userId = hc.context.userId
      if (recordUserId && !userId.isNullOrEmpty()) span.setAttribute(Attributes.USER_ID, userId)
    }
    if (inert(span)) return block()
    val ctx = Context.current().with(span).with(callSpan, span)
    return withContext(ctx.asContextElement()) { block() }
  }

  override suspend fun <T> withProvider(hc: HookContext, block: suspend () -> T): T {
    val span =
        tracer()
            .spanBuilder("analytics ${hc.operation} ${hc.provider}")
            .setSpanKind(SpanKind.INTERNAL)
            .startSpan()
    if (span.isRecording) {
      span.setAttribute(Attributes.EVENT_NAME, hc.eventName)
      span.setAttribute(Attributes.OPERATION, hc.operation)
      span.setAttribute(Attributes.PROVIDER, hc.provider ?: "")
    }
    if (inert(span)) return block()
    val ctx = Context.current().with(span).with(providerSpan, span)
    return withContext(ctx.asContextElement()) { block() }
  }

  override suspend fun after(hc: HookContext, result: HookResult, hints: HookHints) {
    Context.current()
        .get(providerSpan)
        ?.setAttribute(Attributes.OUTCOME, if (result.dropped) "dropped" else "delivered")
  }

  override fun error(hc: HookContext, err: Throwable, hints: HookHints) {
    val span = Context.current().get(providerSpan) ?: return
    if (!span.isRecording) return
    span.setAttribute(Attributes.OUTCOME, "failed")
    span.setAttribute(Attributes.ERROR_TYPE, err.javaClass.name)
    span.recordException(err)
    span.setStatus(StatusCode.ERROR, err.message ?: "")
  }

  override fun finally(hc: HookContext, result: HookResult, hints: HookHints) {
    Context.current().get(providerSpan)?.end()
  }

  // Ends the call span, after every provider, or as soon as a hook cancelled the call. A
  // cancelled call, such as one sampling dropped or validation rejected, is recorded as dropped,
  // not as an error. The drop reason is an EventDroppedError's reason, when it has one, else the
  // error's message.
  override fun complete(hc: HookContext, error: Throwable?) {
    val span = Context.current().get(callSpan) ?: return
    if (error != null && span.isRecording) {
      span.setAttribute(Attributes.OUTCOME, "dropped")
      val reason =
          (error as? EventDroppedError)?.reason?.takeIf { it.isNotEmpty() }
              ?: error.message
              ?: error.javaClass.name
      span.setAttribute(Attributes.DROP_REASON, reason)
    }
    span.end()
  }

  companion object {
    // Instrumentation scope of the hook's tracer.
    const val SCOPE_NAME = "io.event-spec.hooks-otel"
  }
}

// traceContextHeaders returns a ProviderConfig.requestHeaders function that adds the current
// trace context to every provider request, using propagator, or the global propagator, looked
// up on each request:
//
//   EventSpecProvider(EventSpecConfig(..., ProviderConfig(requestHeaders = traceContextHeaders())))
//
// Not needed when the OpenTelemetry Java agent instruments the application: it adds the headers
// to HttpURLConnection requests itself.
fun traceContextHeaders(propagator: TextMapPropagator? = null): () -> Map<String, String> = {
  val headers = LinkedHashMap<String, String>()
  (propagator ?: GlobalOpenTelemetry.getOrNoop().propagators.textMapPropagator).inject(
      Context.current(),
      headers,
  ) { carrier, key, value ->
    carrier?.put(key, value)
  }
  headers
}
