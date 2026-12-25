package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

// The relay delivers to a ga4 destination through the Measurement Protocol, with the API
// secret from its environment and the event renamed by the spec's ga4 override: GA4
// takes no spaces in an event name.
func TestRelay_GA4Destination(t *testing.T) {
	var mu sync.Mutex
	var urls []string
	var bodies []map[string]any
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		urls = append(urls, r.URL.RequestURI())
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sink.Close)
	t.Setenv("EVENT_SPEC_TEST_GA4_API_SECRET", "secret-relay")

	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte(`
name: analytics
provider: ga4
config:
  api_key: "${EVENT_SPEC_TEST_GA4_API_SECRET}"
  measurement_id: G-RELAY
  proxy_url: `+sink.URL+`
`), &dest); err != nil {
		t.Fatal(err)
	}

	ts, st := newTestSrvWithConfig(t, server.Config{HooksDisabled: true})
	st.dests = map[string]*spec.DestinationDef{"analytics": &dest}
	st.sources["web-app"].Destinations = []string{"analytics"}
	st.events[0].ProviderOverrides = map[string]spec.ProviderOverride{
		"ga4": {EventName: "view_item", PropertyMap: map[string]string{"sku": "item_id"}},
	}
	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
		"source": "web-app", "event_name": st.events[0].EventName,
		"properties": map[string]any{"sku": "s1"},
		"context":    map[string]any{"anonymous_id": "client-1"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("track: want 202, got %d", resp.StatusCode)
	}
	resp = postJSON(t, ts, "/v1/flush", "viewer-tok", map[string]any{"source": "web-app"})
	resp.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("GA4 received %v", bodies)
	}
	if want := "/mp/collect?api_secret=secret-relay&measurement_id=G-RELAY"; urls[0] != want {
		t.Errorf("url = %q, want %q", urls[0], want)
	}
	events, _ := bodies[0]["events"].([]any)
	if bodies[0]["client_id"] != "client-1" || len(events) != 1 {
		t.Fatalf("body %v", bodies[0])
	}
	ev, _ := events[0].(map[string]any)
	params, _ := ev["params"].(map[string]any)
	if ev["name"] != "view_item" || params["item_id"] != "s1" {
		t.Errorf("event %v", ev)
	}
}
