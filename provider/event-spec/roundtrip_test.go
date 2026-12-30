package eventspec_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
	eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

// recordingProvider keeps the message context of each call it gets.
type recordingProvider struct {
	mu  sync.Mutex
	got []provider.MessageContext
}

func (r *recordingProvider) record(mc provider.MessageContext) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, mc)
	return nil
}

func (r *recordingProvider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{Name: "recording", Capabilities: provider.ProviderCapabilities{
		Track: true, Identify: true, Group: true, Page: true, Alias: true,
	}}
}
func (r *recordingProvider) Hooks() []hooks.Hook { return nil }
func (r *recordingProvider) Track(_ context.Context, m provider.TrackMessage) error {
	return r.record(m.MessageContext)
}
func (r *recordingProvider) Identify(_ context.Context, m provider.IdentifyMessage) error {
	return r.record(m.MessageContext)
}
func (r *recordingProvider) Group(_ context.Context, m provider.GroupMessage) error {
	return r.record(m.MessageContext)
}
func (r *recordingProvider) Page(_ context.Context, m provider.PageMessage) error {
	return r.record(m.MessageContext)
}
func (r *recordingProvider) Alias(_ context.Context, m provider.AliasMessage) error {
	return r.record(m.MessageContext)
}
func (r *recordingProvider) Flush(context.Context) error    { return nil }
func (r *recordingProvider) Shutdown(context.Context) error { return nil }

// An app's context attributes, sent through this provider and handed to a client the way the
// relay hands them on, reach the relay's providers as the same message context as they would
// reach a provider in the app.
func TestContextAttributesReachTheRelay(t *testing.T) {
	attrs := map[string]any{
		"ip_address": "1.2.3.4",
		"user_agent": "UA/1.0",
		"locale":     "sr-RS",
		"timezone":   "Europe/Belgrade",
		"library":    map[string]any{"name": "event-spec", "version": "1.0.0"},
		"app":        map[string]any{"name": "Shop", "version": "2.1.0"},
		"device":     map[string]any{"model": "Pixel 9"},
		"os":         map[string]any{"name": "Android", "version": "16"},
		"network":    map[string]any{"wifi": true},
		"screen":     map[string]any{"width": float64(1080), "height": float64(2400)},
		"session_id": "sess-abc",
	}
	ctx := context.Background()

	// What a provider in the app gets.
	direct := &recordingProvider{}
	app := analytics.NewClient(analytics.WithProviders(direct))
	if err := app.Track(ctx, analytics.Event{Name: "Clicked"},
		analytics.WithContextOverride(analytics.AnalyticsContext{Attributes: attrs})); err != nil {
		t.Fatal(err)
	}

	// The relay's side: a client whose call gets the request's context attributes.
	relayed := &recordingProvider{}
	relay := analytics.NewClient(analytics.WithProviders(relayed))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Events []struct {
				EventName string `json:"event_name"`
				Context   struct {
					Attributes map[string]any `json:"attributes"`
				} `json:"context"`
			} `json:"events"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		for _, e := range req.Events {
			if err := relay.Track(r.Context(), analytics.Event{Name: e.EventName},
				analytics.WithContextOverride(analytics.AnalyticsContext{Attributes: e.Context.Attributes})); err != nil {
				t.Error(err)
			}
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	p, err := eventspec.New(eventspec.Config{BaseURL: srv.URL, APIKey: "k", Source: "web"})
	if err != nil {
		t.Fatal(err)
	}
	sender := analytics.NewClient(analytics.WithProviders(p))
	if err := sender.Track(ctx, analytics.Event{Name: "Clicked"},
		analytics.WithContextOverride(analytics.AnalyticsContext{Attributes: attrs})); err != nil {
		t.Fatal(err)
	}

	if err := sender.Flush(ctx); err != nil {
		t.Fatal(err)
	}

	if len(direct.got) != 1 || len(relayed.got) != 1 {
		t.Fatalf("calls: direct %d, relayed %d", len(direct.got), len(relayed.got))
	}
	if !reflect.DeepEqual(relayed.got[0], direct.got[0]) {
		t.Errorf("relayed context\n%#v\nwant\n%#v", relayed.got[0], direct.got[0])
	}
	if relayed.got[0].Locale != "sr-RS" {
		t.Errorf("locale = %q", relayed.got[0].Locale)
	}
}
