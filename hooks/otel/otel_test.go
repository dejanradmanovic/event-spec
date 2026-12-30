package otel_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	otelhook "github.com/dejanradmanovic/event-spec/hooks/otel"
	"github.com/dejanradmanovic/event-spec/hooks/sampling"
	"github.com/dejanradmanovic/event-spec/hooks/validation"
	"github.com/dejanradmanovic/event-spec/provider"
	eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/dejanradmanovic/event-spec/testutil"
)

func newTracing(t *testing.T) (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return tp, rec
}

// failingProvider fails every call.
type failingProvider struct{ *testutil.CaptureProvider }

var errDown = errors.New("backend down")

func (failingProvider) Track(context.Context, provider.TrackMessage) error { return errDown }

func attrs(s sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	m := map[attribute.Key]attribute.Value{}
	for _, kv := range s.Attributes() {
		m[kv.Key] = kv.Value
	}
	return m
}

func byName(spans []sdktrace.ReadOnlySpan) map[string]sdktrace.ReadOnlySpan {
	m := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range spans {
		m[s.Name()] = s
	}
	return m
}

func TestTrack_callSpanWithAChildPerProvider(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok"), failingProvider{testutil.NewCaptureProvider("failing")}),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp))),
	)

	parentCtx, parent := tp.Tracer("test").Start(context.Background(), "request")
	err := client.Track(parentCtx, analytics.Event{Name: "Product Viewed"}, analytics.WithContextOverride(analytics.AnalyticsContext{UserID: "user-1"}))
	parent.End()
	if err != nil {
		t.Fatal(err)
	}

	spans := byName(rec.Ended())
	if len(spans) != 4 {
		t.Fatalf("ended spans: %v", spans)
	}
	call := spans["analytics track"]
	if call == nil {
		t.Fatalf("no call span in %v", spans)
	}
	if call.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Error("the call span must be a child of the active span")
	}
	if call.SpanKind() != trace.SpanKindInternal {
		t.Errorf("call span kind %v", call.SpanKind())
	}
	a := attrs(call)
	if a[otelhook.EventNameKey].AsString() != "Product Viewed" || a[otelhook.OperationKey].AsString() != "track" {
		t.Errorf("call span attributes %v", a)
	}
	if _, ok := a["user.id"]; ok {
		t.Error("user.id must not be recorded unless WithUserID is set")
	}
	if call.Status().Code != codes.Unset {
		t.Errorf("call span status %v", call.Status())
	}

	ok := spans["analytics track ok"]
	if ok == nil || ok.Parent().SpanID() != call.SpanContext().SpanID() {
		t.Fatalf("ok provider span missing or not a child of the call span: %v", ok)
	}
	if got := attrs(ok)[otelhook.OutcomeKey].AsString(); got != otelhook.OutcomeDelivered {
		t.Errorf("ok outcome %q", got)
	}
	if got := attrs(ok)[otelhook.ProviderKey].AsString(); got != "ok" {
		t.Errorf("ok provider attribute %q", got)
	}

	failed := spans["analytics track failing"]
	if failed == nil || failed.Parent().SpanID() != call.SpanContext().SpanID() {
		t.Fatalf("failing provider span missing or not a child of the call span: %v", failed)
	}
	fa := attrs(failed)
	if fa[otelhook.OutcomeKey].AsString() != otelhook.OutcomeFailed || fa["error.type"].AsString() != "*errors.errorString" {
		t.Errorf("failing span attributes %v", fa)
	}
	if failed.Status().Code != codes.Error || failed.Status().Description != "backend down" {
		t.Errorf("failing span status %v", failed.Status())
	}
	if len(failed.Events()) != 1 || failed.Events()[0].Name != "exception" {
		t.Errorf("the error must be recorded on the span: %v", failed.Events())
	}
	// The call span ends last, after every provider span.
	for _, s := range []sdktrace.ReadOnlySpan{ok, failed} {
		if s.EndTime().After(call.EndTime()) {
			t.Errorf("%s ended after the call span", s.Name())
		}
	}
}

func TestEveryProviderFailingStillEndsEverySpan(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(failingProvider{testutil.NewCaptureProvider("a")}, failingProvider{testutil.NewCaptureProvider("b")}),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp))),
	)
	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}
	if n := len(rec.Ended()); n != 3 {
		t.Errorf("ended spans %d, want 3", n)
	}
	if n := len(rec.Started()); n != 3 {
		t.Errorf("started spans %d, want 3", n)
	}
}

func TestWithUserIDRecordsUserID(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp), otelhook.WithUserID())),
	)
	err := client.Track(context.Background(), analytics.Event{Name: "Clicked"},
		analytics.WithContextOverride(analytics.AnalyticsContext{UserID: "user-1"}))
	if err != nil {
		t.Fatal(err)
	}
	call := byName(rec.Ended())["analytics track"]
	if call == nil {
		t.Fatalf("no call span: %v", rec.Ended())
	}
	if got := attrs(call)["user.id"].AsString(); got != "user-1" {
		t.Errorf("user.id %q", got)
	}
}

func TestOtherOperationsAreTraced(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp))),
	)
	if err := client.Identify(context.Background(), "user-1", map[string]any{"plan": "pro"}); err != nil {
		t.Fatal(err)
	}
	spans := byName(rec.Ended())
	call := spans["analytics identify"]
	if call == nil || spans["analytics identify ok"] == nil {
		t.Fatalf("identify spans: %v", spans)
	}
	if got := attrs(call)[otelhook.EventNameKey].AsString(); got != "$identify" {
		t.Errorf("event name %q", got)
	}
}

func sampledOut(string) (*spec.EventDef, bool) {
	return &spec.EventDef{
		Name: "clicked", EventName: "Clicked", Version: "1-0-0",
		Status: spec.StatusActive, Type: spec.TypeTrack,
		Hooks: &spec.HookConfig{Sampling: &spec.SamplingConfig{Strategy: spec.SamplingRandom, Rate: 0}},
	}, true
}

func TestAnEventDroppedAfterTheHookEndsTheCallSpanAsDropped(t *testing.T) {
	tp, rec := newTracing(t)
	capture := testutil.NewCaptureProvider("ok")
	client := analytics.NewClient(
		analytics.WithProviders(capture),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp)), sampling.New(sampledOut)),
	)
	err := client.Track(context.Background(), analytics.Event{Name: "Clicked"})
	if err != nil {
		t.Fatalf("Track error %v, want nil: a drop is not an error", err)
	}
	spans := rec.Ended()
	if len(spans) != 1 || len(rec.Started()) != 1 {
		t.Fatalf("want only the call span, ended: %v", spans)
	}
	a := attrs(spans[0])
	if a[otelhook.OutcomeKey].AsString() != otelhook.OutcomeDropped || !strings.Contains(a[otelhook.DropReasonKey].AsString(), "sampling") {
		t.Errorf("dropped call span attributes %v", a)
	}
	if spans[0].Status().Code == codes.Error {
		t.Error("a dropped event is not an error")
	}
}

func TestAnEventDroppedBeforeTheHookLeavesNoSpan(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(sampling.New(sampledOut), otelhook.New(otelhook.WithTracerProvider(tp))),
	)
	_ = client.Track(context.Background(), analytics.Event{Name: "Clicked"})
	if n := len(rec.Started()); n != 0 {
		t.Errorf("started spans %d, want 0", n)
	}
}

func TestAnInvalidEventIsTracedAsDropped(t *testing.T) {
	tp, rec := newTracing(t)
	lookup := func(string) (*spec.EventDef, bool) {
		return &spec.EventDef{
			Name: "clicked", EventName: "Clicked", Version: "1-0-0",
			Status: spec.StatusActive, Type: spec.TypeTrack,
			Properties: map[string]spec.PropertyDef{"button": {Type: spec.PropertyTypeString, Required: true}},
		}, true
	}
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp)), validation.New(lookup, nil)),
	)
	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked", Properties: map[string]any{"other": 1}}); err == nil {
		t.Fatal("validation should reject the event")
	}
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("ended spans %v", spans)
	}
	if got := attrs(spans[0])[otelhook.OutcomeKey].AsString(); got != otelhook.OutcomeDropped {
		t.Errorf("outcome %q", got)
	}
	if spans[0].Status().Code == codes.Error {
		t.Error("an invalid event is recorded as dropped, not as an error")
	}
}

// otherSpanHook is a later context hook that makes its own spans current.
type otherSpanHook struct {
	hooks.UnimplementedHook
	tracer trace.Tracer
}

func (h otherSpanHook) BeforeContext(ctx context.Context, _ hooks.HookContext, _ hooks.HookHints) (context.Context, *hooks.EventEnvelope, error) {
	ctx, span := h.tracer.Start(ctx, "other")
	span.End()
	return ctx, nil, nil
}

func (h otherSpanHook) ProviderContext(ctx context.Context, _ hooks.HookContext) context.Context {
	ctx, span := h.tracer.Start(ctx, "other provider")
	span.End()
	return ctx
}

func TestEndsItsOwnSpansWhenAnotherHookMakesItsSpanCurrent(t *testing.T) {
	tp, rec := newTracing(t)
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp)), otherSpanHook{tracer: tp.Tracer("other")}),
	)
	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}
	spans := byName(rec.Ended())
	for _, name := range []string{"analytics track", "analytics track ok"} {
		if spans[name] == nil {
			t.Errorf("%s was not ended: %v", name, spans)
		}
	}
	if got := attrs(spans["analytics track ok"])[otelhook.OutcomeKey].AsString(); got != otelhook.OutcomeDelivered {
		t.Errorf("outcome %q recorded on the wrong span", got)
	}
}

func TestWithoutAnSDKTheHookChangesNothing(t *testing.T) {
	capture := testutil.NewCaptureProvider("ok")
	client := analytics.NewClient(
		analytics.WithProviders(capture),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(noop.NewTracerProvider()))),
	)
	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked", Properties: map[string]any{"a": 1}}); err != nil {
		t.Fatal(err)
	}
	if len(capture.Tracks) != 1 || capture.Tracks[0].Properties["a"] != 1 {
		t.Errorf("provider received %v", capture.Tracks)
	}
}

func BenchmarkTrackWithNoopTracer(b *testing.B) {
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("ok")),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(noop.NewTracerProvider()))),
	)
	ctx := context.Background()
	for b.Loop() {
		_ = client.Track(ctx, analytics.Event{Name: "Clicked"})
	}
}

// TestProviderRequestsCarryTheCurrentSpan sends a call through the real event-spec server
// provider, whose transport is wrapped with otel.Transport, and checks each request's
// traceparent names the span it is sent under. The provider sends calls in batches, so that is
// the span around the flush.
func TestProviderRequestsCarryTheCurrentSpan(t *testing.T) {
	tp, _ := newTracing(t)
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	var mu sync.Mutex
	var traceparents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		traceparents = append(traceparents, r.Header.Get("Traceparent"))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	cfg := eventspec.Config{BaseURL: srv.URL, APIKey: "key", Source: "test"}
	cfg.SecretType = provider.SecretInline
	cfg.WrapTransport = otelhook.Transport
	p, err := eventspec.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	client := analytics.NewClient(
		analytics.WithProviders(p),
		analytics.WithHooks(otelhook.New(otelhook.WithTracerProvider(tp))),
	)
	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}

	ctx, span := tp.Tracer("test").Start(context.Background(), "flush")
	if err := client.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	span.End()

	if len(traceparents) != 2 { // the batch, then the server's own flush
		t.Fatalf("requests %d", len(traceparents))
	}
	want := "00-" + span.SpanContext().TraceID().String() + "-" + span.SpanContext().SpanID().String() + "-01"
	for _, got := range traceparents {
		if got != want {
			t.Errorf("traceparent %q, want %q", got, want)
		}
	}
}

func TestTransportLeavesRequestsWithoutATraceUnchanged(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
	}))
	defer srv.Close()
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	client := &http.Client{Transport: otelhook.Transport(http.DefaultTransport)}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, http.NoBody)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if got.Get("Traceparent") != "" {
		t.Errorf("unexpected traceparent %q", got.Get("Traceparent"))
	}
	if req.Header.Get("Traceparent") != "" {
		t.Error("the caller's request must not be modified")
	}
}
