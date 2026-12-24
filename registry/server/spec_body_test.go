package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
)

// Spec bodies (events, sources, destinations) use the spec's own key names in JSON as in
// YAML. Unknown keys are rejected so a body never gets stored with fields silently missing.

// postRaw sends body with the given Content-Type and returns the status code and error message.
func postRaw(t *testing.T, ts *httptest.Server, method, path, token, contentType, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &e)
	return resp.StatusCode, e.Error
}

const snakeCaseEventJSON = `{
  "$schema": "https://event-spec.io/schemas/event/v1",
  "namespace": "ecommerce",
  "name": "cart_viewed",
  "display_name": "Cart Viewed",
  "version": "1-0-0",
  "status": "active",
  "type": "track",
  "event_name": "Cart Viewed",
  "context_properties": ["locale"],
  "properties": {
    "qty": {"type": "integer", "required": true}
  },
  "provider_overrides": {
    "amplitude": {"event_name": "cart_viewed", "property_map": {"qty": "quantity"}}
  },
  "hooks": {"sampling": {"strategy": "random", "rate": 0.5}, "validation": {"mode": "warn"}},
  "property_priority": "event_wins"
}`

func TestPublishEvent_SnakeCaseJSON_StoresEveryField(t *testing.T) {
	ts, st := newTestSrv(t)
	code, msg := postRaw(t, ts, http.MethodPost, "/v1/events", "publish-tok", "application/json", snakeCaseEventJSON)
	if code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", code, msg)
	}
	assertCartViewedStored(t, st.published)
}

func TestPublishEvent_YAMLBody_StoresEveryField(t *testing.T) {
	ts, st := newTestSrv(t)
	body := `$schema: "https://event-spec.io/schemas/event/v1"
namespace: ecommerce
name: cart_viewed
display_name: Cart Viewed
version: "1-0-0"
status: active
type: track
event_name: Cart Viewed
context_properties: [locale]
properties:
  qty:
    type: integer
    required: true
provider_overrides:
  amplitude:
    event_name: cart_viewed
    property_map:
      qty: quantity
hooks:
  sampling:
    strategy: random
    rate: 0.5
  validation:
    mode: warn
property_priority: event_wins
`
	code, msg := postRaw(t, ts, http.MethodPost, "/v1/events", "publish-tok", "application/yaml", body)
	if code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", code, msg)
	}
	assertCartViewedStored(t, st.published)
}

func assertCartViewedStored(t *testing.T, got spec.EventDef) {
	t.Helper()
	checks := []struct {
		field string
		ok    bool
	}{
		{"$schema", got.Schema == "https://event-spec.io/schemas/event/v1"},
		{"display_name", got.DisplayName == "Cart Viewed"},
		{"event_name", got.EventName == "Cart Viewed"},
		{"context_properties", len(got.ContextProperties) == 1 && got.ContextProperties[0] == "locale"},
		{"properties.qty", got.Properties["qty"].Type == spec.PropertyTypeInteger && got.Properties["qty"].Required},
		{"provider_overrides.amplitude.event_name", got.ProviderOverrides["amplitude"].EventName == "cart_viewed"},
		{"provider_overrides.amplitude.property_map", got.ProviderOverrides["amplitude"].PropertyMap["qty"] == "quantity"},
		{"hooks.sampling", got.SamplingPolicy() != nil && got.SamplingPolicy().Strategy == spec.SamplingRandom && got.SamplingPolicy().Rate == 0.5},
		{"hooks.validation", got.ValidationPolicy() == spec.ValidationWarn},
		{"property_priority", got.PropertyPriority == spec.PriorityEventWins},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s not stored: %+v", c.field, got)
		}
	}
}

func TestPublishEvent_UnknownKey_Rejected(t *testing.T) {
	tests := []struct {
		name, contentType, body, wantInError string
	}{
		{
			name:        "Go field name in JSON",
			contentType: "application/json",
			body:        `{"namespace":"ecommerce","name":"cart_viewed","version":"1-0-0","status":"active","type":"track","EventName":"Cart Viewed"}`,
			wantInError: "EventName",
		},
		{
			name:        "misspelled key in JSON",
			contentType: "application/json",
			body:        `{"namespace":"ecommerce","name":"cart_viewed","version":"1-0-0","status":"active","type":"track","event_name":"Cart Viewed","propertes":{}}`,
			wantInError: "propertes",
		},
		{
			name:        "misspelled key in YAML",
			contentType: "application/yaml",
			body:        "namespace: ecommerce\nname: cart_viewed\nversion: \"1-0-0\"\nstatus: active\ntype: track\nevent_name: Cart Viewed\neventname: x\n",
			wantInError: "eventname",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestSrv(t)
			code, msg := postRaw(t, ts, http.MethodPost, "/v1/events", "publish-tok", tt.contentType, tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d", code)
			}
			if !strings.Contains(msg, tt.wantInError) {
				t.Errorf("error %q does not name %q", msg, tt.wantInError)
			}
			if st.publishCalled {
				t.Error("spec was stored despite the 400")
			}
		})
	}
}

func TestPublishEvent_InvalidSpec_Rejected(t *testing.T) {
	tests := []struct {
		name, body, wantInError string
	}{
		{
			name:        "empty event_name",
			body:        `{"namespace":"ecommerce","name":"cart_viewed","version":"1-0-0","status":"active","type":"track"}`,
			wantInError: "event_name: required",
		},
		{
			name:        "bad version",
			body:        `{"namespace":"ecommerce","name":"cart_viewed","version":"v1","status":"active","type":"track","event_name":"Cart Viewed"}`,
			wantInError: "version",
		},
		{
			name:        "trailing data",
			body:        `{"namespace":"ecommerce","name":"cart_viewed","version":"1-0-0","status":"active","type":"track","event_name":"Cart Viewed"} {}`,
			wantInError: "unexpected data",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestSrv(t)
			code, msg := postRaw(t, ts, http.MethodPost, "/v1/events", "publish-tok", "application/json", tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d", code)
			}
			if !strings.Contains(msg, tt.wantInError) {
				t.Errorf("error %q does not mention %q", msg, tt.wantInError)
			}
			if st.publishCalled {
				t.Error("spec was stored despite the 400")
			}
		})
	}
}

func TestGetEvents_UsesSpecKeyNames(t *testing.T) {
	ts, _ := newTestSrv(t)
	resp := get(t, ts, "/v1/events/ecommerce/product_viewed", "viewer-tok")
	defer resp.Body.Close()
	var raw map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if raw["event_name"] != "Product Viewed" {
		t.Errorf("want event_name key, got %v", raw)
	}
	for _, goName := range []string{"EventName", "Namespace", "SourcePath"} {
		if _, ok := raw[goName]; ok {
			t.Errorf("response still has Go field name %q", goName)
		}
	}
}

func TestPublishEvent_WebhookPayloadUsesSpecKeyNames(t *testing.T) {
	received := make(chan []byte, 1)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		received <- body
	}))
	defer hook.Close()

	st := newTestStore(t)
	st.webhooks = []string{hook.URL}
	ts := httptest.NewServer(server.New(st, server.Config{}))
	defer ts.Close()

	code, msg := postRaw(t, ts, http.MethodPost, "/v1/events", "publish-tok", "application/json", snakeCaseEventJSON)
	if code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", code, msg)
	}
	select {
	case body := <-received:
		var payload struct {
			Event map[string]any `json:"event"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Event["event_name"] != "Cart Viewed" || payload.Event["display_name"] != "Cart Viewed" {
			t.Errorf("webhook event lacks snake_case keys: %v", payload.Event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("webhook not called")
	}
}

func TestCreateSource_SnakeCaseJSON_StoresEveryField(t *testing.T) {
	ts, st := newTestSrv(t)
	body := `{
  "name": "ios-app",
  "platform": "ios",
  "language": "swift",
  "mode": "runtime",
  "runtime_endpoint": "https://events.internal",
  "events": ["ecommerce/**"],
  "output": {"path": "Sources/App/Analytics"},
  "version_pinning": {"ecommerce/product_viewed": "1-0-0"},
  "client_validation": true
}`
	code, msg := postRaw(t, ts, http.MethodPost, "/v1/admin/sources", "admin-tok", "application/json", body)
	if code != http.StatusCreated {
		t.Fatalf("want 201, got %d: %s", code, msg)
	}
	got := st.sources["ios-app"]
	if got == nil {
		t.Fatal("source not stored")
	}
	if got.RuntimeEndpoint != "https://events.internal" || got.VersionPinning["ecommerce/product_viewed"] != "1-0-0" ||
		!got.ClientValidation || got.Output.Path != "Sources/App/Analytics" {
		t.Errorf("snake_case fields not stored: %+v", got)
	}
}

func TestSourceAndDestination_UnknownKey_Rejected(t *testing.T) {
	tests := []struct {
		name, method, path, body, wantInError string
	}{
		{"create source", http.MethodPost, "/v1/admin/sources", `{"name":"ios-app","language":"swift","RuntimeEndpoint":"x"}`, "RuntimeEndpoint"},
		{"update source", http.MethodPut, "/v1/admin/sources/web-app", `{"language":"typescript","clientValidation":true}`, "clientValidation"},
		{"create destination", http.MethodPost, "/v1/admin/destinations", `{"name":"amp","provider":"amplitude","settings":{}}`, "settings"},
		{"update destination", http.MethodPut, "/v1/admin/destinations/amp", `{"provider":"amplitude","api_key":"x"}`, "api_key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, _ := newTestSrv(t)
			code, msg := postRaw(t, ts, tt.method, tt.path, "admin-tok", "application/json", tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("want 400, got %d", code)
			}
			if !strings.Contains(msg, tt.wantInError) {
				t.Errorf("error %q does not name %q", msg, tt.wantInError)
			}
		})
	}
}
