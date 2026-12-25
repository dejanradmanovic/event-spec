package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
)

// amplitudeSink is an Amplitude endpoint that counts the batches it receives.
func amplitudeSink(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	t.Cleanup(ts.Close)
	return ts, &n
}

// relayWithTwoDestinations serves source web-app with destinations amp-a and amp-b, each an
// Amplitude destination posting to its own sink.
func relayWithTwoDestinations(t *testing.T, hooksEnabled bool) (*httptest.Server, *spec.EventDef, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	ts, st := newTestSrvWithConfig(t, server.Config{HooksDisabled: !hooksEnabled})
	a, aCount := amplitudeSink(t)
	b, bCount := amplitudeSink(t)
	st.dests = map[string]*spec.DestinationDef{
		"amp-a": {Name: "amp-a", Provider: "amplitude", Config: map[string]any{"api_key": "k", "proxy_url": a.URL}},
		"amp-b": {Name: "amp-b", Provider: "amplitude", Config: map[string]any{"api_key": "k", "proxy_url": b.URL}},
	}
	st.sources["web-app"].Destinations = []string{"amp-a", "amp-b"}
	return ts, &st.events[0], aCount, bCount
}

func trackAndFlush(t *testing.T, ts *httptest.Server, eventName string) {
	t.Helper()
	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{"source": "web-app", "event_name": eventName})
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("track: want 202, got %d", resp.StatusCode)
	}
	resp = postJSON(t, ts, "/v1/flush", "viewer-tok", map[string]any{"source": "web-app"})
	resp.Body.Close()
}

func TestRelay_EventDestinationsNarrowTheSourceDestinations(t *testing.T) {
	for _, hooks := range []bool{true, false} {
		ts, ev, aCount, bCount := relayWithTwoDestinations(t, hooks)
		// amp-c isn't one of the source's destinations, so it's skipped.
		ev.Destinations = []string{"amp-b", "amp-c"}
		trackAndFlush(t, ts, ev.EventName)
		if aCount.Load() != 0 || bCount.Load() != 1 {
			t.Errorf("hooks enabled %v: batches amp-a=%d amp-b=%d, want 0 1", hooks, aCount.Load(), bCount.Load())
		}
	}
}

func TestRelay_NoEventDestinationsSendsToAllSourceDestinations(t *testing.T) {
	ts, ev, aCount, bCount := relayWithTwoDestinations(t, true)
	trackAndFlush(t, ts, ev.EventName)
	trackAndFlush(t, ts, "Matches No Spec")
	if aCount.Load() != 2 || bCount.Load() != 2 {
		t.Errorf("batches amp-a=%d amp-b=%d, want 2 2", aCount.Load(), bCount.Load())
	}
}

func TestRelay_ContextPropertiesAreRequired(t *testing.T) {
	ts, st := newTestSrvWithConfig(t, server.Config{})
	st.events[0].Properties = nil
	st.events[0].ContextProperties = []string{"session_id"}
	track := func(attrs map[string]any) int {
		resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
			"source": "web-app", "event_name": st.events[0].EventName,
			"context": map[string]any{"user_id": "u1", "attributes": attrs},
		})
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := track(map[string]any{"locale": "en"}); got != http.StatusBadRequest {
		t.Errorf("without session_id: want 400, got %d", got)
	}
	if got := track(map[string]any{"session_id": "s1"}); got != http.StatusAccepted {
		t.Errorf("with session_id: want 202, got %d", got)
	}
}

func TestRelay_PropertyPriorityResolvesCollisions(t *testing.T) {
	var body []byte
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	t.Cleanup(sink.Close)
	ts, st := newTestSrvWithConfig(t, server.Config{HooksDisabled: true})
	st.dests = map[string]*spec.DestinationDef{
		"amp": {Name: "amp", Provider: "amplitude", Config: map[string]any{"api_key": "k", "proxy_url": sink.URL}},
	}
	st.sources["web-app"].Destinations = []string{"amp"}
	st.events[0].PropertyPriority = spec.PriorityContextWins

	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
		"source": "web-app", "event_name": st.events[0].EventName,
		"properties": map[string]any{"plan": "event"},
		"context":    map[string]any{"user_id": "u1", "attributes": map[string]any{"plan": "context"}},
	})
	resp.Body.Close()
	resp = postJSON(t, ts, "/v1/flush", "viewer-tok", map[string]any{"source": "web-app"})
	resp.Body.Close()

	var batch struct {
		Events []struct {
			EventProperties map[string]any `json:"event_properties"`
		} `json:"events"`
	}
	if err := json.Unmarshal(body, &batch); err != nil || len(batch.Events) != 1 {
		t.Fatalf("batch %s: %v", body, err)
	}
	if got := batch.Events[0].EventProperties["plan"]; got != "context" {
		t.Errorf("plan = %v, want the context's value under context_wins", got)
	}
}

func TestRelay_ProviderOverridesRenamePerDestination(t *testing.T) {
	var mu sync.Mutex
	bodies := map[string][]byte{}
	sink := func(name string) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies[name] = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":200}`))
		}))
		t.Cleanup(s.Close)
		return s
	}
	a, b := sink("amp-a"), sink("amp-b")
	ts, st := newTestSrvWithConfig(t, server.Config{HooksDisabled: true})
	st.dests = map[string]*spec.DestinationDef{
		"amp-a": {Name: "amp-a", Provider: "amplitude", Config: map[string]any{"api_key": "k", "proxy_url": a.URL}},
		"amp-b": {Name: "amp-b", Provider: "amplitude", Config: map[string]any{"api_key": "k", "proxy_url": b.URL}},
	}
	st.sources["web-app"].Destinations = []string{"amp-a", "amp-b"}
	// amp-a by its destination name, amp-b by its provider type.
	st.events[0].ProviderOverrides = map[string]spec.ProviderOverride{
		"amp-a":     {EventName: "view_item", PropertyMap: map[string]string{"sku": "item_id"}},
		"amplitude": {PropertyMap: map[string]string{"sku": "product"}},
	}

	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
		"source": "web-app", "event_name": st.events[0].EventName,
		"properties": map[string]any{"sku": "s1"},
		"context":    map[string]any{"user_id": "u1"},
	})
	resp.Body.Close()
	resp = postJSON(t, ts, "/v1/flush", "viewer-tok", map[string]any{"source": "web-app"})
	resp.Body.Close()

	want := map[string]struct{ event, prop string }{
		"amp-a": {"view_item", "item_id"},
		"amp-b": {st.events[0].EventName, "product"},
	}
	mu.Lock()
	defer mu.Unlock()
	for name, w := range want {
		var batch struct {
			Events []struct {
				EventType       string         `json:"event_type"`
				EventProperties map[string]any `json:"event_properties"`
			} `json:"events"`
		}
		if err := json.Unmarshal(bodies[name], &batch); err != nil || len(batch.Events) != 1 {
			t.Fatalf("%s batch %s: %v", name, bodies[name], err)
		}
		got := batch.Events[0]
		if got.EventType != w.event || got.EventProperties[w.prop] != "s1" || got.EventProperties["sku"] != nil {
			t.Errorf("%s got %q %v, want %q with %s", name, got.EventType, got.EventProperties, w.event, w.prop)
		}
	}
}
