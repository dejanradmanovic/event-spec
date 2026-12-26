package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

var _ registry.Catalog = (*client.Client)(nil)

func TestAReadKeyListsSourcesAndDestinations(t *testing.T) {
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
	var dests []spec.DestinationDef
	if err := json.Unmarshal(body, &dests); err != nil {
		t.Fatal(err)
	}
	if len(dests) != 2 || dests[0].Name != "amp" || dests[0].Provider != "amplitude" || dests[0].Config["api_key"] != "inline-secret" ||
		dests[1].Name != "ga4x" || dests[1].Config["measurement_id"] != "G-1" {
		t.Errorf("destinations = %+v", dests)
	}

	c := client.New(client.Config{BaseURL: ts.URL, APIKey: "viewer-tok"})
	sources, err := c.Sources(t.Context())
	if err != nil || len(sources) != 1 || sources[0].Name != "web-app" || sources[0].Language != "typescript" {
		t.Errorf("Sources = %+v, %v", sources, err)
	}
	got, err := c.Destinations(t.Context())
	if err != nil || len(got) != 2 || got[1].Config["api_key"] != "${GA4_API_KEY}" {
		t.Errorf("Destinations = %+v, %v", got, err)
	}

	for _, path := range []string{"/v1/sources", "/v1/destinations"} {
		resp := get(t, ts, path, "")
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s without a key: %d", path, resp.StatusCode)
		}
	}
}
