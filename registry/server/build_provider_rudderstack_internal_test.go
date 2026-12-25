package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func rudderstackDest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: warehouse\nprovider: rudderstack\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys reach the provider's config, with "${VAR}" references resolved.
func TestRudderStackConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_RUDDERSTACK_WRITE_KEY", "key-env")
	cfg, err := rudderstackConfig(rudderstackDest(t, `
  api_key: "${EVENT_SPEC_TEST_RUDDERSTACK_WRITE_KEY}"
  data_plane_url: https://example.dataplane.rudderstack.com
  channel: web
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  proxy_url: https://proxy.example.com/rudderstack
`))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{
		"api_key":    cfg.APIKey == "key-env",
		"data plane": cfg.DataPlaneURL == "https://example.dataplane.rudderstack.com",
		"channel":    cfg.Channel == "web",
		"batching":   cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit": cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"proxy":      cfg.ProxyURL == "https://proxy.example.com/rudderstack" && cfg.ProxyMode == provider.ProxyReverseProxy,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	p, err := buildProvider(rudderstackDest(t, "  api_key: key-x\n  data_plane_url: https://example.dataplane.rudderstack.com\n"))
	if err != nil {
		t.Fatalf("minimal config: %v", err)
	}
	if p.Metadata().Name != "rudderstack" {
		t.Errorf("built %q", p.Metadata().Name)
	}
}

func TestRudderStackConfig_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  data_plane_url: https://rs.example\n", "api_key is required"},
		{"  api_key: k\n", "data plane URL is required"},
		{"  api_key: k\n  data_plane_url: rs.example\n", "data plane URL: want an http or https URL"},
		{"  api_key: k\n  batch_size: lots\n", "config.batch_size"},
		{"  api_key: k\n  flush_interval: soon\n", "config.flush_interval"},
		{"  api_key: \"${EVENT_SPEC_TEST_UNSET_KEY}\"\n", "config.api_key"},
		{"  api_key: k\n  proxy_url: not-a-url\n", "config.proxy_url"},
	} {
		_, err := buildProvider(rudderstackDest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
