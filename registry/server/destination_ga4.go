package server

import (
	"net/url"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/ga4"
	"github.com/dejanradmanovic/event-spec/spec"
)

// ga4Config maps a ga4 destination's config to the provider's, as the destination
// reference documents it: api_key (the data stream's Measurement Protocol API secret),
// measurement_id or firebase_app_id, region, debug, analytics_360, identify_user_properties (default
// true), batch_size, flush_interval, max_queue_size, requests_per_second, burst_size and
// proxy_url. A string of the form "${VAR}" is read from the server's environment. Unset
// keys keep the provider's defaults; the provider itself checks the stream and region.
func ga4Config(dest *spec.DestinationDef) (ga4.Config, error) {
	c := newDestConfig(dest)
	cfg := ga4.Config{ProviderConfig: provider.ProviderConfig{SecretType: provider.SecretInline}}
	var err error
	for key, field := range map[string]*string{
		"api_key": &cfg.APIKey, "measurement_id": &cfg.MeasurementID, "firebase_app_id": &cfg.FirebaseAppID,
		"region": &cfg.Region, "proxy_url": &cfg.ProxyURL,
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
	if cfg.Debug, err = c.boolean("debug"); err != nil {
		return cfg, err
	}
	if cfg.Analytics360, err = c.boolean("analytics_360"); err != nil {
		return cfg, err
	}
	if _, set, rerr := c.raw("identify_user_properties"); rerr != nil {
		return cfg, rerr
	} else if set {
		on, berr := c.boolean("identify_user_properties")
		if berr != nil {
			return cfg, berr
		}
		cfg.DisableIdentifyUserProperties = !on
	}
	if cfg.ProxyURL != "" {
		u, perr := url.Parse(cfg.ProxyURL)
		if perr != nil || u.Scheme == "" || u.Host == "" {
			return cfg, c.errorf("proxy_url", "want an absolute URL such as https://proxy.example.com/ga4")
		}
		cfg.ProxyMode = provider.ProxyReverseProxy
	}
	return cfg, nil
}
