package server

import (
	"net/url"
	"strconv"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/mixpanel"
	"github.com/dejanradmanovic/event-spec/spec"
)

// mixpanelConfig maps a mixpanel destination's config to the provider's, as the
// destination reference documents it: api_key (the project token), host, api, group_key,
// service_account (username, secret and project_id), batch_size, flush_interval,
// max_queue_size, requests_per_second, burst_size and proxy_url. A string of the form
// "${VAR}" is read from the server's environment. Unset keys keep the provider's
// defaults; the provider itself checks the host, the api and the service account.
func mixpanelConfig(dest *spec.DestinationDef) (mixpanel.Config, error) {
	c := newDestConfig(dest)
	cfg := mixpanel.Config{ProviderConfig: provider.ProviderConfig{SecretType: provider.SecretInline}}
	var err error
	var api string
	for key, field := range map[string]*string{
		"api_key": &cfg.APIKey, "host": &cfg.Host, "api": &api, "group_key": &cfg.GroupKey, "proxy_url": &cfg.ProxyURL,
	} {
		if *field, err = c.str(key); err != nil {
			return cfg, err
		}
	}
	cfg.API = mixpanel.API(api)
	sa, set, err := c.sub("service_account")
	if err != nil {
		return cfg, err
	}
	if set {
		if err := sa.onlyKeys("username", "secret", "project_id"); err != nil {
			return cfg, err
		}
		cfg.ServiceAccount = &mixpanel.ServiceAccount{}
		for key, field := range map[string]*string{
			"username": &cfg.ServiceAccount.Username, "secret": &cfg.ServiceAccount.Secret,
		} {
			if *field, err = sa.str(key); err != nil {
				return cfg, err
			}
		}
		// A project ID is a number, and YAML reads it as one unless it is quoted.
		if id, err := sa.positiveInt("project_id"); err == nil {
			if id > 0 {
				cfg.ServiceAccount.ProjectID = strconv.Itoa(id)
			}
		} else if cfg.ServiceAccount.ProjectID, err = sa.str("project_id"); err != nil {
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
			return cfg, c.errorf("proxy_url", "want an absolute URL such as https://proxy.example.com/mixpanel")
		}
		cfg.ProxyMode = provider.ProxyReverseProxy
	}
	return cfg, nil
}
