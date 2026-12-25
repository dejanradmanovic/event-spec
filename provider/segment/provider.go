package segment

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

	// MaxMessageBytes is the largest message Segment takes, encoded as JSON. A larger
	// call is rejected when it is made.
	MaxMessageBytes = 32 << 10
	// MaxRequestBytes is the largest request body the provider sends. Segment takes
	// batches of up to 500 KB; a batch that would exceed this is split.
	MaxRequestBytes = 500_000
)

// segmentRetryable are the statuses Segment's own libraries send again: the server errors
// other than 501 and 505, rate limiting (429), and 408, 410 and 460, which Segment uses
// for transient failures. Every other status fails without a retry.
var segmentRetryable = []int{408, 410, 429, 460, 500, 502, 503, 504}

// Provider sends analytics calls to Segment.
//
// Capabilities: Track, Identify, Group, Page and Alias. Every call is queued and sent to
// /v1/batch in the order the calls were made, in requests of up to BatchSize messages and
// MaxRequestBytes. A call larger than MaxMessageBytes is rejected when it is made.
type Provider struct {
	auth        string
	endpoint    string
	host        string // for error messages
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
		return nil, fmt.Errorf("segment: %w", err)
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
		return nil, errors.New("api_key is required: the Segment source's write key")
	}

	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		host = USHost
	}
	u, err := url.Parse(host)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return nil, fmt.Errorf("host: want an http or https URL such as %s", USHost)
	case u.User != nil:
		// Not quoted: the URL holds credentials.
		return nil, errors.New("host: credentials don't go in the host; set api_key to the write key")
	case u.RawQuery != "":
		return nil, errors.New("host: want a URL without a query")
	}
	host = strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/")

	p := &Provider{
		auth:        "Basic " + base64.StdEncoding.EncodeToString([]byte(writeKey+":")),
		endpoint:    host + batchPath,
		host:        host,
		batchSize:   cfg.BatchSize,
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
		now:         time.Now,
	}
	if p.batchSize <= 0 {
		p.batchSize = defaultBatchSize
	}
	pc := cfg.ProviderConfig
	if len(pc.RetryConfig.RetryableErrors) == 0 {
		pc.RetryConfig.RetryableErrors = segmentRetryable
	}
	if p.transport, err = provider.NewTransport(pc); err != nil {
		return nil, err
	}
	// A redirect would send the write key wherever the response points.
	p.transport.DisableRedirects()
	return p, nil
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "segment",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track: true, Identify: true, Group: true, Page: true, Alias: true,
		},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call as a Segment track message.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify queues an identify call as a Segment identify message.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group queues a group call as a Segment group message.
func (p *Provider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "group", Group: &msg})
}

// Page queues a page call as a Segment page message.
func (p *Provider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "page", Page: &msg})
}

// Alias queues an alias call as a Segment alias message, which links PreviousID to
// UserID.
func (p *Provider) Alias(ctx context.Context, msg provider.AliasMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "alias", Alias: &msg})
}

// enqueue checks the call and its size now, so a call Segment would reject is reported
// for that call instead of failing a whole batch later.
func (p *Provider) enqueue(ctx context.Context, msg provider.QueuedMessage) error {
	if err := checkMessage(msg); err != nil {
		return err
	}
	b, err := encode(mapMessage(msg))
	if err != nil {
		return err
	}
	if len(b) > MaxMessageBytes {
		return fmt.Errorf("segment: the %s call is %d bytes as JSON; Segment takes at most %d", msg.Op, len(b), MaxMessageBytes)
	}
	return p.queue.Enqueue(ctx, msg)
}

// Flush sends everything queued and waits for it.
func (p *Provider) Flush(ctx context.Context) error { return p.queue.Flush(ctx) }

// Shutdown sends everything queued and stops the provider.
func (p *Provider) Shutdown(ctx context.Context) error { return p.queue.Shutdown(ctx) }

// Ping implements provider.HealthChecker: any HTTP response from the batch endpoint means
// Segment is reachable; only a network error is returned.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("segment: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("segment: ping: %w", err)
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("segment: ping %s: %w", p.host, err)
	}
	_ = resp.Body.Close()
	return nil
}

// flushBatch sends the queued calls in order, in requests of up to BatchSize messages
// whose body stays within MaxRequestBytes. Every request is attempted; the errors are
// joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	// The body is {"batch":[...],"sentAt":"2006-01-02T15:04:05.000Z"}.
	const overhead = len(`{"batch":[],"sentAt":""}`) + len(timeFormat)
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
		b, err := encode(mapMessage(msg))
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
	body, err := encode(batchBody{Batch: messages, SentAt: p.now().UTC().Format(timeFormat)})
	if err != nil {
		return err
	}
	if err := p.rateLimiter.Wait(ctx); err != nil {
		return err
	}
	label := "batch to " + p.host
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("segment: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("segment: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", p.auth)
	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return fmt.Errorf("segment: %s: %w", label, err)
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
		reason = ": Segment rejected the batch as malformed or too large"
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		reason = ": Segment rejected the write key; check api_key and that Host is the workspace's region"
	case status == http.StatusRequestEntityTooLarge:
		reason = ": the request is too large; lower BatchSize"
	case status >= 300 && status < 400:
		reason = ": redirects are not followed"
	}
	return fmt.Errorf("segment: %s: HTTP %d%s", label, status, reason)
}

var _ provider.HealthChecker = (*Provider)(nil)
