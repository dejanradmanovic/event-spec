package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

func TestCheckDestination(t *testing.T) {
	tests := []struct {
		name    string
		dest    spec.DestinationDef
		wantErr string // "" for a config that is accepted
	}{
		{"ga4 web stream", spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
			"api_key": "s", "measurement_id": "G-X",
		}}, ""},
		{"ga4 without a stream", spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
			"api_key": "s",
		}}, "measurement_id (a web data stream) or firebase_app_id"},
		{"ga4 with both streams", spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
			"api_key": "s", "measurement_id": "G-X", "firebase_app_id": "1:2:android:3",
		}}, "not both"},
		{"ga4 unknown region", spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
			"api_key": "s", "measurement_id": "G-X", "region": "us",
		}}, `region "us"`},
		{"wrong type", spec.DestinationDef{Name: "seg", Provider: "segment", Config: map[string]any{
			"api_key": "k", "batch_size": "many",
		}}, "config.batch_size: want a whole number"},
		{"rudderstack without a data plane", spec.DestinationDef{Name: "rs", Provider: "rudderstack", Config: map[string]any{
			"api_key": "k",
		}}, "data plane URL is required"},
		// The variables are not set here: a destination may be sent from SDKs that read
		// them in their own environment.
		{"unset variables count as set", spec.DestinationDef{Name: "rs", Provider: "rudderstack", Config: map[string]any{
			"api_key": "${ES_TEST_UNSET_KEY}", "data_plane_url": "${ES_TEST_UNSET_URL}",
			"batch_size": "${ES_TEST_UNSET_N}", "flush_interval": "${ES_TEST_UNSET_D}",
		}}, ""},
		{"unset variable for a setting with fixed values", spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
			"api_key": "${ES_TEST_UNSET_KEY}", "measurement_id": "${ES_TEST_UNSET_ID}", "region": "${ES_TEST_UNSET_REGION}",
			"debug": "${ES_TEST_UNSET_DEBUG}",
		}}, ""},
		{"nested variables", spec.DestinationDef{Name: "h", Provider: "generic-http", Config: map[string]any{
			"base_url": "${ES_TEST_UNSET_URL}",
			"headers":  map[string]any{"X-Key": "${ES_TEST_UNSET_KEY}"},
		}}, ""},
		{"a type the server doesn't build", spec.DestinationDef{Name: "c", Provider: "custom"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDestination(tt.dest)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("checkDestination: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("checkDestination error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestCheckDestinationLeavesTheConfigAlone(t *testing.T) {
	dest := spec.DestinationDef{Name: "ga4", Provider: "ga4", Config: map[string]any{
		"api_key": "${ES_TEST_UNSET_KEY}", "measurement_id": "G-X",
	}}
	if err := checkDestination(dest); err != nil {
		t.Fatal(err)
	}
	if got := dest.Config["api_key"]; got != "${ES_TEST_UNSET_KEY}" {
		t.Errorf("api_key = %#v, want the reference unchanged", got)
	}
}
