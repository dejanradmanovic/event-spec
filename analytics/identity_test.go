package analytics_test

import (
	"context"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/testutil"
)

// userHook records the user ID each stage sees.
type userHook struct {
	hooks.UnimplementedHook
	before, message, after []string
}

func (h *userHook) Before(_ context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	h.before = append(h.before, hc.Context.UserID)
	if env, ok := hc.Message.(*hooks.EventEnvelope); ok {
		h.message = append(h.message, env.Context.UserID)
	}
	return nil, nil
}

func (h *userHook) After(_ context.Context, hc hooks.HookContext, _ hooks.HookResult, _ hooks.HookHints) error {
	h.after = append(h.after, hc.Context.UserID)
	return nil
}

func TestIdentifyAndAlias_giveHooksTheIdentifiedUser(t *testing.T) {
	resetGlobal(t)
	cap := testutil.NewCaptureProvider("cap")
	h := &userHook{}
	client := analytics.NewClient(analytics.WithProviders(cap), analytics.WithHooks(h))
	ctx := context.Background()

	if err := client.Identify(ctx, "user-1", map[string]any{"plan": "pro"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Alias(ctx, "user-2", "anon-1"); err != nil {
		t.Fatal(err)
	}
	if err := client.Track(ctx, analytics.Event{Name: "Clicked"}); err != nil {
		t.Fatal(err)
	}

	want := []string{"user-1", "user-2", ""}
	for name, got := range map[string][]string{"before": h.before, "message": h.message, "after": h.after} {
		if len(got) != len(want) {
			t.Fatalf("%s: got %q, want %q", name, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %q, want %q", name, got, want)
				break
			}
		}
	}
	if got := cap.Identifies[0].UserID; got != "user-1" {
		t.Errorf("IdentifyMessage.UserID: got %q", got)
	}
	if got := cap.Aliases[0].UserID; got != "user-2" {
		t.Errorf("AliasMessage.UserID: got %q", got)
	}
}

func TestIdentifyAndAlias_keepAnAmbientUser(t *testing.T) {
	resetGlobal(t)
	cap := testutil.NewCaptureProvider("cap")
	h := &userHook{}
	client := analytics.NewClient(
		analytics.WithProviders(cap),
		analytics.WithHooks(h),
		analytics.WithContext(analytics.AnalyticsContext{UserID: "ambient"}),
	)
	ctx := context.Background()

	if err := client.Identify(ctx, "user-1", nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Alias(ctx, "user-2", "anon-1"); err != nil {
		t.Fatal(err)
	}
	if h.before[0] != "ambient" || h.before[1] != "ambient" {
		t.Errorf("hooks saw %q, want the ambient user", h.before)
	}
	// As before this change: Identify sends the ambient user, Alias the explicit one.
	if got := cap.Identifies[0].UserID; got != "ambient" {
		t.Errorf("IdentifyMessage.UserID: got %q", got)
	}
	if got := cap.Aliases[0].UserID; got != "user-2" {
		t.Errorf("AliasMessage.UserID: got %q", got)
	}
}
