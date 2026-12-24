package server

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
	"gopkg.in/yaml.v3"
)

func genericDest(t *testing.T, config string) *spec.DestinationDef {
	t.Helper()
	var dest spec.DestinationDef
	if err := yaml.Unmarshal([]byte("name: collector\nprovider: generic-http\nconfig:\n"+config), &dest); err != nil {
		t.Fatal(err)
	}
	return &dest
}

// The documented keys, nested ones included, reach the provider's config, with
// "${VAR}" references resolved at every level.
func TestGenericHTTPConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_HEADER", "header-value")
	t.Setenv("EVENT_SPEC_TEST_SECRET", "client-secret")
	t.Setenv("EVENT_SPEC_TEST_REFRESH", "refresh-token")
	cfg, err := genericHTTPConfig(genericDest(t, `
  base_url: https://collector.example.com/api
  method: PUT
  single_event: true
  batch_size: 20
  flush_interval: 2s
  max_queue_size: 500
  requests_per_second: 5
  burst_size: 10
  endpoints:
    track: /v1/track/custom
    alias: https://other.example.com/merge
  headers:
    X-Token: "${EVENT_SPEC_TEST_HEADER}"
    X-Version: 2
  auth:
    type: oauth2
    token_url: https://auth.example.com/token
    grant_type: refresh_token
    client_id: relay
    client_secret: "${EVENT_SPEC_TEST_SECRET}"
    refresh_token: "${EVENT_SPEC_TEST_REFRESH}"
    scopes: [events:write, events:read]
    client_auth: post
    params:
      audience: collector
`))
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Auth
	checks := map[string]bool{
		"base_url":           cfg.BaseURL == "https://collector.example.com/api",
		"method":             cfg.Method == "PUT",
		"single_event":       cfg.SingleEvent,
		"batching":           cfg.BatchSize == 20 && cfg.MaxQueueSize == 500 && cfg.FlushInterval.String() == "2s",
		"rate limit":         cfg.RateLimitConfig.RequestsPerSecond == 5 && cfg.RateLimitConfig.BurstSize == 10,
		"endpoints":          cfg.Endpoints.Track == "/v1/track/custom" && cfg.Endpoints.Alias == "https://other.example.com/merge" && cfg.Endpoints.Page == "",
		"headers":            cfg.Headers["X-Token"] == "header-value" && cfg.Headers["X-Version"] == "2",
		"auth secrets":       a != nil && a.ClientSecret == "client-secret" && a.RefreshToken == "refresh-token",
		"auth settings":      a != nil && a.TokenURL == "https://auth.example.com/token" && a.GrantType == "refresh_token" && a.ClientID == "relay" && a.ClientAuth == "post",
		"auth scopes":        a != nil && strings.Join(a.Scopes, " ") == "events:write events:read",
		"auth params":        a != nil && a.Params["audience"] == "collector",
		"rotation is logged": a != nil && a.OnRefreshToken != nil,
	}
	for name, ok := range checks {
		if !ok {
			t.Errorf("%s not mapped: %v", name, cfg)
		}
	}
	if _, err := buildProvider(genericDest(t, "  base_url: https://collector.example.com\n")); err != nil {
		t.Errorf("minimal config: %v", err)
	}
}

func TestGenericHTTPConfig_Invalid(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{"  method: POST\n", "base_url is required"},
		{"  base_url: https://c.example.com\n  endpoints: /track\n", "config.endpoints: want a map"},
		{"  base_url: https://c.example.com\n  endpoints:\n    trak: /t\n", "config.endpoints.trak: unknown key"},
		{"  base_url: https://c.example.com\n  headers:\n    X-A: [1]\n", "config.headers.X-A: want a string"},
		{"  base_url: https://c.example.com\n  single_event: maybe\n", "config.single_event: want true or false"},
		{"  base_url: https://c.example.com\n  auth:\n    token_url: https://a.example.com\n", `config.auth.type: want oauth2`},
		{"  base_url: https://c.example.com\n  auth:\n    type: oauth2\n    tokenurl: x\n", "config.auth.tokenurl: unknown key"},
		{"  base_url: https://c.example.com\n  auth:\n    type: oauth2\n    client_id: x\n    client_secret: \"${EVENT_SPEC_TEST_UNSET_SECRET}\"\n", "config.auth.client_secret"},
		{"  base_url: https://c.example.com\n  auth:\n    type: oauth2\n    token_url: https://a.example.com/token\n", "client_id is required"},
	} {
		_, err := buildProvider(genericDest(t, tc.config))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config %q: err = %v, want %q", tc.config, err, tc.want)
		}
	}
}
