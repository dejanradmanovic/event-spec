package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/mixpanel"
	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func mixpanelDest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: product\nprovider: mixpanel\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys reach the provider's config, with "${VAR}" references resolved.
func TestMixpanelConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_MIXPANEL_TOKEN", "token-env")
	t.Setenv("EVENT_SPEC_TEST_MIXPANEL_SECRET", "secret-env")
	cfg, err := mixpanelConfig(mixpanelDest(t, `
  api_key: "${EVENT_SPEC_TEST_MIXPANEL_TOKEN}"
  host: https://api-eu.mixpanel.com
  api: import
  group_key: team
  service_account:
    username: importer.mp-service-account
    secret: "${EVENT_SPEC_TEST_MIXPANEL_SECRET}"
    project_id: "12345"
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  proxy_url: https://proxy.example.com/mixpanel
`))
	if err != nil {
		t.Fatal(err)
	}
	sa := cfg.ServiceAccount
	checks := map[string]bool{
		"api_key":         cfg.APIKey == "token-env",
		"host":            cfg.Host == "https://api-eu.mixpanel.com",
		"api":             cfg.API == mixpanel.APIImport,
		"group_key":       cfg.GroupKey == "team",
		"service_account": sa != nil && sa.Username == "importer.mp-service-account" && sa.Secret == "secret-env" && sa.ProjectID == "12345",
		"batching":        cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit":      cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"proxy":           cfg.ProxyURL == "https://proxy.example.com/mixpanel" && cfg.ProxyMode == provider.ProxyReverseProxy,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	cfg, err = mixpanelConfig(mixpanelDest(t, "  api_key: t\n  service_account:\n    username: u\n    secret: s\n    project_id: 678\n"))
	if err != nil || cfg.ServiceAccount.ProjectID != "678" {
		t.Errorf("an unquoted project_id: %v, %v", cfg, err)
	}
	if _, err := buildProvider(mixpanelDest(t, "  api_key: token-x\n")); err != nil {
		t.Errorf("minimal config: %v", err)
	}
}

func TestMixpanelConfig_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  host: https://api-eu.mixpanel.com\n", "api_key is required"},
		{"  api_key: t\n  host: api.mixpanel.com\n", "host: want an http or https URL"},
		{"  api_key: t\n  service_account:\n    username: u\n    secret: s\n", "the project ID is required"},
		{"  api_key: t\n  service_account:\n    user: u\n", "config.service_account.user: unknown key"},
		{"  api_key: t\n  service_account: yes\n", "config.service_account"},
		{"  api_key: t\n  batch_size: lots\n", "config.batch_size"},
		{"  api_key: t\n  api: batch\n", "api: want track or import"},
		{"  api_key: \"${EVENT_SPEC_TEST_UNSET_KEY}\"\n", "config.api_key"},
		{"  api_key: t\n  proxy_url: not-a-url\n", "config.proxy_url"},
	} {
		_, err := buildProvider(mixpanelDest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
