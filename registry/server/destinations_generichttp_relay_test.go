package server_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

// The relay delivers to a generic-http destination, fetching an OAuth 2.0 token with
// the secret from its environment, and refreshing it when the collector rejects it.
func TestRelay_GenericHTTPDestination(t *testing.T) {
	var mu sync.Mutex
	var events []map[string]any
	var auths []string
	var tokenForms []string
	issued := 0
	reject := 1 // the first request is answered 401
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/oauth/token":
			_ = r.ParseForm()
			tokenForms = append(tokenForms, r.PostForm.Encode())
			issued++
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("tok-%d", issued), "expires_in": 3600})
		case "/api/v1/events":
			auths = append(auths, r.Header.Get("Authorization")+" "+r.Header.Get("X-Tenant"))
			if reject > 0 {
				reject--
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body map[string]any
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			events = append(events, body)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(collector.Close)
	t.Setenv("EVENT_SPEC_TEST_CLIENT_SECRET", "s3cret")
	t.Setenv("EVENT_SPEC_TEST_TENANT", "acme")

	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte(`
name: collector
provider: generic-http
config:
  base_url: `+collector.URL+`/api
  endpoints:
    track: /v1/events
  headers:
    X-Tenant: "${EVENT_SPEC_TEST_TENANT}"
  auth:
    type: oauth2
    token_url: `+collector.URL+`/oauth/token
    client_id: relay
    client_secret: "${EVENT_SPEC_TEST_CLIENT_SECRET}"
    scopes: events:write
`), &dest); err != nil {
		t.Fatal(err)
	}

	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.dests = map[string]*spec.DestinationDef{"collector": &dest}
	st.sources["web-app"].Destinations = []string{"collector"}
	trackAndFlush(t, ts, st.events[0].EventName)

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("collector received %d batches, want 1", len(events))
	}
	batch, _ := events[0]["batch"].([]any)
	if len(batch) != 1 || batch[0].(map[string]any)["event_name"] != st.events[0].EventName {
		t.Errorf("batch = %v", events[0])
	}
	if want := "Bearer tok-1 acme Bearer tok-2 acme"; strings.Join(auths, " ") != want {
		t.Errorf("requests = %v, want %s", auths, want)
	}
	if len(tokenForms) != 2 || tokenForms[0] != "grant_type=client_credentials&scope=events%3Awrite" {
		t.Errorf("token requests = %v", tokenForms)
	}
}
