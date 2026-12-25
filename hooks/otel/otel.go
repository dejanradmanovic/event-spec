// Package otel traces analytics calls with OpenTelemetry.
//
// The hook starts a span for every analytics call, and a child span for each provider the
// call is sent to. Provider calls run inside their span, so a provider whose HTTP transport is
// wrapped with [Transport] (or otelhttp.NewTransport) sends the W3C trace context with its
// requests. Without a configured OpenTelemetry SDK, the spans are no-ops.
//
//	client := analytics.NewClient(
//	    analytics.WithProviders(amplitudeProvider),
//	    analytics.WithHooks(otel.New()),
//	)
package otel

import (
	"context"
	"fmt"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/dejanradmanovic/event-spec/hooks"
)

// ScopeName is the instrumentation scope of the hook's tracer.
const ScopeName = "github.com/dejanradmanovic/event-spec/hooks/otel"

// Span attribute keys. They are the same in every event-spec SDK.
const (
	EventNameKey  = attribute.Key("analytics.event.name")  // event name; $identify, $group, $page or $alias for the other operations
	OperationKey  = attribute.Key("analytics.operation")   // track, identify, group, page or alias
	ProviderKey   = attribute.Key("analytics.provider")    // provider name, on provider spans
	OutcomeKey    = attribute.Key("analytics.outcome")     // delivered, failed or dropped
	DropReasonKey = attribute.Key("analytics.drop_reason") // why a hook dropped the event, on call spans
)

// Outcome values of [OutcomeKey].
const (
	OutcomeDelivered = "delivered"
	OutcomeFailed    = "failed"
	OutcomeDropped   = "dropped"
)

// Hook is the OpenTelemetry hook. Create it with [New].
type Hook struct {
	hooks.UnimplementedHook

	tracer trace.Tracer
	userID bool
}

var (
	_ hooks.ContextHook  = (*Hook)(nil)
	_ hooks.CompleteHook = (*Hook)(nil)
)

// Option configures a [Hook].
type Option func(*options)

type options struct {
	provider trace.TracerProvider
	userID   bool
}

// WithTracerProvider sets the tracer provider. The default is the global one,
// otel.GetTracerProvider(), looked up when the hook is created.
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(o *options) { o.provider = tp }
}

// WithUserID records the user ID of the merged analytics context as user.id on call spans.
// It is off by default: a user ID is personal data, and spans are often kept and shared
// more widely than analytics data.
func WithUserID() Option {
	return func(o *options) { o.userID = true }
}

// New returns the OpenTelemetry hook.
func New(opts ...Option) *Hook {
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}
	if o.provider == nil {
		o.provider = otel.GetTracerProvider()
	}
	return &Hook{tracer: o.provider.Tracer(ScopeName), userID: o.userID}
}

type callSpanKey struct{}

type providerSpanKey struct{}

// BeforeContext starts the call span, as a child of the span active in ctx if there is one,
// and returns the context the rest of the call runs in.
func (h *Hook) BeforeContext(ctx context.Context, hc hooks.HookContext, _ hooks.HookHints) (context.Context, *hooks.EventEnvelope, error) {
	ctx, span := h.tracer.Start(ctx, "analytics "+hc.Operation, trace.WithSpanKind(trace.SpanKindInternal))
	if span.IsRecording() {
		span.SetAttributes(EventNameKey.String(hc.EventName), OperationKey.String(hc.Operation))
		if h.userID && hc.Context.UserID != "" {
			span.SetAttributes(semconv.UserID(hc.Context.UserID))
		}
	}
	// The span is also stored under the hook's own key, so the later stages find it even if
	// another hook makes its own span current.
	return context.WithValue(ctx, callSpanKey{}, span), nil, nil
}

// ProviderContext starts the span for one provider's call, a child of the call span.
func (h *Hook) ProviderContext(ctx context.Context, hc hooks.HookContext) context.Context {
	ctx, span := h.tracer.Start(ctx, "analytics "+hc.Operation+" "+hc.Provider, trace.WithSpanKind(trace.SpanKindInternal))
	if span.IsRecording() {
		span.SetAttributes(
			EventNameKey.String(hc.EventName),
			OperationKey.String(hc.Operation),
			ProviderKey.String(hc.Provider),
		)
	}
	return context.WithValue(ctx, providerSpanKey{}, span)
}

// After records the provider's outcome: delivered, or dropped by the provider.
func (h *Hook) After(ctx context.Context, _ hooks.HookContext, result hooks.HookResult, _ hooks.HookHints) error {
	if span := spanFrom(ctx, providerSpanKey{}); span.IsRecording() {
		outcome := OutcomeDelivered
		if result.Dropped {
			outcome = OutcomeDropped
		}
		span.SetAttributes(OutcomeKey.String(outcome))
	}
	return nil
}

// Error records the provider's error on its span, with an error status.
func (h *Hook) Error(ctx context.Context, _ hooks.HookContext, err error, _ hooks.HookHints) {
	span := spanFrom(ctx, providerSpanKey{})
	if !span.IsRecording() {
		return
	}
	span.SetAttributes(OutcomeKey.String(OutcomeFailed), semconv.ErrorTypeKey.String(errorType(err)))
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

// Finally ends the provider span.
func (h *Hook) Finally(ctx context.Context, _ hooks.HookContext, _ hooks.HookResult, _ hooks.HookHints) {
	spanFrom(ctx, providerSpanKey{}).End()
}

// Complete ends the call span, after every provider, or as soon as a hook cancelled the call.
// A cancelled call, such as one sampling dropped or validation rejected, is recorded as
// dropped, not as an error.
func (h *Hook) Complete(ctx context.Context, _ hooks.HookContext, err error) {
	span := spanFrom(ctx, callSpanKey{})
	if err != nil && span.IsRecording() {
		reason := err.Error()
		if r, dropped := hooks.DropReason(err); dropped && r != "" {
			reason = r
		}
		span.SetAttributes(OutcomeKey.String(OutcomeDropped), DropReasonKey.String(reason))
	}
	span.End()
}

func spanFrom(ctx context.Context, key any) trace.Span {
	if span, ok := ctx.Value(key).(trace.Span); ok {
		return span
	}
	return trace.SpanFromContext(context.Background()) // a no-op span
}

func errorType(err error) string {
	return fmt.Sprintf("%T", err)
}

// Transport wraps an HTTP transport so every request carries the trace context of the
// request's context, using the global propagator, otel.GetTextMapPropagator(). Set it as a
// provider's ProviderConfig.WrapTransport:
//
//	cfg.ProviderConfig.WrapTransport = otel.Transport
//
// For HTTP client spans as well, use otelhttp.NewTransport instead.
func Transport(next http.RoundTripper) http.RoundTripper {
	return roundTripper{next: next}
}

type roundTripper struct{ next http.RoundTripper }

func (rt roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	carrier := propagation.HeaderCarrier{}
	otel.GetTextMapPropagator().Inject(req.Context(), carrier)
	if len(carrier) > 0 {
		// RoundTrippers must not modify the caller's request.
		req = req.Clone(req.Context())
		for k, v := range carrier {
			req.Header[k] = v
		}
	}
	return rt.next.RoundTrip(req)
}
