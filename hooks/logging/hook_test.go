package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/hooks/logging"
	"github.com/dejanradmanovic/event-spec/hooks/sampling"
	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/noop"
	"github.com/dejanradmanovic/event-spec/spec"
)

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// logBuffer collects JSON log lines; slog handlers may be written to from several
// goroutines, since providers are dispatched concurrently.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	dec := json.NewDecoder(bytes.NewReader(b.buf.Bytes()))
	for dec.More() {
		var line map[string]any
		if err := dec.Decode(&line); err != nil {
			t.Fatalf("decode log line: %v", err)
		}
		out = append(out, line)
	}
	return out
}

func newLogger(level slog.Level) (*slog.Logger, *logBuffer) {
	buf := &logBuffer{}
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: level})), buf
}

// failing is a provider whose every call fails.
type failing struct{ *noop.Provider }

var errDown = errors.New("backend down")

func (failing) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{Name: "failing"}
}

func (failing) Track(context.Context, provider.TrackMessage) error { return errDown }

func track(t *testing.T, c *analytics.Client, opts ...analytics.TrackOption) error {
	t.Helper()
	ctx := analytics.WithAnalyticsContext(context.Background(), analytics.TransactionContext{
		UserID:      "user-1",
		AnonymousID: "anon-1",
	})
	return c.Track(ctx, analytics.Event{
		Name:       "Product Viewed",
		Properties: map[string]any{"product_id": "SKU-1", "email": "a@example.com"},
	}, opts...)
}

func byMsg(lines []map[string]any, msg string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["msg"] == msg {
			out = append(out, l)
		}
	}
	return out
}

func TestTrack_logsDispatchAndDelivery(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(logging.New(logger)),
	)
	if err := track(t, c); err != nil {
		t.Fatal(err)
	}

	lines := buf.lines(t)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %v", len(lines), lines)
	}
	dispatch, delivered := lines[0], lines[1]

	if dispatch["msg"] != "analytics event" || dispatch["level"] != "INFO" {
		t.Errorf("dispatch line = %v", dispatch)
	}
	for k, want := range map[string]any{
		"event": "Product Viewed", "operation": "track", "user_id": "user-1", "anonymous_id": "anon-1",
	} {
		if dispatch[k] != want {
			t.Errorf("dispatch %s = %v, want %v", k, dispatch[k], want)
		}
	}
	props, _ := dispatch["properties"].([]any)
	if len(props) != 2 || props[0] != "email" || props[1] != "product_id" {
		t.Errorf("properties = %v, want the sorted names only", dispatch["properties"])
	}
	traceID, _ := dispatch["trace_id"].(string)
	if !traceIDPattern.MatchString(traceID) {
		t.Errorf("trace_id = %q, want 32 lowercase hex characters", traceID)
	}

	if delivered["msg"] != "analytics event delivered" || delivered["level"] != "INFO" {
		t.Errorf("delivered line = %v", delivered)
	}
	for k, want := range map[string]any{
		"event": "Product Viewed", "operation": "track", "provider": "noop", "outcome": "delivered", "trace_id": traceID,
	} {
		if delivered[k] != want {
			t.Errorf("delivered %s = %v, want %v", k, delivered[k], want)
		}
	}
	if ms, ok := delivered["latency_ms"].(float64); !ok || ms < 0 {
		t.Errorf("latency_ms = %v, want a non-negative number", delivered["latency_ms"])
	}
	if _, ok := delivered["user_id"]; ok {
		t.Error("provider lines should not repeat the user ID")
	}
}

func TestTrack_providerFailure_logsErrorLine(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(
		analytics.WithProviders(noop.New(), failing{noop.New()}),
		analytics.WithHooks(logging.New(logger)),
	)
	_ = track(t, c) // one provider delivered, so Track reports success

	lines := buf.lines(t)
	failed := byMsg(lines, "analytics event failed")
	delivered := byMsg(lines, "analytics event delivered")
	if len(failed) != 1 || len(delivered) != 1 {
		t.Fatalf("want one failed and one delivered line, got %v", lines)
	}
	f := failed[0]
	if f["level"] != "ERROR" || f["provider"] != "failing" || f["outcome"] != "failed" || f["error"] != "backend down" {
		t.Errorf("failed line = %v", f)
	}
	if _, ok := f["latency_ms"].(float64); !ok {
		t.Errorf("failed line has no latency_ms: %v", f)
	}
	traceID := byMsg(lines, "analytics event")[0]["trace_id"]
	if f["trace_id"] != traceID || delivered[0]["trace_id"] != traceID {
		t.Errorf("trace IDs differ across one call: %v", lines)
	}
}

func TestTrack_eachCallHasItsOwnTraceID(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(analytics.WithProviders(noop.New()), analytics.WithHooks(logging.New(logger)))
	for range 2 {
		if err := track(t, c); err != nil {
			t.Fatal(err)
		}
	}
	dispatch := byMsg(buf.lines(t), "analytics event")
	if len(dispatch) != 2 || dispatch[0]["trace_id"] == dispatch[1]["trace_id"] {
		t.Errorf("want two calls with different trace IDs, got %v", dispatch)
	}
}

func TestWithPropertyValues_logsValues(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(logging.New(logger, logging.WithPropertyValues())),
	)
	if err := track(t, c); err != nil {
		t.Fatal(err)
	}
	props, _ := buf.lines(t)[0]["properties"].(map[string]any)
	if props["product_id"] != "SKU-1" || props["email"] != "a@example.com" {
		t.Errorf("properties = %v, want names and values", props)
	}
}

func TestWithTraceID(t *testing.T) {
	type key struct{}
	fromCtx := func(ctx context.Context) string { s, _ := ctx.Value(key{}).(string); return s }

	t.Run("uses the context's trace ID", func(t *testing.T) {
		logger, buf := newLogger(slog.LevelInfo)
		c := analytics.NewClient(
			analytics.WithProviders(noop.New()),
			analytics.WithHooks(logging.New(logger, logging.WithTraceID(fromCtx))),
		)
		ctx := context.WithValue(context.Background(), key{}, "4bf92f3577b34da6a3ce929d0e0e4736")
		if err := c.Track(ctx, analytics.Event{Name: "Clicked"}); err != nil {
			t.Fatal(err)
		}
		for _, l := range buf.lines(t) {
			if l["trace_id"] != "4bf92f3577b34da6a3ce929d0e0e4736" {
				t.Errorf("trace_id = %v", l["trace_id"])
			}
		}
	})

	t.Run("generates one when the context has none", func(t *testing.T) {
		logger, buf := newLogger(slog.LevelInfo)
		c := analytics.NewClient(
			analytics.WithProviders(noop.New()),
			analytics.WithHooks(logging.New(logger, logging.WithTraceID(fromCtx))),
		)
		if err := c.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
			t.Fatal(err)
		}
		lines := buf.lines(t)
		id, _ := lines[0]["trace_id"].(string)
		if !traceIDPattern.MatchString(id) || lines[1]["trace_id"] != id {
			t.Errorf("want one generated trace ID on every line, got %v", lines)
		}
	})
}

func TestWithLevel(t *testing.T) {
	// The handler shows Info and up; the hook logs successes at Debug, so only the
	// failure, at Error, is written. It still carries the call's trace ID and latency.
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(
		analytics.WithProviders(noop.New(), failing{noop.New()}),
		analytics.WithHooks(logging.New(logger, logging.WithLevel(slog.LevelDebug))),
	)
	_ = track(t, c)

	lines := buf.lines(t)
	if len(lines) != 1 || lines[0]["msg"] != "analytics event failed" {
		t.Fatalf("want only the failure line, got %v", lines)
	}
	if !traceIDPattern.MatchString(lines[0]["trace_id"].(string)) {
		t.Errorf("trace_id = %v", lines[0]["trace_id"])
	}
	if _, ok := lines[0]["latency_ms"]; !ok {
		t.Error("latency_ms missing")
	}

	logger, buf = newLogger(slog.LevelDebug)
	c = analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(logging.New(logger, logging.WithLevel(slog.LevelDebug))),
	)
	_ = track(t, c)
	for _, l := range buf.lines(t) {
		if l["level"] != "DEBUG" {
			t.Errorf("level = %v, want DEBUG", l["level"])
		}
	}
}

func TestOperations(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(analytics.WithProviders(noop.New()), analytics.WithHooks(logging.New(logger)))
	ctx := context.Background()
	if err := c.Identify(ctx, "user-1", map[string]any{"plan": "pro"}); err != nil {
		t.Fatal(err)
	}
	dispatch := byMsg(buf.lines(t), "analytics event")
	if len(dispatch) != 1 || dispatch[0]["operation"] != "identify" {
		t.Fatalf("dispatch = %v", dispatch)
	}
	if props, _ := dispatch[0]["properties"].([]any); len(props) != 1 || props[0] != "plan" {
		t.Errorf("traits = %v, want names only", dispatch[0]["properties"])
	}
}

func samplingDropAll() *sampling.Hook {
	return sampling.New(func(string) (*spec.EventDef, bool) {
		return &spec.EventDef{Hooks: &spec.HookConfig{Sampling: &spec.SamplingConfig{Strategy: spec.SamplingRandom, Rate: 0}}}, true
	})
}

func TestSampling(t *testing.T) {
	t.Run("dropped before the logging hook: nothing is logged", func(t *testing.T) {
		logger, buf := newLogger(slog.LevelDebug)
		c := analytics.NewClient(
			analytics.WithProviders(noop.New()),
			analytics.WithHooks(samplingDropAll(), logging.New(logger)),
		)
		if err := track(t, c); err != nil {
			t.Fatalf("err = %v, want nil: a drop is not an error", err)
		}
		if lines := buf.lines(t); len(lines) != 0 {
			t.Errorf("want no lines, got %v", lines)
		}
	})

	t.Run("dropped after the logging hook: the dispatch line and a dropped line, no failure", func(t *testing.T) {
		logger, buf := newLogger(slog.LevelDebug)
		c := analytics.NewClient(
			analytics.WithProviders(noop.New()),
			analytics.WithHooks(logging.New(logger), samplingDropAll()),
		)
		if err := track(t, c); err != nil {
			t.Fatalf("err = %v, want nil: a drop is not an error", err)
		}
		lines := buf.lines(t)
		if len(lines) != 2 || lines[0]["msg"] != "analytics event" {
			t.Fatalf("want the dispatch line and a dropped line, got %v", lines)
		}
		if l := lines[1]; l["msg"] != "analytics event dropped" || l["outcome"] != "dropped" || l["drop_reason"] != "sampling policy" || l["trace_id"] != lines[0]["trace_id"] {
			t.Errorf("dropped line %v", l)
		}
	})
}

// recorder captures the envelope that reaches the hooks after the logging hook.
type recorder struct {
	hooks.UnimplementedHook
	before *hooks.EventEnvelope
}

func (r *recorder) Before(_ context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	r.before, _ = hc.Message.(*hooks.EventEnvelope)
	return nil, nil
}

// tagger adds its own metadata entry, as any hook may.
type tagger struct{ hooks.UnimplementedHook }

func (tagger) Before(_ context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	env := *hc.Message.(*hooks.EventEnvelope)
	env.Metadata = map[string]any{"consent": "granted"}
	return &env, nil
}

func TestEnvelopePassedOnUnchanged(t *testing.T) {
	logger, _ := newLogger(slog.LevelInfo)
	rec := &recorder{}
	c := analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(tagger{}, logging.New(logger), rec),
	)
	props := map[string]any{"product_id": "SKU-1"}
	if err := c.Track(context.Background(), analytics.Event{Name: "Clicked", Properties: props}); err != nil {
		t.Fatal(err)
	}
	if rec.before == nil {
		t.Fatal("no envelope reached the next hook")
	}
	if rec.before.EventName != "Clicked" || rec.before.Properties["product_id"] != "SKU-1" || len(rec.before.Properties) != 1 {
		t.Errorf("event changed: %+v", rec.before)
	}
	if rec.before.Metadata["consent"] != "granted" {
		t.Errorf("an earlier hook's metadata was lost: %v", rec.before.Metadata)
	}
	if len(props) != 1 {
		t.Errorf("caller's properties were modified: %v", props)
	}
}

func TestEnvelopeReplacedByLaterHook_providerLinesWithoutState(t *testing.T) {
	// A later hook that builds a new envelope drops the logging hook's metadata. The
	// provider lines are still written, without latency and without a made-up trace ID.
	logger, buf := newLogger(slog.LevelInfo)
	c := analytics.NewClient(
		analytics.WithProviders(noop.New()),
		analytics.WithHooks(logging.New(logger), tagger{}),
	)
	if err := c.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}
	delivered := byMsg(buf.lines(t), "analytics event delivered")
	if len(delivered) != 1 {
		t.Fatalf("want one delivered line, got %v", delivered)
	}
	if _, ok := delivered[0]["trace_id"]; ok {
		t.Errorf("trace_id should be absent: %v", delivered[0])
	}
	if _, ok := delivered[0]["latency_ms"]; ok {
		t.Errorf("latency_ms should be absent: %v", delivered[0])
	}
}

func TestNew_nilLoggerUsesDefault(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	prev := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(prev) })

	c := analytics.NewClient(analytics.WithProviders(noop.New()), analytics.WithHooks(logging.New(nil)))
	if err := c.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}
	if len(buf.lines(t)) != 2 {
		t.Errorf("want two lines on the default logger, got %v", buf.lines(t))
	}
}

func TestConcurrentProviders(t *testing.T) {
	logger, buf := newLogger(slog.LevelInfo)
	ps := []provider.Provider{noop.New(), noop.New(), noop.New(), failing{noop.New()}}
	c := analytics.NewClient(analytics.WithProviders(ps...), analytics.WithHooks(logging.New(logger)))

	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { _ = track(t, c) })
	}
	wg.Wait()

	lines := buf.lines(t)
	if got := len(lines); got != 20*(1+len(ps)) {
		t.Fatalf("got %d lines, want %d", got, 20*(1+len(ps)))
	}
	perTrace := map[any]int{}
	for _, l := range lines {
		perTrace[l["trace_id"]]++
	}
	if len(perTrace) != 20 {
		t.Errorf("want 20 distinct trace IDs, got %d", len(perTrace))
	}
	for id, n := range perTrace {
		if n != 1+len(ps) {
			t.Errorf("trace %v has %d lines, want %d", id, n, 1+len(ps))
		}
	}
}
