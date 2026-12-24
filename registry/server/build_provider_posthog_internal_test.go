package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/posthog"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func postHogDest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: product\nprovider: posthog\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys reach the provider's config, with "${VAR}" references resolved.
func TestPostHogConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_POSTHOG_KEY", "phc_env")
	cfg, err := postHogConfig(postHogDest(t, `
  api_key: "${EVENT_SPEC_TEST_POSTHOG_KEY}"
  host: https://eu.i.posthog.com
  api: batch
  group_type: team
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  proxy_url: https://proxy.example.com/ingest
`))
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]bool{
		"api_key":    cfg.APIKey == "phc_env",
		"host":       cfg.Host == "https://eu.i.posthog.com",
		"api":        cfg.API == posthog.APIBatch,
		"group_type": cfg.GroupType == "team",
		"batching":   cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit": cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"proxy":      cfg.ProxyURL == "https://proxy.example.com/ingest" && cfg.ProxyMode == provider.ProxyReverseProxy,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	if _, err := buildProvider(postHogDest(t, "  api_key: phc_x\n")); err != nil {
		t.Errorf("minimal config: %v", err)
	}
}

func TestPostHogConfig_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  host: https://eu.i.posthog.com\n", "api_key is required"},
		{"  api_key: phc_x\n  api: v9\n", "api: want capture_v1 or batch"},
		{"  api_key: phc_x\n  batch_size: lots\n", "config.batch_size"},
		{"  api_key: \"${EVENT_SPEC_TEST_UNSET_KEY}\"\n", "config.api_key"},
		{"  api_key: phc_x\n  proxy_url: not-a-url\n", "config.proxy_url"},
	} {
		_, err := buildProvider(postHogDest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
