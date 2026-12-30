package eventspec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

// ErrShutdown is returned by all methods after Shutdown has been called.
var ErrShutdown = errors.New("event-spec provider: already shut down")

// ServerProvider implements provider.Provider by forwarding every analytics call
// to the event-spec runtime ingestion server. The server runs the full hook chain,
// validation, sampling, and multi-provider dispatch; the client only needs the
// server URL, an API key, and a source name.
//
// Calls are queued and sent in batches, so they return before their event is sent. Call
// Shutdown before the program ends, or the events still in the queue are lost.
type ServerProvider struct {
	source      string
	apiKey      string
	baseURL     string
	batchSize   int
	transport   *provider.Transport
	rateLimiter *provider.RateLimiter
	queue       *provider.Queue
	closed      atomic.Bool
}

// New constructs a ServerProvider from cfg.
// The API key is resolved according to cfg.SecretType before the provider starts.
func New(cfg Config) (*ServerProvider, error) {
	apiKey, err := provider.ResolveSecret(cfg.APIKey, cfg.SecretType)
	if err != nil {
		return nil, fmt.Errorf("event-spec provider: %w", err)
	}

	transport, err := provider.NewTransport(cfg.ProviderConfig)
	if err != nil {
		return nil, fmt.Errorf("event-spec provider: %w", err)
	}

	p := &ServerProvider{
		source:      cfg.Source,
		apiKey:      apiKey,
		baseURL:     cfg.BaseURL,
		batchSize:   requestSize(cfg.BatchSize),
		transport:   transport,
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.sendBatch)
	return p, nil
}

// Metadata returns the event-spec provider identity and full capability set.
func (p *ServerProvider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "event-spec",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track:    true,
			Identify: true,
			Group:    true,
			Page:     true,
			Alias:    true,
		},
	}
}

// Hooks returns nil; validation and sampling run server-side.
func (p *ServerProvider) Hooks() []hooks.Hook { return nil }

// Track queues the call for the next batch.
func (p *ServerProvider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify queues the call for the next batch.
func (p *ServerProvider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group queues the call for the next batch.
func (p *ServerProvider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "group", Group: &msg})
}

// Page queues the call for the next batch.
func (p *ServerProvider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "page", Page: &msg})
}

// Alias queues the call for the next batch.
func (p *ServerProvider) Alias(ctx context.Context, msg provider.AliasMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "alias", Alias: &msg})
}

func (p *ServerProvider) enqueue(ctx context.Context, msg provider.QueuedMessage) error {
	if p.closed.Load() {
		return ErrShutdown
	}
	err := p.queue.Enqueue(ctx, msg)
	if errors.Is(err, provider.ErrQueueClosed) {
		return ErrShutdown
	}
	return err
}

// Flush sends every queued call, then calls POST /v1/flush so the server sends on what it
// holds itself. If the queued calls can't be sent, it returns that error without the second step.
func (p *ServerProvider) Flush(ctx context.Context) error {
	if p.closed.Load() {
		return ErrShutdown
	}
	if err := p.queue.Flush(ctx); err != nil {
		if errors.Is(err, provider.ErrQueueClosed) {
			return ErrShutdown
		}
		return err
	}
	return p.post(ctx, "/v1/flush", flushPayload{Source: p.source})
}

// Shutdown does what Flush does, then closes the provider.
// All subsequent calls to any method return ErrShutdown.
func (p *ServerProvider) Shutdown(ctx context.Context) error {
	if !p.closed.CompareAndSwap(false, true) {
		return ErrShutdown
	}
	if err := p.queue.Shutdown(ctx); err != nil {
		return err
	}
	return p.post(ctx, "/v1/flush", flushPayload{Source: p.source})
}

// post serializes payload and POSTs it to baseURL+path with the bearer-token auth header.
// The rate limiter and transport handle token-bucket throttling and retry/backoff respectively.
func (p *ServerProvider) post(ctx context.Context, path string, payload any) error {
	if err := p.rateLimiter.Wait(ctx); err != nil {
		return err
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("event-spec provider: marshal payload: %w", err)
	}

	effectiveURL, err := p.transport.RewriteURL(p.baseURL + path)
	if err != nil {
		return fmt.Errorf("event-spec provider: rewrite URL: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, effectiveURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("event-spec provider: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)

	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return fmt.Errorf("event-spec provider: request to %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &statusError{status: resp.StatusCode, path: path}
	}
	return nil
}

// buildAttributes puts the message context back into one attributes map, each field under the
// attribute name the client took it from, so the relay's client sees the attributes the app
// set and gives its providers the same context.
func buildAttributes(mc provider.MessageContext) map[string]any {
	attrs := make(map[string]any, len(mc.Extra)+10)
	for k, v := range map[string]string{
		"user_agent": mc.UserAgent,
		"ip_address": mc.IPAddress,
		"locale":     mc.Locale,
		"timezone":   mc.Timezone,
	} {
		if v != "" {
			attrs[k] = v
		}
	}
	for k, v := range map[string]map[string]any{
		"library": mc.Library,
		"app":     mc.App,
		"device":  mc.Device,
		"os":      mc.OS,
		"network": mc.Network,
		"screen":  mc.Screen,
	} {
		if len(v) > 0 {
			attrs[k] = v
		}
	}
	for k, v := range mc.Extra {
		attrs[k] = v
	}
	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

// Wire-format request types — mirror the event-spec server REST API.

type contextPayload struct {
	UserID      string         `json:"user_id,omitempty"`
	AnonymousID string         `json:"anonymous_id,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"`
}

// The payloads below are the items of a batch.

type trackPayload struct {
	Type       string         `json:"type"`
	MessageID  string         `json:"message_id,omitempty"`
	EventName  string         `json:"event_name"`
	Properties map[string]any `json:"properties,omitempty"`
	Context    contextPayload `json:"context"`
	Timestamp  time.Time      `json:"timestamp"`
}

type identifyPayload struct {
	Type      string         `json:"type"`
	MessageID string         `json:"message_id,omitempty"`
	UserID    string         `json:"user_id,omitempty"`
	Traits    map[string]any `json:"traits,omitempty"`
	Context   contextPayload `json:"context"`
	Timestamp time.Time      `json:"timestamp"`
}

type groupPayload struct {
	Type      string         `json:"type"`
	MessageID string         `json:"message_id,omitempty"`
	GroupID   string         `json:"group_id"`
	Traits    map[string]any `json:"traits,omitempty"`
	Context   contextPayload `json:"context"`
	Timestamp time.Time      `json:"timestamp"`
}

type pagePayload struct {
	Type       string         `json:"type"`
	MessageID  string         `json:"message_id,omitempty"`
	Name       string         `json:"name"`
	Properties map[string]any `json:"properties,omitempty"`
	Context    contextPayload `json:"context"`
	Timestamp  time.Time      `json:"timestamp"`
}

type aliasPayload struct {
	Type       string    `json:"type"`
	MessageID  string    `json:"message_id,omitempty"`
	UserID     string    `json:"user_id,omitempty"`
	PreviousID string    `json:"previous_id,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
}

type batchPayload struct {
	Source string            `json:"source"`
	Events []json.RawMessage `json:"events"`
}

type flushPayload struct {
	Source string `json:"source"`
}
