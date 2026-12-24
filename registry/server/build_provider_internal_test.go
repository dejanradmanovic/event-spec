package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/spec"
)

// A destination's api_key written as "${VAR}" is read from the server's
// environment, as the destination reference documents.
func TestBuildProvider_APIKeyReference(t *testing.T) {
	dest := &spec.DestinationDef{
		Name:     "amplitude",
		Provider: "amplitude",
		Config:   map[string]any{"api_key": "${EVENT_SPEC_TEST_AMPLITUDE_KEY}"},
	}

	if _, err := buildProvider(dest); err == nil {
		t.Fatal("want an error while the variable is unset")
	}

	t.Setenv("EVENT_SPEC_TEST_AMPLITUDE_KEY", "key-from-env")
	if _, err := buildProvider(dest); err != nil {
		t.Fatalf("buildProvider: %v", err)
	}
}

func amplitudeDest(config map[string]any) *spec.DestinationDef {
	return &spec.DestinationDef{Name: "amp", Provider: "amplitude", Config: config}
}

// The documented config keys reach the provider's config.
func TestAmplitudeConfig_DocumentedKeys(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_BATCH", "50")
	cfg, err := amplitudeConfig(amplitudeDest(map[string]any{
		"api_key":        "key",
		"batch_size":     "${EVENT_SPEC_TEST_BATCH}",
		"flush_interval": "5s",
		"max_queue_size": 10000,
		"proxy_url":      "https://analytics.example.com/amp",
	}))
	if err != nil {
		t.Fatalf("amplitudeConfig: %v", err)
	}
	pc := cfg.ProviderConfig
	if pc.APIKey != "key" || pc.BatchSize != 50 || pc.FlushInterval != 5*time.Second || pc.MaxQueueSize != 10000 {
		t.Errorf("got api_key=%q batch_size=%d flush_interval=%s max_queue_size=%d",
			pc.APIKey, pc.BatchSize, pc.FlushInterval, pc.MaxQueueSize)
	}
	if pc.ProxyURL != "https://analytics.example.com/amp" || pc.ProxyMode != provider.ProxyReverseProxy {
		t.Errorf("got proxy_url=%q proxy_mode=%q", pc.ProxyURL, pc.ProxyMode)
	}
}

func TestAmplitudeConfig_UnsetKeysKeepDefaults(t *testing.T) {
	cfg, err := amplitudeConfig(amplitudeDest(map[string]any{"api_key": "key"}))
	if err != nil {
		t.Fatalf("amplitudeConfig: %v", err)
	}
	pc := cfg.ProviderConfig
	if pc.BatchSize != 0 || pc.FlushInterval != 0 || pc.MaxQueueSize != 0 || pc.ProxyURL != "" || pc.ProxyMode != "" {
		t.Errorf("unset keys should stay zero for the provider defaults, got %+v", pc)
	}
}

// A value of the wrong type is an error naming the destination and the key.
func TestAmplitudeConfig_WrongTypes(t *testing.T) {
	cases := map[string]any{
		"batch_size":     "lots",
		"max_queue_size": -1,
		"flush_interval": 5,
		"proxy_url":      "analytics.example.com",
		"api_key":        42,
	}
	for key, value := range cases {
		t.Run(key, func(t *testing.T) {
			_, err := amplitudeConfig(amplitudeDest(map[string]any{key: value}))
			if err == nil {
				t.Fatalf("want an error for %s: %v", key, value)
			}
			if !strings.Contains(err.Error(), `destination "amp": config.`+key) {
				t.Errorf("error should name the destination and key, got: %v", err)
			}
		})
	}
}

// With proxy_url, the relay's Amplitude requests go to the proxy, under its path.
func TestBuildProvider_ProxyURLRoutesRequests(t *testing.T) {
	var gotPath string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":200}`))
	}))
	defer proxy.Close()

	p, err := buildProvider(amplitudeDest(map[string]any{"api_key": "key", "proxy_url": proxy.URL + "/amp"}))
	if err != nil {
		t.Fatalf("buildProvider: %v", err)
	}
	ctx := context.Background()
	if err := p.Track(ctx, provider.TrackMessage{MessageID: "m1", Timestamp: time.Now(), UserID: "u1", EventName: "Test"}); err != nil {
		t.Fatalf("Track: %v", err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if gotPath != "/amp/batch" {
		t.Errorf("request path: got %q, want /amp/batch", gotPath)
	}
}
