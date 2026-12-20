package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
)

// Specs published while the server runs must reach the validation and sampling hooks on the
// very next relayed event. Each test relays one event first, so the hooks' event cache is
// already filled when the spec is published.

// relay sends a track call for eventName from the web-app source and returns the status code.
func relay(t *testing.T, ts *httptest.Server, eventName string, props map[string]any) int {
	t.Helper()
	resp := postJSON(t, ts, "/v1/track", "viewer-tok", map[string]any{
		"source":     "web-app",
		"event_name": eventName,
		"properties": props,
	})
	resp.Body.Close()
	return resp.StatusCode
}

func TestServer_PublishViaAPI_NewVersionEnforcedWithoutRestart(t *testing.T) {
	ts, _ := newTestSrvWithConfig(t, server.Config{})
	track := func(props map[string]any) int {
		return relay(t, ts, "Product Viewed", props)
	}

	if got := track(map[string]any{}); got != http.StatusAccepted {
		t.Fatalf("before publish: want 202, got %d", got)
	}

	resp := postJSON(t, ts, "/v1/events", "publish-tok", spec.EventDef{
		Namespace: "ecommerce",
		Name:      "product_viewed",
		Version:   "1-1-0",
		Status:    spec.StatusActive,
		EventName: "Product Viewed",
		Type:      spec.TypeTrack,
		Properties: map[string]spec.PropertyDef{
			"qty": {Type: spec.PropertyTypeInteger, Required: true},
		},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("publish: want 201, got %d", resp.StatusCode)
	}

	if got := track(map[string]any{}); got != http.StatusBadRequest {
		t.Errorf("missing required qty: want 400, got %d", got)
	}
	if got := track(map[string]any{"qty": "2"}); got != http.StatusBadRequest {
		t.Errorf("qty as string: want 400, got %d", got)
	}
	if got := track(map[string]any{"qty": 2}); got != http.StatusAccepted {
		t.Errorf("valid qty: want 202, got %d", got)
	}
}

func TestServer_PublishViaAPI_DeletedStatusTakesEffectWithoutRestart(t *testing.T) {
	ts, _ := newTestSrvWithConfig(t, server.Config{})
	track := func() int {
		return relay(t, ts, "Order Completed", nil)
	}

	if got := track(); got != http.StatusAccepted {
		t.Fatalf("before publish: want 202, got %d", got)
	}

	resp := postJSON(t, ts, "/v1/events", "publish-tok", spec.EventDef{
		Namespace: "ecommerce",
		Name:      "order_completed",
		Version:   "2-0-1",
		Status:    spec.StatusDeleted,
		EventName: "Order Completed",
		Type:      spec.TypeTrack,
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("publish: want 201, got %d", resp.StatusCode)
	}

	if got := track(); got != http.StatusBadRequest {
		t.Errorf("deleted event: want 400, got %d", got)
	}
}

func TestServer_PublishViaUI_NewEventEnforcedWithoutRestart(t *testing.T) {
	ts, _ := newTestSrvWithConfig(t, server.Config{})
	track := func(props map[string]any) int {
		return relay(t, ts, "Cart Viewed", props)
	}

	// Unknown events pass through; this also fills the cache.
	if got := track(map[string]any{}); got != http.StatusAccepted {
		t.Fatalf("before publish: want 202, got %d", got)
	}

	form := url.Values{"spec_yaml": {`$schema: "https://event-spec.io/schemas/event/v1"
namespace: ecommerce
name: cart_viewed
event_name: "Cart Viewed"
version: "1-0-0"
status: active
type: track
properties:
  cart_id:
    type: string
    required: true
`}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/ui/events/new",
		strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "_esui", Value: "publish-tok"})
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/ui/events/ecommerce/cart_viewed" {
		t.Fatalf("UI publish: want 302 to the event page, got %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	if got := track(map[string]any{}); got != http.StatusBadRequest {
		t.Errorf("missing required cart_id: want 400, got %d", got)
	}
	if got := track(map[string]any{"cart_id": "c-1"}); got != http.StatusAccepted {
		t.Errorf("valid cart_id: want 202, got %d", got)
	}
}

// A publish that commits while the cache is being loaded must not leave the pre-publish list
// cached: the next lookup has to see the new definition.
func TestServer_PublishDuringCacheLoad_NotCachedStale(t *testing.T) {
	st := newTestStore(t)
	srv := server.New(st, server.Config{})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	track := func() int {
		return relay(t, ts, "Product Viewed", map[string]any{})
	}

	st.afterListEvents = func() {
		err := srv.PublishEvent(context.Background(), spec.EventDef{
			Namespace: "ecommerce",
			Name:      "product_viewed",
			Version:   "1-1-0",
			Status:    spec.StatusActive,
			EventName: "Product Viewed",
			Type:      spec.TypeTrack,
			Properties: map[string]spec.PropertyDef{
				"qty": {Type: spec.PropertyTypeInteger, Required: true},
			},
		})
		if err != nil {
			t.Errorf("publish: %v", err)
		}
	}

	// This lookup loads the list from before the publish, so it still passes.
	if got := track(); got != http.StatusAccepted {
		t.Fatalf("lookup overlapping the publish: want 202, got %d", got)
	}
	if got := track(); got != http.StatusBadRequest {
		t.Errorf("next lookup: want 400 from the new version, got %d", got)
	}
}
