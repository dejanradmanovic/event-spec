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

// The relay delivers to a posthog destination, with the project key from its environment.
func TestRelay_PostHogDestination(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	var batches [][]map[string]any
	ph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Batch []map[string]any `json:"batch"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		auths = append(auths, r.URL.Path+" "+r.Header.Get("Authorization"))
		batches = append(batches, body.Batch)
		mu.Unlock()
		results := map[string]any{}
		for _, ev := range body.Batch {
			results[ev["uuid"].(string)] = map[string]string{"result": "ok"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(ph.Close)
	t.Setenv("EVENT_SPEC_TEST_POSTHOG_KEY", "phc_relay")

	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte(`
name: product
provider: posthog
config:
  api_key: "${EVENT_SPEC_TEST_POSTHOG_KEY}"
  host: `+ph.URL+`
`), &dest); err != nil {
		t.Fatal(err)
	}

	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{"product": &dest}
	st.sources["web-app"].Destinations = []string{"product"}
	// PostHog needs a distinct ID: the user's, else the anonymous one.
	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
		"source": "web-app", "event_name": st.events[0].EventName,
		"context": map[string]any{"anonymous_id": "anon-1"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("track: want 202, got %d", resp.StatusCode)
	}
	resp = postJSON(t, ts, "/v1/flush", "viewer-tok", map[string]any{"source": "web-app"})
	resp.Body.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0]["event"] != st.events[0].EventName ||
		batches[0][0]["distinct_id"] != "anon-1" {
		t.Fatalf("PostHog received %v", batches)
	}
	if want := "/i/v1/analytics/events Bearer phc_relay"; auths[0] != want {
		t.Errorf("request = %q, want %q", auths[0], want)
	}
}
