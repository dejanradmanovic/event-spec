package rudderstack

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

const (
	batchPath        = "/v1/batch"
	defaultBatchSize = 100
	maxResponseBody  = 1 << 20

	// MaxMessageBytes is the largest message the provider sends, encoded as JSON: the
	// limit RudderStack's own SDKs keep to. A larger call is rejected when it is made.
	MaxMessageBytes = 32 << 10
	// MaxRequestBytes is the largest request body the provider sends: the limit
	// RudderStack's own SDKs keep to. A batch that would exceed it is split.
	MaxRequestBytes = 500 << 10
)

// Provider sends analytics calls to a RudderStack data plane.
//
// Capabilities: Track, Identify, Group, Page and Alias. Every call is queued and sent to
// /v1/batch in the order the calls were made, in requests of up to BatchSize messages and
// MaxRequestBytes. A call larger than MaxMessageBytes is rejected when it is made.
type Provider struct {
	auth        string
	endpoint    string
	host        string // for error messages
	channel     string
	batchSize   int
	transport   *provider.Transport
	queue       *provider.Queue
	rateLimiter *provider.RateLimiter
	now         func() time.Time
}

// New validates cfg, reads the write key and starts the provider.
func New(cfg Config) (*Provider, error) {
	p, err := build(cfg)
	if err != nil {
		return nil, fmt.Errorf("rudderstack: %w", err)
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.flushBatch)
	return p, nil
}

func build(cfg Config) (*Provider, error) {
	writeKey, err := provider.ResolveSecret(cfg.APIKey, cfg.SecretType)
	if err != nil {
		return nil, fmt.Errorf("api_key: %w", err)
	}
	if writeKey == "" {
		return nil, errors.New("api_key is required: the RudderStack source's write key")
	}

	host := strings.TrimSpace(cfg.DataPlaneURL)
	if host == "" {
		return nil, errors.New("data plane URL is required: the workspace's data plane, from RudderStack's Connections page")
	}
	u, err := url.Parse(host)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return nil, errors.New("data plane URL: want an http or https URL")
	case u.User != nil:
		// Not quoted: the URL holds credentials.
		return nil, errors.New("data plane URL: credentials don't go in the URL; set api_key to the write key")
	case u.RawQuery != "":
		return nil, errors.New("data plane URL: want a URL without a query")
	}
	host = strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/")

	p := &Provider{
		auth:        "Basic " + base64.StdEncoding.EncodeToString([]byte(writeKey+":")),
		endpoint:    host + batchPath,
		host:        host,
		channel:     strings.TrimSpace(cfg.Channel),
		batchSize:   cfg.BatchSize,
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
		now:         time.Now,
	}
	if p.channel == "" {
		p.channel = DefaultChannel
	}
	if p.batchSize <= 0 {
		p.batchSize = defaultBatchSize
	}
	if p.transport, err = provider.NewTransport(cfg.ProviderConfig); err != nil {
		return nil, err
	}
	// A redirect would send the write key wherever the response points.
	p.transport.DisableRedirects()
	return p, nil
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "rudderstack",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track: true, Identify: true, Group: true, Page: true, Alias: true,
		},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call as a RudderStack track message.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify queues an identify call as a RudderStack identify message.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group queues a group call as a RudderStack group message.
func (p *Provider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "group", Group: &msg})
}

// Page queues a page call as a RudderStack page message.
func (p *Provider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "page", Page: &msg})
}

// Alias queues an alias call as a RudderStack alias message, which links PreviousID to
// UserID.
func (p *Provider) Alias(ctx context.Context, msg provider.AliasMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "alias", Alias: &msg})
}

// enqueue checks the call and its size now, so a call RudderStack would reject is
// reported for that call instead of failing a whole batch later. sentAt always has the
// same length, so the size measured now is the size sent.
func (p *Provider) enqueue(ctx context.Context, msg provider.QueuedMessage) error {
	if err := checkMessage(msg); err != nil {
		return err
	}
	b, err := encode(mapMessage(msg, p.channel, timestamp(p.now())))
	if err != nil {
		return err
	}
	if len(b) > MaxMessageBytes {
		return fmt.Errorf("rudderstack: the %s call is %d bytes as JSON; the most a message may be is %d", msg.Op, len(b), MaxMessageBytes)
	}
	return p.queue.Enqueue(ctx, msg)
}

// Flush sends everything queued and waits for it.
func (p *Provider) Flush(ctx context.Context) error { return p.queue.Flush(ctx) }

// Shutdown sends everything queued and stops the provider.
func (p *Provider) Shutdown(ctx context.Context) error { return p.queue.Shutdown(ctx) }

// Ping implements provider.HealthChecker: any HTTP response from the batch endpoint means
// the data plane is reachable; only a network error is returned.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("rudderstack: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("rudderstack: ping: %w", err)
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("rudderstack: ping %s: %w", p.host, err)
	}
	_ = resp.Body.Close()
	return nil
}

// flushBatch sends the queued calls in order, in requests of up to BatchSize messages
// whose body stays within MaxRequestBytes. Every message of a flush carries the same
// sentAt. Every request is attempted; the errors are joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	const overhead = len(`{"batch":[]}`)
	sentAt := timestamp(p.now())
	var errs []error
	var chunk []json.RawMessage
	size := overhead
	send := func() {
		if len(chunk) > 0 {
			errs = append(errs, p.send(ctx, chunk))
		}
		chunk, size = nil, overhead
	}
	for _, msg := range batch {
		b, err := encode(mapMessage(msg, p.channel, sentAt))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		add := len(b)
		if len(chunk) > 0 {
			add++ // the comma
		}
		if len(chunk) > 0 && (len(chunk) == p.batchSize || size+add > MaxRequestBytes) {
			send()
			add = len(b)
		}
		chunk = append(chunk, b)
		size += add
	}
	send()
	return errors.Join(errs...)
}

// send posts one batch with the transport's retries.
func (p *Provider) send(ctx context.Context, messages []json.RawMessage) error {
	body, err := encode(batchBody{Batch: messages})
	if err != nil {
		return err
	}
	if err := p.rateLimiter.Wait(ctx); err != nil {
		return err
	}
	label := "batch to " + p.host
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("rudderstack: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("rudderstack: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", p.auth)
	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return fmt.Errorf("rudderstack: %s: %w", label, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	return statusError(label, resp.StatusCode)
}

func statusError(label string, status int) error {
	reason := ""
	switch {
	case status == http.StatusBadRequest:
		reason = ": RudderStack rejected the batch as malformed"
	case status == http.StatusUnauthorized:
		reason = ": RudderStack rejected the write key; check api_key and that it belongs to this data plane's workspace"
	case status == http.StatusNotFound:
		reason = ": the source is disabled, or the URL is not a RudderStack data plane"
	case status == http.StatusRequestEntityTooLarge:
		reason = ": the request is too large; lower BatchSize"
	case status >= 300 && status < 400:
		reason = ": redirects are not followed"
	}
	return fmt.Errorf("rudderstack: %s: HTTP %d%s", label, status, reason)
}

var _ provider.HealthChecker = (*Provider)(nil)
