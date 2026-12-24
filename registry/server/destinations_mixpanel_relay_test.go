package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

// The relay delivers to a mixpanel destination through Mixpanel's track API, with the
// project token from its environment and the caller's address.
func TestRelay_MixpanelDestination(t *testing.T) {
	var mu sync.Mutex
	var auths []string
	var batches [][]map[string]any
	mp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var events []map[string]any
		b, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(b))
		_ = json.Unmarshal([]byte(form.Get("data")), &events)
		mu.Lock()
		auths = append(auths, r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		batches = append(batches, events)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":1,"error":null}`))
	}))
	t.Cleanup(mp.Close)
	t.Setenv("EVENT_SPEC_TEST_MIXPANEL_TOKEN", "token-relay")

	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte(`
name: product
provider: mixpanel
config:
  api_key: "${EVENT_SPEC_TEST_MIXPANEL_TOKEN}"
  host: `+mp.URL+`
`), &dest); err != nil {
		t.Fatal(err)
	}

	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{"product": &dest}
	st.sources["web-app"].Destinations = []string{"product"}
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
	if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0]["event"] != st.events[0].EventName {
		t.Fatalf("Mixpanel received %v", batches)
	}
	props, _ := batches[0][0]["properties"].(map[string]any)
	if props["distinct_id"] != "anon-1" || props["token"] != "token-relay" || props["ip"] == nil {
		t.Errorf("properties %v", props)
	}
	if want := "/track?ip=1&verbose=1 "; auths[0] != want {
		t.Errorf("request = %q, want %q", auths[0], want)
	}
}
