package generichttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

const (
	opTrack    = "track"
	opIdentify = "identify"
	opGroup    = "group"
	opPage     = "page"
	opAlias    = "alias"

	defaultBatchSize = 100
)

// operations in the order a flush sends them when it holds several.
var operations = []string{opTrack, opIdentify, opGroup, opPage, opAlias}

// Provider sends analytics calls as JSON to configurable HTTP endpoints.
//
// Capabilities: Track, Identify, Group, Page and Alias. Every call is queued and sent in
// batches, one request per operation.
type Provider struct {
	endpoints   map[string]*url.URL
	method      string
	headers     http.Header
	apiKey      string
	tokens      *tokenCache
	singleEvent bool
	batchSize   int
	transport   *provider.Transport
	queue       *provider.Queue
	rateLimiter *provider.RateLimiter
}

// New validates cfg, resolves its secrets and starts the provider.
func New(cfg Config) (*Provider, error) {
	p, err := build(cfg)
	if err != nil {
		return nil, fmt.Errorf("generic-http: %w", err)
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.flushBatch)
	return p, nil
}

func build(cfg Config) (*Provider, error) {
	base, err := parseAbsolute("base_url", cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	endpoints := make(map[string]*url.URL, len(operations))
	for _, e := range []struct{ op, value, def string }{
		{opTrack, cfg.Endpoints.Track, DefaultTrackEndpoint},
		{opIdentify, cfg.Endpoints.Identify, DefaultIdentifyEndpoint},
		{opGroup, cfg.Endpoints.Group, DefaultGroupEndpoint},
		{opPage, cfg.Endpoints.Page, DefaultPageEndpoint},
		{opAlias, cfg.Endpoints.Alias, DefaultAliasEndpoint},
	} {
		v := e.value
		if v == "" {
			v = e.def
		}
		u, err := resolveEndpoint(base, v)
		if err != nil {
			return nil, fmt.Errorf("endpoints.%s: %w", e.op, err)
		}
		endpoints[e.op] = u
	}

	method := strings.ToUpper(strings.TrimSpace(cfg.Method))
	switch method {
	case "":
		method = http.MethodPost
	case http.MethodPost, http.MethodPut:
	default:
		return nil, fmt.Errorf("method: want POST or PUT, got %q", cfg.Method)
	}

	sources := 0
	for _, set := range []bool{cfg.APIKey != "", cfg.Auth != nil, cfg.TokenSource != nil} {
		if set {
			sources++
		}
	}
	if sources > 1 {
		return nil, errors.New("set only one of api_key, auth and a token source")
	}

	headers := make(http.Header, len(cfg.Headers))
	for name, value := range cfg.Headers {
		if !validHeaderName(name) {
			return nil, fmt.Errorf("headers: %q is not a valid header name", name)
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("headers.%s: the value contains a line break", name)
		}
		switch http.CanonicalHeaderKey(name) {
		case "Content-Type":
			return nil, errors.New("headers: Content-Type is always application/json and can't be set")
		case "Authorization":
			if sources > 0 {
				return nil, errors.New("headers: Authorization can't be set together with api_key, auth or a token source")
			}
		}
		headers.Set(name, value)
	}

	transport, err := provider.NewTransport(cfg.ProviderConfig)
	if err != nil {
		return nil, err
	}
	transport.DisableRedirects()

	p := &Provider{
		endpoints:   endpoints,
		method:      method,
		headers:     headers,
		singleEvent: cfg.SingleEvent,
		batchSize:   cfg.BatchSize,
		transport:   transport,
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
	}
	if p.batchSize <= 0 {
		p.batchSize = defaultBatchSize
	}

	if cfg.APIKey != "" {
		if p.apiKey, err = provider.ResolveSecret(cfg.APIKey, cfg.SecretType); err != nil {
			return nil, fmt.Errorf("api_key: %w", err)
		}
	}
	switch {
	case cfg.TokenSource != nil:
		p.tokens = newTokenCache(cfg.TokenSource)
	case cfg.Auth != nil:
		src, err := newOAuth2Source(*cfg.Auth, cfg.SecretType, transport)
		if err != nil {
			return nil, fmt.Errorf("auth: %w", err)
		}
		p.tokens = newTokenCache(src.token)
	}
	return p, nil
}

func newOAuth2Source(a OAuth2, st provider.SecretType, transport *provider.Transport) (*oauth2Source, error) {
	tokenURL, err := parseAbsolute("token_url", a.TokenURL)
	if err != nil {
		return nil, err
	}
	if a.GrantType == "" {
		a.GrantType = GrantClientCredentials
	}
	if a.GrantType != GrantClientCredentials && a.GrantType != GrantRefreshToken {
		return nil, fmt.Errorf("grant_type: want client_credentials or refresh_token, got %q", a.GrantType)
	}
	if a.ClientAuth == "" {
		a.ClientAuth = ClientAuthBasic
	}
	if a.ClientAuth != ClientAuthBasic && a.ClientAuth != ClientAuthPost {
		return nil, fmt.Errorf("client_auth: want basic or post, got %q", a.ClientAuth)
	}
	if a.ClientID == "" {
		return nil, errors.New("client_id is required")
	}
	if a.ClientSecret != "" {
		if a.ClientSecret, err = provider.ResolveSecret(a.ClientSecret, st); err != nil {
			return nil, fmt.Errorf("client_secret: %w", err)
		}
	}
	if a.RefreshToken != "" {
		if a.RefreshToken, err = provider.ResolveSecret(a.RefreshToken, st); err != nil {
			return nil, fmt.Errorf("refresh_token: %w", err)
		}
	}
	if a.GrantType == GrantRefreshToken && a.RefreshToken == "" {
		return nil, errors.New("refresh_token is required for the refresh_token grant")
	}
	return &oauth2Source{cfg: a, tokenURL: tokenURL, transport: transport, refreshToken: a.RefreshToken}, nil
}

// parseAbsolute parses an absolute http or https URL.
func parseAbsolute(field, raw string) (*url.URL, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("%s is required", field)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%s: want an absolute http or https URL, got %s", field, redactURL(raw))
	}
	return u, nil
}

// resolveEndpoint returns an absolute endpoint as is, and joins a path to base, keeping
// base's path. A query in either is kept; the endpoint's values win.
func resolveEndpoint(base *url.URL, endpoint string) (*url.URL, error) {
	if strings.HasPrefix(endpoint, "http://") || strings.HasPrefix(endpoint, "https://") {
		return parseAbsolute("endpoint", endpoint)
	}
	ref, err := url.Parse(endpoint)
	if err != nil || ref.Scheme != "" || ref.Host != "" {
		return nil, fmt.Errorf("want a path such as /v1/track or an absolute http or https URL, got %s", redactURL(endpoint))
	}
	u := *base
	u.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(ref.Path, "/")
	u.RawPath = ""
	if ref.RawQuery != "" {
		q := base.Query()
		for k, v := range ref.Query() {
			q[k] = v
		}
		u.RawQuery = q.Encode()
	}
	u.Fragment = ""
	return &u, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r <= ' ' || r >= 0x7f || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, r) {
			return false
		}
	}
	return true
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "generic-http",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track: true, Identify: true, Group: true, Page: true, Alias: true,
		},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: opTrack, Track: &msg})
}

// Identify queues an identify call.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: opIdentify, Identify: &msg})
}

// Group queues a group call.
func (p *Provider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: opGroup, Group: &msg})
}

// Page queues a page call.
func (p *Provider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: opPage, Page: &msg})
}

// Alias queues an alias call.
func (p *Provider) Alias(ctx context.Context, msg provider.AliasMessage) error {
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: opAlias, Alias: &msg})
}

// Flush sends everything queued and waits for it.
func (p *Provider) Flush(ctx context.Context) error { return p.queue.Flush(ctx) }

// Shutdown sends everything queued and stops the provider.
func (p *Provider) Shutdown(ctx context.Context) error { return p.queue.Shutdown(ctx) }

// Ping implements provider.HealthChecker: any HTTP response from the track endpoint
// means it is reachable; only a network error is returned.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.endpoints[opTrack].String())
	if err != nil {
		return fmt.Errorf("generic-http: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("generic-http: ping: %w", safeErr(err))
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("generic-http: ping %s: %w", redacted(p.endpoints[opTrack]), safeErr(err))
	}
	_ = resp.Body.Close()
	return nil
}

// flushBatch sends a flush's messages, one operation at a time: in batches of up to
// BatchSize, or one by one in single-event mode. Every request is attempted; the errors
// are joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	byOp := make(map[string][]wireEvent, len(operations))
	for _, msg := range batch {
		byOp[msg.Op] = append(byOp[msg.Op], mapMessage(msg))
	}
	var errs []error
	for _, op := range operations {
		events := byOp[op]
		if p.singleEvent {
			for _, ev := range events {
				errs = append(errs, p.send(ctx, op, ev))
			}
			continue
		}
		for start := 0; start < len(events); start += p.batchSize {
			end := min(start+p.batchSize, len(events))
			errs = append(errs, p.send(ctx, op, wireBatch{Batch: events[start:end]}))
		}
	}
	return errors.Join(errs...)
}

// send makes one request to op's endpoint. With a token, a 401 refreshes the token and
// sends the request once more.
func (p *Provider) send(ctx context.Context, op string, payload any) error {
	body, err := encode(payload)
	if err != nil {
		return fmt.Errorf("generic-http: encode %s: %w", op, err)
	}
	endpoint := p.endpoints[op]
	target, err := p.transport.RewriteURL(endpoint.String())
	if err != nil {
		return fmt.Errorf("generic-http: %w", err)
	}

	for attempt := 0; ; attempt++ {
		token := ""
		if p.tokens != nil {
			if token, err = p.tokens.get(ctx); err != nil {
				return fmt.Errorf("generic-http: %s: access token: %w", op, err)
			}
		}
		if err := p.rateLimiter.Wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, p.method, target, http.NoBody)
		if err != nil {
			return fmt.Errorf("generic-http: %s: build request: %w", op, safeErr(err))
		}
		for k, v := range p.headers {
			req.Header[k] = v
		}
		req.Header.Set("Content-Type", "application/json")
		switch {
		case token != "":
			req.Header.Set("Authorization", "Bearer "+token)
		case p.apiKey != "":
			req.Header.Set("Authorization", "Bearer "+p.apiKey)
		}

		resp, err := p.transport.Do(ctx, req, body)
		if err != nil {
			return fmt.Errorf("generic-http: %s to %s: %w", op, redacted(endpoint), safeErr(err))
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized && p.tokens != nil {
			p.tokens.invalidate(token)
			if attempt == 0 {
				continue
			}
		}
		switch {
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			return nil
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			return fmt.Errorf("generic-http: %s to %s: HTTP %d: redirects are not followed", op, redacted(endpoint), resp.StatusCode)
		default:
			return fmt.Errorf("generic-http: %s to %s: HTTP %d", op, redacted(endpoint), resp.StatusCode)
		}
	}
}

// encode writes payload as compact JSON without escaping <, > and &, which most JSON
// encoders leave as they are.
func encode(payload any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

var _ provider.HealthChecker = (*Provider)(nil)
