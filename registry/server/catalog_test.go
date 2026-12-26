package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

var _ registry.Catalog = (*client.Client)(nil)

func TestAReadKeyListsSourcesAndDestinationsWithoutSecrets(t *testing.T) {
	ts, st := newTestSrv(t)
	st.dests = map[string]*spec.DestinationDef{
		"amp":  {Name: "amp", Provider: "amplitude", Config: map[string]any{"api_key": "inline-secret"}},
		"ga4x": {Name: "ga4x", Provider: "ga4", Config: map[string]any{"api_key": "${GA4_API_KEY}", "measurement_id": "G-1"}},
	}

	resp := get(t, ts, "/v1/destinations", "viewer-tok")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/destinations: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(string(body), "inline-secret") || strings.Contains(string(body), "config") {
		t.Errorf("a read key sees destination config: %s", body)
	}
	var dests []spec.DestinationDef
	if err := json.Unmarshal(body, &dests); err != nil {
		t.Fatal(err)
	}
	if len(dests) != 2 || dests[0].Name != "amp" || dests[0].Provider != "amplitude" || dests[1].Name != "ga4x" {
		t.Errorf("destinations = %+v", dests)
	}

	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	sources, err := c.Sources(t.Context())
	if err != nil || len(sources) != 1 || sources[0].Name != "web-app" || sources[0].Language != "typescript" {
		t.Errorf("Sources = %+v, %v", sources, err)
	}
	got, err := c.Destinations(t.Context())
	if err != nil || len(got) != 2 || got[0].Config != nil {
		t.Errorf("Destinations = %+v, %v", got, err)
	}

	for _, path := range []string{"/v1/sources", "/v1/destinations"} {
		resp := get(t, ts, path, "")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a key: %d", path, resp.StatusCode)
		}
	}
	// The admin list keeps the config.
	resp = get(t, ts, "/v1/admin/destinations", "admin-tok")
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "inline-secret") {
		t.Errorf("admin destinations lost the config: %s", body)
	}
}
