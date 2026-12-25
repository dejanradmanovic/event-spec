package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func ga4Dest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: analytics\nprovider: ga4\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys reach the provider's config, with "${VAR}" references resolved.
func TestGA4Config_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_GA4_API_SECRET", "secret-env")
	cfg, err := ga4Config(ga4Dest(t, `
  api_key: "${EVENT_SPEC_TEST_GA4_API_SECRET}"
  measurement_id: G-ABC123
  region: eu
  debug: true
  analytics_360: true
  identify_user_properties: false
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  proxy_url: https://proxy.example.com/ga4
`))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{
		"api_key":    cfg.APIKey == "secret-env",
		"stream":     cfg.MeasurementID == "G-ABC123" && cfg.FirebaseAppID == "",
		"region":     cfg.Region == "eu",
		"debug":      cfg.Debug && cfg.Analytics360,
		"identify":   cfg.DisableIdentifyUserProperties,
		"batching":   cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit": cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"proxy":      cfg.ProxyURL == "https://proxy.example.com/ga4" && cfg.ProxyMode == provider.ProxyReverseProxy,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	p, err := buildProvider(ga4Dest(t, "  api_key: k\n  firebase_app_id: \"1:123:android:abc\"\n"))
	if err != nil {
		t.Fatalf("minimal config: %v", err)
	}
	if md := p.Metadata(); md.Name != "ga4" || !md.Capabilities.Identify {
		t.Errorf("built %+v; identify is on by default", md)
	}
}

func TestGA4Config_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  measurement_id: G-1\n", "api_key is required"},
		{"  api_key: k\n", "measurement_id (a web data stream) or firebase_app_id"},
		{"  api_key: k\n  measurement_id: G-1\n  firebase_app_id: x\n", "not both"},
		{"  api_key: k\n  measurement_id: G-1\n  region: us\n", `region "us"`},
		{"  api_key: k\n  measurement_id: G-1\n  debug: maybe\n", "config.debug"},
		{"  api_key: k\n  measurement_id: G-1\n  identify_user_properties: sometimes\n", "config.identify_user_properties"},
		{"  api_key: k\n  measurement_id: G-1\n  batch_size: lots\n", "config.batch_size"},
		{"  api_key: \"${EVENT_SPEC_TEST_UNSET_KEY}\"\n  measurement_id: G-1\n", "config.api_key"},
		{"  api_key: k\n  measurement_id: G-1\n  proxy_url: not-a-url\n", "config.proxy_url"},
	} {
		_, err := buildProvider(ga4Dest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
