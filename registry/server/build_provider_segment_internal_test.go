package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func segmentDest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: warehouse\nprovider: segment\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys reach the provider's config, with "${VAR}" references resolved.
func TestSegmentConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_SEGMENT_WRITE_KEY", "key-env")
	cfg, err := segmentConfig(segmentDest(t, `
  api_key: "${EVENT_SPEC_TEST_SEGMENT_WRITE_KEY}"
  host: https://events.eu1.segmentapis.com
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  proxy_url: https://proxy.example.com/segment
`))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{
		"api_key":    cfg.APIKey == "key-env",
		"host":       cfg.Host == "https://events.eu1.segmentapis.com",
		"batching":   cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit": cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"proxy":      cfg.ProxyURL == "https://proxy.example.com/segment" && cfg.ProxyMode == provider.ProxyReverseProxy,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	p, err := buildProvider(segmentDest(t, "  api_key: key-x\n"))
	if err != nil {
		t.Fatalf("minimal config: %v", err)
	}
	if p.Metadata().Name != "segment" {
		t.Errorf("built %q", p.Metadata().Name)
	}
}

func TestSegmentConfig_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  host: https://api.segment.io\n", "api_key is required"},
		{"  api_key: k\n  host: api.segment.io\n", "host: want an http or https URL"},
		{"  api_key: k\n  batch_size: lots\n", "config.batch_size"},
		{"  api_key: k\n  flush_interval: soon\n", "config.flush_interval"},
		{"  api_key: \"${EVENT_SPEC_TEST_UNSET_KEY}\"\n", "config.api_key"},
		{"  api_key: k\n  proxy_url: not-a-url\n", "config.proxy_url"},
	} {
		_, err := buildProvider(segmentDest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
