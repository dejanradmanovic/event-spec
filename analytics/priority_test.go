package analytics_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/testutil"
)

// propsSeenByHook records the properties the before hooks see.
type propsSeenByHook struct {
	hooks.UnimplementedHook
	seen []map[string]any
}

func (h *propsSeenByHook) Before(_ context.Context, hc hooks.HookContext, _ hooks.HookHints) (*hooks.EventEnvelope, error) {
	h.seen = append(h.seen, hc.Message.(*hooks.EventEnvelope).Properties)
	return nil, nil
}

func TestWithPropertyPriority_resolvesCollisionsForProviders(t *testing.T) {
	ctxAttrs := map[string]any{
		"plan":    "ctx-plan",
		"device":  map[string]any{"model": "ctx-model", "os": "ios", "screen": map[string]any{"w": 1, "h": 2}},
		"only_in": "context",
	}
	props := map[string]any{
		"plan":   "event-plan",
		"device": map[string]any{"model": "event-model", "screen": map[string]any{"w": 9}},
		"label":  "x",
	}
	tests := []struct {
		priority string
		want     map[string]any
	}{
		{"", props},
		{analytics.PropertyPriorityEventWins, props},
		{analytics.PropertyPriorityContextWins, map[string]any{
			"plan": "ctx-plan", "device": ctxAttrs["device"], "label": "x",
		}},
		{analytics.PropertyPriorityMerge, map[string]any{
			"plan": "event-plan",
			"device": map[string]any{
				"model": "event-model", "os": "ios", "screen": map[string]any{"w": 9, "h": 2},
			},
			"label": "x",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.priority, func(t *testing.T) {
			c := testutil.NewCaptureProvider("amplitude")
			hook := &propsSeenByHook{}
			client := analytics.NewClient(
				analytics.WithProviders(c),
				analytics.WithHooks(hook),
				analytics.WithContext(analytics.AnalyticsContext{Attributes: ctxAttrs}),
			)
			if err := client.Track(context.Background(), analytics.Event{Name: "A", Properties: props},
				analytics.WithPropertyPriority(tt.priority)); err != nil {
				t.Fatal(err)
			}
			if got := c.Tracks[0].Properties; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("provider got %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(hook.seen[0], props) {
				t.Errorf("hooks saw %v, want the event's own %v", hook.seen[0], props)
			}
			if props["plan"] != "event-plan" {
				t.Error("the caller's properties were changed")
			}
		})
	}
}
