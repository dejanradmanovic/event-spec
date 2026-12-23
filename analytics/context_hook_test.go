package analytics_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/testutil"
)

type ctxKey string

// ctxProvider records the context values each call sees.
type ctxProvider struct {
	*testutil.CaptureProvider
	fail error

	mu   sync.Mutex
	seen []string
}

func newCtxProvider(name string, fail error) *ctxProvider {
	return &ctxProvider{CaptureProvider: testutil.NewCaptureProvider(name), fail: fail}
}

func (p *ctxProvider) record(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	call, _ := ctx.Value(ctxKey("call")).(string)
	prov, _ := ctx.Value(ctxKey("provider")).(string)
	p.seen = append(p.seen, call+"/"+prov)
	return p.fail
}

func (p *ctxProvider) Track(ctx context.Context, _ provider.TrackMessage) error {
	return p.record(ctx)
}

func (p *ctxProvider) Identify(ctx context.Context, _ provider.IdentifyMessage) error {
	return p.record(ctx)
}

// recorder logs every stage, with the context values it sees, into a shared log.
type recorder struct {
	name string
	mu   *sync.Mutex
	log  *[]string
}

func (r recorder) add(entry string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*r.log = append(*r.log, r.name+":"+entry)
}

func values(ctx context.Context) string {
	call, _ := ctx.Value(ctxKey("call")).(string)
	prov, _ := ctx.Value(ctxKey("provider")).(string)
	return call + "/" + prov
}

// plainHook implements only Hook, and checks the context it is given.
type plainHook struct {
	hooks.UnimplementedHook
	recorder
	cancel error
}

func (h plainHook) Before(ctx context.Context, _ hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	h.add("before " + values(ctx))
	return nil, h.cancel
}

func (h plainHook) After(ctx context.Context, hc hooks.HookContext, _ hooks.HookResult, _ hooks.HookHints) error {
	h.add("after " + hc.Provider + " " + values(ctx))
	return nil
}

// contextHook derives the call and provider contexts and records Complete.
type contextHook struct {
	hooks.UnimplementedHook
	recorder
}

func (h contextHook) BeforeContext(ctx context.Context, _ hooks.HookContext, _ hooks.HookHints) (context.Context, *hooks.EventEnvelope, error) {
	h.add("beforeContext " + values(ctx))
	return context.WithValue(ctx, ctxKey("call"), h.name), nil, nil
}

func (h contextHook) ProviderContext(ctx context.Context, hc hooks.HookContext) context.Context {
	return context.WithValue(ctx, ctxKey("provider"), hc.Provider)
}

func (h contextHook) Error(ctx context.Context, hc hooks.HookContext, _ error, _ hooks.HookHints) {
	h.add("error " + hc.Provider + " " + values(ctx))
}

func (h contextHook) Finally(ctx context.Context, hc hooks.HookContext, _ hooks.HookResult, _ hooks.HookHints) {
	h.add("finally " + hc.Provider + " " + values(ctx))
}

func (h contextHook) Complete(ctx context.Context, hc hooks.HookContext, err error) {
	h.add("complete " + hc.EventName + " " + values(ctx) + " " + errString(err))
}

// completeHook implements CompleteHook but not ContextHook.
type completeHook struct {
	hooks.UnimplementedHook
	recorder
}

func (h completeHook) Complete(_ context.Context, _ hooks.HookContext, err error) {
	h.add("complete " + errString(err))
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func newLog() (*sync.Mutex, *[]string) { return &sync.Mutex{}, &[]string{} }

func TestContextHook_derivedContextReachesLaterHooksProvidersAndStages(t *testing.T) {
	mu, log := newLog()
	ok := newCtxProvider("ok", nil)
	failing := newCtxProvider("failing", errors.New("down"))
	client := analytics.NewClient(
		analytics.WithProviders(ok, failing),
		analytics.WithHooks(
			plainHook{recorder: recorder{"first", mu, log}},
			contextHook{recorder: recorder{"otel", mu, log}},
			plainHook{recorder: recorder{"last", mu, log}},
		),
	)

	if err := client.Track(context.Background(), analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}

	if got := ok.seen; !slices.Equal(got, []string{"otel/ok"}) {
		t.Errorf("ok provider ctx: %v", got)
	}
	if got := failing.seen; !slices.Equal(got, []string{"otel/failing"}) {
		t.Errorf("failing provider ctx: %v", got)
	}
	for _, want := range []string{
		"first:before /",         // before the context hook: the caller's context
		"otel:beforeContext /",   //
		"last:before otel/",      // after it: the derived context
		"last:after ok otel/ok",  // per provider: that provider's context
		"first:after ok otel/ok", //
		"otel:error failing otel/failing",
		"otel:finally ok otel/ok",
		"otel:finally failing otel/failing",
		"otel:complete Clicked otel/ <nil>", // once, with the call's context
	} {
		if !slices.Contains(*log, want) {
			t.Errorf("missing %q in %q", want, *log)
		}
	}
	if n := countPrefix(*log, "otel:complete"); n != 1 {
		t.Errorf("Complete ran %d times, want 1", n)
	}
	if last := (*log)[len(*log)-1]; last != "otel:complete Clicked otel/ <nil>" {
		t.Errorf("Complete must run after every provider's stages; last entry %q", last)
	}
}

func TestCompleteHook_runsForHooksWhoseBeforeRanWhenCancelled(t *testing.T) {
	mu, log := newLog()
	dropped := errors.New("sampled out")
	cap := testutil.NewCaptureProvider("cap")
	client := analytics.NewClient(
		analytics.WithProviders(cap),
		analytics.WithHooks(
			completeHook{recorder: recorder{"a", mu, log}},
			contextHook{recorder: recorder{"b", mu, log}},
			plainHook{recorder: recorder{"sampler", mu, log}, cancel: dropped},
			completeHook{recorder: recorder{"never", mu, log}},
		),
	)

	err := client.Track(context.Background(), analytics.Event{Name: "Clicked"})
	if !errors.Is(err, dropped) {
		t.Fatalf("Track error: %v", err)
	}
	if len(cap.Tracks) != 0 {
		t.Fatal("a cancelled event must not reach providers")
	}
	want := []string{
		"b:beforeContext /",
		"sampler:before b/",
		"b:complete Clicked b/ sampled out", // reverse order
		"a:complete sampled out",
	}
	if !slices.Equal(*log, want) {
		t.Errorf("log:\n got %q\nwant %q", *log, want)
	}
}

func TestCompleteHook_runsWithNoProvidersAndForEveryOperation(t *testing.T) {
	mu, log := newLog()
	client := analytics.NewClient(analytics.WithHooks(completeHook{recorder: recorder{"c", mu, log}}))
	ctx := context.Background()
	if err := client.Track(ctx, analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*log, []string{"c:complete <nil>"}) {
		t.Errorf("no providers: %q", *log)
	}

	*log = nil
	client.AddProvider(newCtxProvider("p", nil))
	if err := client.Identify(ctx, "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*log, []string{"c:complete <nil>"}) {
		t.Errorf("identify: %q", *log)
	}
}

func TestCompleteHook_notCalledForNoopOrDraftEvents(t *testing.T) {
	mu, log := newLog()
	client := analytics.NewClient(
		analytics.WithProviders(testutil.NewCaptureProvider("cap")),
		analytics.WithHooks(completeHook{recorder: recorder{"c", mu, log}}),
	)
	ctx := context.Background()
	_ = client.Track(ctx, analytics.Event{Name: "Draft", Status: analytics.EventStatusDraft})
	_ = client.Track(ctx, analytics.Event{Name: "Noop"}, analytics.WithNoop())
	if len(*log) != 0 {
		t.Errorf("no hook stage runs for noop and draft events, got %q", *log)
	}
}

func countPrefix(entries []string, prefix string) int {
	n := 0
	for _, e := range entries {
		if len(e) >= len(prefix) && e[:len(prefix)] == prefix {
			n++
		}
	}
	return n
}
