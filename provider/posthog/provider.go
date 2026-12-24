package posthog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

const (
	captureV1Path = "/i/v1/analytics/events"
	batchPath     = "/batch/"

	defaultBatchSize = 100
	sdkInfo          = "event-spec-go/" + version
	maxResponseBody  = 1 << 20

	// PostHog's capture v1 retry rules: these statuses are worth another attempt.
	defaultMaxRetries     = 3
	defaultInitialBackoff = 100 * time.Millisecond
	defaultMaxBackoff     = 30 * time.Second
)

var captureV1Retryable = []int{404, 408, 429, 500, 502, 503, 504}

// Provider sends analytics calls to PostHog.
//
// Capabilities: Track, Identify, Group, Page and Alias. Every call is queued and sent in
// batches of up to BatchSize events, in the order the calls were made.
type Provider struct {
	apiKey      string
	endpoint    string
	host        string // for error messages
	api         API
	groupType   string
	batchSize   int
	retry       provider.RetryConfig
	transport   *provider.Transport
	queue       *provider.Queue
	rateLimiter *provider.RateLimiter
	now         func() time.Time
}

// New validates cfg, reads the API key and starts the provider.
func New(cfg Config) (*Provider, error) {
	p, err := build(cfg)
	if err != nil {
		return nil, fmt.Errorf("posthog: %w", err)
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.flushBatch)
	return p, nil
}

func build(cfg Config) (*Provider, error) {
	apiKey, err := provider.ResolveSecret(cfg.APIKey, cfg.SecretType)
	if err != nil {
		return nil, fmt.Errorf("api_key: %w", err)
	}
	if apiKey == "" {
		return nil, errors.New("api_key is required: the PostHog project API key")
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
		return nil, errors.New("host: credentials don't go in the host; set api_key to the project API key")
	case u.RawQuery != "":
		return nil, errors.New("host: want a URL without a query")
	}
	host = strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/")

	api := cfg.API
	path := captureV1Path
	switch api {
	case "", APICaptureV1:
		api = APICaptureV1
	case APIBatch:
		path = batchPath
	default:
		return nil, fmt.Errorf("api: want %s or %s, got %q", APICaptureV1, APIBatch, cfg.API)
	}

	groupType := strings.TrimSpace(cfg.GroupType)
	if groupType == "" {
		groupType = DefaultGroupType
	}

	p := &Provider{
		apiKey:      apiKey,
		endpoint:    host + path,
		host:        host,
		api:         api,
		groupType:   groupType,
		batchSize:   cfg.BatchSize,
		retry:       cfg.RetryConfig,
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
		now:         time.Now,
	}
	if p.batchSize <= 0 {
		p.batchSize = defaultBatchSize
	}

	pc := cfg.ProviderConfig
	if api == APICaptureV1 {
		if len(pc.RetryConfig.RetryableErrors) == 0 {
			pc.RetryConfig.RetryableErrors = captureV1Retryable
		}
		wrap := pc.WrapTransport
		pc.WrapTransport = func(rt http.RoundTripper) http.RoundTripper {
			var out http.RoundTripper = attemptHeaders{next: rt, now: func() time.Time { return p.now() }}
			if wrap != nil {
				if w := wrap(out); w != nil {
					out = w
				}
			}
			return out
		}
	}
	if p.transport, err = provider.NewTransport(pc); err != nil {
		return nil, err
	}
	// A redirect would send the project token wherever the response points.
	p.transport.DisableRedirects()
	return p, nil
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "posthog",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track: true, Identify: true, Group: true, Page: true, Alias: true,
		},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call as a PostHog event of the same name.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify queues an identify call as a $identify event that sets the person's
// properties.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group queues a group call as a $groupidentify event for the configured group type.
func (p *Provider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "group", Group: &msg})
}

// Page queues a page call as a $pageview event.
func (p *Provider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "page", Page: &msg})
}

// Alias queues an alias call as a $create_alias event, which attaches PreviousID to
// UserID.
func (p *Provider) Alias(ctx context.Context, msg provider.AliasMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "alias", Alias: &msg})
}

func (p *Provider) enqueue(ctx context.Context, msg provider.QueuedMessage) error {
	if err := checkMessage(msg); err != nil {
		return err
	}
	return p.queue.Enqueue(ctx, msg)
}

// Flush sends everything queued and waits for it.
func (p *Provider) Flush(ctx context.Context) error { return p.queue.Flush(ctx) }

// Shutdown sends everything queued and stops the provider.
func (p *Provider) Shutdown(ctx context.Context) error { return p.queue.Shutdown(ctx) }

// Ping implements provider.HealthChecker: any HTTP response from the capture endpoint
// means PostHog is reachable; only a network error is returned.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("posthog: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("posthog: ping: %w", err)
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("posthog: ping %s: %w", p.host, err)
	}
	_ = resp.Body.Close()
	return nil
}

// flushBatch sends the queued calls in order, in requests of up to BatchSize events.
// Every request is attempted; the errors are joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	events := make([]event, 0, len(batch))
	for _, msg := range batch {
		events = append(events, mapMessage(msg, p.groupType))
	}
	var errs []error
	for start := 0; start < len(events); start += p.batchSize {
		chunk := events[start:min(start+p.batchSize, len(events))]
		if p.api == APIBatch {
			errs = append(errs, p.sendBatch(ctx, chunk))
		} else {
			errs = append(errs, p.sendCaptureV1(ctx, chunk))
		}
	}
	return errors.Join(errs...)
}

// sendBatch sends events to the legacy /batch/ endpoint.
func (p *Provider) sendBatch(ctx context.Context, events []event) error {
	body, err := encode(batchBody{APIKey: p.apiKey, Batch: events})
	if err != nil {
		return fmt.Errorf("posthog: encode: %w", err)
	}
	status, _, err := p.post(ctx, body, func(h http.Header) {})
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return p.statusError(status)
	}
	return nil
}

// sendCaptureV1 sends events to capture v1, then sends again the events PostHog asks to
// be retried, with the same request ID, and reports the ones it drops.
func (p *Provider) sendCaptureV1(ctx context.Context, events []event) error {
	requestID := newUUID()
	ctx = context.WithValue(ctx, attemptKey{}, new(atomic.Int32))
	backoff := p.retry.InitialBackoff
	if backoff <= 0 {
		backoff = defaultInitialBackoff
	}
	maxBackoff := p.retry.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = defaultMaxBackoff
	}
	maxRetries := p.retry.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultMaxRetries
	}

	var errs []error
	for round := 0; ; round++ {
		body, err := encode(captureV1Body{CreatedAt: p.now().UTC().Format(timeFormat), Batch: events})
		if err != nil {
			return fmt.Errorf("posthog: encode: %w", err)
		}
		status, respBody, err := p.post(ctx, body, func(h http.Header) {
			h.Set("Authorization", "Bearer "+p.apiKey)
			h.Set("PostHog-Sdk-Info", sdkInfo)
			h.Set("PostHog-Request-Id", requestID)
		})
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if status < 200 || status > 299 {
			return errors.Join(append(errs, p.statusError(status))...)
		}
		retry, dropErr := p.readResults(respBody, events)
		if dropErr != nil {
			errs = append(errs, dropErr)
		}
		if len(retry) == 0 {
			return errors.Join(errs...)
		}
		if round >= maxRetries {
			return errors.Join(append(errs, fmt.Errorf(
				"posthog: %d events were still not stored after %d attempts", len(retry), round+1))...)
		}
		select {
		case <-ctx.Done():
			return errors.Join(append(errs, ctx.Err())...)
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
		events = retry
	}
}

// readResults reads capture v1's per-event results. It returns the events to send
// again, and an error describing the ones PostHog dropped.
func (p *Provider) readResults(body []byte, events []event) ([]event, error) {
	var resp struct {
		Results map[string]struct {
			Result  string `json:"result"`
			Details string `json:"details"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Results == nil {
		return nil, fmt.Errorf("posthog: capture to %s: the response has no per-event results; "+
			"check that Host is a PostHog ingestion host", p.host)
	}
	var retry []event
	dropped := 0
	reasons := map[string]bool{}
	for _, ev := range events {
		r, ok := resp.Results[ev.UUID]
		if !ok {
			continue
		}
		switch r.Result {
		case "retry":
			retry = append(retry, ev)
		case "drop":
			dropped++
			if r.Details != "" {
				reasons[r.Details] = true
			}
		}
	}
	if dropped == 0 {
		return retry, nil
	}
	msg := fmt.Sprintf("posthog: PostHog dropped %d of %d events", dropped, len(events))
	if len(reasons) > 0 {
		list := make([]string, 0, len(reasons))
		for r := range reasons {
			list = append(list, r)
		}
		sort.Strings(list)
		msg += ": " + strings.Join(list, ", ")
	}
	return retry, errors.New(msg)
}

// post sends body to the capture endpoint, with the transport's retries, and returns
// the final status and body.
func (p *Provider) post(ctx context.Context, body []byte, headers func(http.Header)) (status int, respBody []byte, err error) {
	if werr := p.rateLimiter.Wait(ctx); werr != nil {
		return 0, nil, werr
	}
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return 0, nil, fmt.Errorf("posthog: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
	if err != nil {
		return 0, nil, fmt.Errorf("posthog: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", sdkInfo)
	headers(req.Header)

	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return 0, nil, fmt.Errorf("posthog: capture to %s: %w", p.host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if respBody, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBody)); err != nil {
		return 0, nil, fmt.Errorf("posthog: capture to %s: read response: %w", p.host, err)
	}
	return resp.StatusCode, respBody, nil
}

func (p *Provider) statusError(status int) error {
	reason := ""
	switch {
	case status == http.StatusUnauthorized:
		reason = ": PostHog rejected the project API key"
	case status == http.StatusPaymentRequired:
		reason = ": the PostHog project is over its billing quota"
	case status == http.StatusRequestEntityTooLarge:
		reason = ": the request is too large; lower BatchSize"
	case status >= 300 && status < 400:
		reason = ": redirects are not followed"
	}
	return fmt.Errorf("posthog: capture to %s: HTTP %d%s", p.host, status, reason)
}

// attemptKey holds a request's attempt counter in its context.
type attemptKey struct{}

// attemptHeaders sets the capture v1 headers that change with every attempt, the
// transport's own retries included: PostHog-Attempt, counted from 1, and
// PostHog-Request-Timestamp.
type attemptHeaders struct {
	next http.RoundTripper
	now  func() time.Time
}

func (a attemptHeaders) RoundTrip(req *http.Request) (*http.Response, error) {
	counter, ok := req.Context().Value(attemptKey{}).(*atomic.Int32)
	if !ok {
		return a.next.RoundTrip(req)
	}
	r := req.Clone(req.Context())
	r.Header.Set("PostHog-Attempt", strconv.Itoa(int(counter.Add(1))))
	r.Header.Set("PostHog-Request-Timestamp", a.now().UTC().Format(timeFormat))
	return a.next.RoundTrip(r)
}

var _ provider.HealthChecker = (*Provider)(nil)
