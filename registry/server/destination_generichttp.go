package server

import (
	"log/slog"
	"net/url"

	"github.com/dejanradmanovic/event-spec/provider"
	generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
	"github.com/dejanradmanovic/event-spec/spec"
)

// genericHTTPConfig maps a generic-http destination's config to the provider's, as the
// destination reference documents it. Every string, nested ones included, can be a
// "${VAR}" reference read from the server's environment. Unset keys keep the provider's
// defaults; the provider itself checks the URLs, method, headers and auth.
func genericHTTPConfig(dest *spec.DestinationDef) (generichttp.Config, error) {
	c := newDestConfig(dest)
	cfg := generichttp.Config{ProviderConfig: provider.ProviderConfig{SecretType: provider.SecretInline}}
	var err error

	if cfg.BaseURL, err = c.str("base_url"); err != nil {
		return cfg, err
	}
	if cfg.Method, err = c.str("method"); err != nil {
		return cfg, err
	}
	if cfg.Headers, err = c.strMap("headers"); err != nil {
		return cfg, err
	}
	if cfg.SingleEvent, err = c.boolean("single_event"); err != nil {
		return cfg, err
	}
	if cfg.APIKey, err = c.str("api_key"); err != nil {
		return cfg, err
	}
	if cfg.BatchSize, err = c.positiveInt("batch_size"); err != nil {
		return cfg, err
	}
	if cfg.MaxQueueSize, err = c.positiveInt("max_queue_size"); err != nil {
		return cfg, err
	}
	if cfg.FlushInterval, err = c.duration("flush_interval"); err != nil {
		return cfg, err
	}
	if cfg.RateLimitConfig.RequestsPerSecond, err = c.positiveInt("requests_per_second"); err != nil {
		return cfg, err
	}
	if cfg.RateLimitConfig.BurstSize, err = c.positiveInt("burst_size"); err != nil {
		return cfg, err
	}
	if cfg.ProxyURL, err = c.str("proxy_url"); err != nil {
		return cfg, err
	}
	if cfg.ProxyURL != "" {
		u, perr := url.Parse(cfg.ProxyURL)
		if perr != nil || u.Scheme == "" || u.Host == "" {
			return cfg, c.errorf("proxy_url", "want an absolute URL such as https://proxy.example.com/collector")
		}
		cfg.ProxyMode = provider.ProxyReverseProxy
	}

	ep, set, err := c.sub("endpoints")
	if err != nil {
		return cfg, err
	}
	if set {
		if err := ep.onlyKeys("track", "identify", "group", "page", "alias"); err != nil {
			return cfg, err
		}
		for key, field := range map[string]*string{
			"track": &cfg.Endpoints.Track, "identify": &cfg.Endpoints.Identify, "group": &cfg.Endpoints.Group,
			"page": &cfg.Endpoints.Page, "alias": &cfg.Endpoints.Alias,
		} {
			if *field, err = ep.str(key); err != nil {
				return cfg, err
			}
		}
	}

	auth, set, err := c.sub("auth")
	if err != nil || !set {
		return cfg, err
	}
	if err := auth.onlyKeys("type", "token_url", "grant_type", "client_id", "client_secret",
		"refresh_token", "scopes", "params", "client_auth"); err != nil {
		return cfg, err
	}
	typ, err := auth.str("type")
	if err != nil {
		return cfg, err
	}
	if typ != "oauth2" {
		return cfg, auth.errorf("type", "want oauth2, got %q", typ)
	}
	a := &generichttp.OAuth2{}
	for key, field := range map[string]*string{
		"token_url": &a.TokenURL, "client_id": &a.ClientID,
		"client_secret": &a.ClientSecret, "refresh_token": &a.RefreshToken,
	} {
		if *field, err = auth.str(key); err != nil {
			return cfg, err
		}
	}
	grant, err := auth.str("grant_type")
	if err != nil {
		return cfg, err
	}
	a.GrantType = generichttp.GrantType(grant)
	clientAuth, err := auth.str("client_auth")
	if err != nil {
		return cfg, err
	}
	a.ClientAuth = generichttp.ClientAuth(clientAuth)
	if a.Scopes, err = auth.strList("scopes"); err != nil {
		return cfg, err
	}
	if a.Params, err = auth.strMap("params"); err != nil {
		return cfg, err
	}
	// The relay can't store a rotated refresh token, so it says when one arrives: after
	// a restart, the configured token may no longer be accepted.
	name := dest.Name
	a.OnRefreshToken = func(string) {
		slog.Warn("destination's token endpoint issued a new refresh token; the relay uses it until it restarts, "+
			"and the configured refresh_token may stop working: update it", "destination", name)
	}
	cfg.Auth = a
	return cfg, nil
}
