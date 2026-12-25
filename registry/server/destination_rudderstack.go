package server

import (
	"net/url"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/rudderstack"
	"github.com/dejanradmanovic/event-spec/spec"
)

// rudderstackConfig maps a rudderstack destination's config to the provider's, as the
// destination reference documents it: api_key (the source's write key), data_plane_url,
// channel, batch_size, flush_interval, max_queue_size, requests_per_second, burst_size and
// proxy_url. A string of the form "${VAR}" is read from the server's environment. Unset
// keys keep the provider's defaults; the provider itself checks the data plane URL.
func rudderstackConfig(dest *spec.DestinationDef) (rudderstack.Config, error) {
	c := newDestConfig(dest)
	cfg := rudderstack.Config{ProviderConfig: provider.ProviderConfig{SecretType: provider.SecretInline}}
	var err error
	for key, field := range map[string]*string{
		"api_key": &cfg.APIKey, "data_plane_url": &cfg.DataPlaneURL, "channel": &cfg.Channel,
		"proxy_url": &cfg.ProxyURL,
	} {
		if *field, err = c.str(key); err != nil {
			return cfg, err
		}
	}
	for key, field := range map[string]*int{
		"batch_size": &cfg.BatchSize, "max_queue_size": &cfg.MaxQueueSize,
		"requests_per_second": &cfg.RateLimitConfig.RequestsPerSecond, "burst_size": &cfg.RateLimitConfig.BurstSize,
	} {
		if *field, err = c.positiveInt(key); err != nil {
			return cfg, err
		}
	}
	if cfg.FlushInterval, err = c.duration("flush_interval"); err != nil {
		return cfg, err
	}
	if cfg.ProxyURL != "" {
		u, perr := url.Parse(cfg.ProxyURL)
		if perr != nil || u.Scheme == "" || u.Host == "" {
			return cfg, c.errorf("proxy_url", "want an absolute URL such as https://proxy.example.com/rudderstack")
		}
		cfg.ProxyMode = provider.ProxyReverseProxy
	}
	return cfg, nil
}
