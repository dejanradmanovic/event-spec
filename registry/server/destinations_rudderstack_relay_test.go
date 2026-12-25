package server_test

import (
	"encoding/base64"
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

// The relay delivers to a rudderstack destination through the data plane's batch API,
// with the write key from its environment.
func TestRelay_RudderStackDestination(t *testing.T) {
	var mu sync.Mutex
	var reqs []string
	var batches [][]map[string]any
	sg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Batch []map[string]any `json:"batch"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		reqs = append(reqs, r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		batches = append(batches, body.Batch)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	t.Cleanup(sg.Close)
	t.Setenv("EVENT_SPEC_TEST_RUDDERSTACK_WRITE_KEY", "key-relay")

	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte(`
name: warehouse
provider: rudderstack
config:
  api_key: "${EVENT_SPEC_TEST_RUDDERSTACK_WRITE_KEY}"
  data_plane_url: `+sg.URL+`
`), &dest); err != nil {
		t.Fatal(err)
	}

	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{"warehouse": &dest}
	st.sources["web-app"].Destinations = []string{"warehouse"}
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
	if len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("RudderStack received %v", batches)
	}
	m := batches[0][0]
	if m["type"] != "track" || m["event"] != st.events[0].EventName || m["anonymousId"] != "anon-1" || m["channel"] != "server" {
		t.Errorf("message %v", m)
	}
	if want := "/v1/batch Basic " + base64.StdEncoding.EncodeToString([]byte("key-relay:")); reqs[0] != want {
		t.Errorf("request = %q, want %q", reqs[0], want)
	}
}
