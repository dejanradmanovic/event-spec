package spec_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

// A generic-http destination's nested config (endpoints, headers, auth) loads as
// nested maps and validates.
func TestGenericHTTPDestinationValidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "collector.yaml")
	if err := os.WriteFile(path, []byte(`name: collector
provider: generic-http
config:
  base_url: https://collector.internal/api
  endpoints:
    track: /v1/track/custom
  headers:
    X-Tenant: acme
  auth:
    type: oauth2
    token_url: https://auth.internal/token
    client_id: relay
    client_secret: "${COLLECTOR_CLIENT_SECRET}"
    scopes: [events:write]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	def, err := spec.LoadDestinationDef(path)
	if err != nil {
		t.Fatal(err)
	}
	if errs := spec.ValidateDestinationDef(def); len(errs) != 0 {
		t.Errorf("validation errors: %v", errs)
	}
	auth, ok := def.Config["auth"].(map[string]any)
	if !ok || auth["token_url"] != "https://auth.internal/token" {
		t.Errorf("auth = %#v", def.Config["auth"])
	}
}
