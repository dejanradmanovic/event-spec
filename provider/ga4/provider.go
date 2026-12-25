package ga4

import (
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
	globalHost      = "https://www.google-analytics.com"
	euHost          = "https://region1.google-analytics.com"
	collectPath     = "/mp/collect"
	debugPath       = "/debug/mp/collect"
	maxResponseBody = 1 << 20
)

// Provider sends analytics calls to Google Analytics 4 through the Measurement Protocol.
//
// Capabilities: Track and Page, and Identify unless DisableIdentifyUserProperties is set.
// Group and Alias fail with provider.ErrUnsupportedOperation. A page call is sent as a
// page_view event. Every call is queued; a flush sends each user's events in requests of
// up to MaxEventsPerRequest events and MaxRequestBytes. A call GA4 would drop fails when it
// is made.
type Provider struct {
	endpoint    string     // without the query
	query       url.Values // measurement_id or firebase_app_id, and api_secret
	host        string     // for error messages
	web         bool
	debug       bool
	identify    bool
	maxValue    int // longest a nested value's JSON may be
	batchSize   int
	users       *users
	transport   *provider.Transport
	queue       *provider.Queue
	rateLimiter *provider.RateLimiter
}

// New validates cfg, reads the API secret and starts the provider.
func New(cfg Config) (*Provider, error) {
	p, err := build(cfg)
	if err != nil {
		return nil, fmt.Errorf("ga4: %w", err)
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.flushBatch)
	return p, nil
}

func build(cfg Config) (*Provider, error) {
	secret, err := provider.ResolveSecret(cfg.APIKey, cfg.SecretType)
	if err != nil {
		return nil, fmt.Errorf("api_key: %w", err)
	}
	if secret == "" {
		return nil, errors.New("api_key is required: the data stream's Measurement Protocol API secret")
	}
	measurementID := strings.TrimSpace(cfg.MeasurementID)
	firebaseAppID := strings.TrimSpace(cfg.FirebaseAppID)
	query := url.Values{"api_secret": {secret}}
	switch {
	case measurementID != "" && firebaseAppID != "":
		return nil, errors.New("set measurement_id for a web data stream or firebase_app_id for an app data stream, not both")
	case measurementID != "":
		query.Set("measurement_id", measurementID)
	case firebaseAppID != "":
		query.Set("firebase_app_id", firebaseAppID)
	default:
		return nil, errors.New("measurement_id (a web data stream) or firebase_app_id (an app data stream) is required")
	}

	var host string
	switch strings.ToLower(strings.TrimSpace(cfg.Region)) {
	case "", RegionGlobal:
		host = globalHost
	case RegionEU:
		host = euHost
	default:
		return nil, fmt.Errorf("region %q: want %q or %q", cfg.Region, RegionGlobal, RegionEU)
	}
	path := collectPath
	if cfg.Debug {
		path = debugPath
	}

	p := &Provider{
		endpoint:    host + path,
		query:       query,
		host:        strings.TrimPrefix(host, "https://"),
		web:         measurementID != "",
		debug:       cfg.Debug,
		identify:    !cfg.DisableIdentifyUserProperties,
		maxValue:    MaxValueLength,
		batchSize:   cfg.BatchSize,
		users:       newUsers(MaxRememberedUsers),
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
	}
	if cfg.Analytics360 {
		p.maxValue = MaxValueLength360
	}
	if p.batchSize <= 0 || p.batchSize > MaxEventsPerRequest {
		p.batchSize = MaxEventsPerRequest
	}
	if p.transport, err = provider.NewTransport(cfg.ProviderConfig); err != nil {
		return nil, err
	}
	// A redirect would send the API secret wherever the response points.
	p.transport.DisableRedirects()
	return p, nil
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:         "ga4",
		Version:      version,
		Capabilities: provider.ProviderCapabilities{Track: true, Identify: p.identify, Page: true},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call as a GA4 event of the same name.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify keeps the user's traits, to send as user_properties with the user's later
// events, which are matched by user ID, or by anonymous ID when the call has none. The
// traits are checked now; nothing is sent until the user's next event. With
// DisableIdentifyUserProperties it fails with provider.ErrUnsupportedOperation.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	if !p.identify {
		return fmt.Errorf("ga4: identify: %w", provider.ErrUnsupportedOperation)
	}
	if userKey(msg.UserID, msg.AnonymousID) == "" {
		return errors.New("ga4: the identify call has neither a user ID nor an anonymous ID")
	}
	traits, err := checkUserProperties(msg.Traits)
	if err != nil {
		return err
	}
	if len(traits) > MaxUserProperties {
		return fmt.Errorf("ga4: the identify call has %d user properties; GA4 takes at most %d", len(traits), MaxUserProperties)
	}
	msg.Traits = traits
	// Queued, so the traits reach the events that follow the call, and not those before it.
	return p.queue.Enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group fails: GA4 has no group call.
func (p *Provider) Group(context.Context, provider.GroupMessage) error {
	return fmt.Errorf("ga4: group: %w", provider.ErrUnsupportedOperation)
}

// Page queues a page call as a page_view event. Its name is the page_title, and the url,
// referrer and title properties are sent as page_location, page_referrer and page_title.
func (p *Provider) Page(ctx context.Context, msg provider.PageMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "page", Page: &msg})
}

// Alias fails: GA4 has no alias call.
func (p *Provider) Alias(context.Context, provider.AliasMessage) error {
	return fmt.Errorf("ga4: alias: %w", provider.ErrUnsupportedOperation)
}

// enqueue checks the call now, so a call GA4 would drop is reported for that call.
func (p *Provider) enqueue(ctx context.Context, msg provider.QueuedMessage) error {
	m, err := mapCall(msg, p.web, p.maxValue)
	if err != nil {
		return err
	}
	b, err := encode(m.event)
	if err != nil {
		return err
	}
	head, err := encode(m.head)
	if err != nil {
		return err
	}
	// The head ends "events":null, where the request has [event].
	if n := requestSize(len(head), len(b)); n > MaxRequestBytes {
		return fmt.Errorf("ga4: the %s call is %d bytes as JSON; a GA4 request must be under 130 kB", msg.Op, n)
	}
	return p.queue.Enqueue(ctx, msg)
}

// Flush sends everything queued and waits for it.
func (p *Provider) Flush(ctx context.Context) error { return p.queue.Flush(ctx) }

// Shutdown sends everything queued and stops the provider.
func (p *Provider) Shutdown(ctx context.Context) error { return p.queue.Shutdown(ctx) }

// Ping implements provider.HealthChecker: any HTTP response from the collection endpoint
// means GA4 is reachable; only a network error is returned. It sends no credentials.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return fmt.Errorf("ga4: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("ga4: ping: %w", err)
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("ga4: ping %s: %w", p.host, redact(err))
	}
	_ = resp.Body.Close()
	return nil
}

// batch is the events of one request head, in call order.
type batch struct {
	head   request
	events []json.RawMessage
	sizes  []int
}

// flushBatch sends the queued calls. Identify calls update their user's user properties
// in call order, so an event gets the traits identified before it. Events are grouped by
// request head (the IDs, IP and user properties), each group in call order, and each group
// is sent in requests of up to BatchSize events within MaxRequestBytes. Every request is
// attempted; the errors are joined.
func (p *Provider) flushBatch(ctx context.Context, queued []provider.QueuedMessage) error {
	var errs []error
	var order []string
	groups := map[string]*batch{}
	for _, msg := range queued {
		if msg.Op == "identify" {
			p.users.merge(userKey(msg.Identify.UserID, msg.Identify.AnonymousID), msg.Identify.Traits)
			continue
		}
		m, err := mapCall(msg, p.web, p.maxValue)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var userID, anonymousID string
		if msg.Op == "page" {
			userID, anonymousID = msg.Page.UserID, msg.Page.AnonymousID
		} else {
			userID, anonymousID = msg.Track.UserID, msg.Track.AnonymousID
		}
		m.head.UserProperties = userPropertiesObject(p.users.get(userKey(userID, anonymousID)))
		key, err := encode(m.head)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		b, err := encode(m.event)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		g, ok := groups[string(key)]
		if !ok {
			g = &batch{head: m.head}
			groups[string(key)] = g
			order = append(order, string(key))
		}
		g.events = append(g.events, b)
		g.sizes = append(g.sizes, len(b))
	}
	for _, key := range order {
		g := groups[key]
		// The head with "events":[] once, then each event and its comma.
		overhead := requestSize(len(key), 0)
		start, size := 0, overhead
		for i, n := range g.sizes {
			add := n
			if i > start {
				add++
			}
			if i > start && (i-start == p.batchSize || size+add > MaxRequestBytes) {
				errs = append(errs, p.send(ctx, g.head, g.events[start:i]))
				start, size, add = i, overhead, n
			}
			size += add
		}
		if start < len(g.events) {
			errs = append(errs, p.send(ctx, g.head, g.events[start:]))
		}
	}
	return errors.Join(errs...)
}

// requestSize is the size of a request whose head, encoded with "events":null, is head
// bytes, and whose events are events bytes with their commas.
func requestSize(head, events int) int {
	return head - len("null") + len("[]") + events
}

// send posts one request with the transport's retries.
func (p *Provider) send(ctx context.Context, head request, events []json.RawMessage) error {
	head.Events = events
	body, err := encode(head)
	if err != nil {
		return err
	}
	if err := p.rateLimiter.Wait(ctx); err != nil {
		return err
	}
	label := fmt.Sprintf("%d events to %s", len(events), p.host)
	if len(events) == 1 {
		label = "1 event to " + p.host
	}
	target, err := p.target()
	if err != nil {
		return fmt.Errorf("ga4: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("ga4: build request: %w", redact(err))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return fmt.Errorf("ga4: %s: %w", label, redact(err))
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		reason := ""
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			reason = ": redirects are not followed"
		}
		return fmt.Errorf("ga4: %s: HTTP %d%s", label, resp.StatusCode, reason)
	}
	if p.debug {
		return validationError(label, respBody)
	}
	return nil
}

// target is the request URL: the endpoint through the proxy settings, with the stream's
// query added to any query the proxy URL has.
func (p *Provider) target() (string, error) {
	rewritten, err := p.transport.RewriteURL(p.endpoint)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(rewritten)
	if err != nil {
		return "", errors.New("invalid request URL")
	}
	q := u.Query()
	for k, v := range p.query {
		q[k] = v
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// validationError reports the validation server's messages, if any.
func validationError(label string, body []byte) error {
	var resp struct {
		ValidationMessages []struct {
			FieldPath      string `json:"fieldPath"`
			Description    string `json:"description"`
			ValidationCode string `json:"validationCode"`
		} `json:"validationMessages"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return fmt.Errorf("ga4: %s: the validation server's response is not JSON", label)
	}
	if len(resp.ValidationMessages) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(resp.ValidationMessages))
	for _, m := range resp.ValidationMessages {
		s := m.ValidationCode + ": " + m.Description
		if m.FieldPath != "" {
			s = m.FieldPath + ": " + s
		}
		msgs = append(msgs, s)
	}
	return fmt.Errorf("ga4: %s: the validation server reports %s", label, strings.Join(msgs, "; "))
}

// redact removes the request URL, which holds the API secret, from a request error.
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s request: %w", ue.Op, ue.Err)
	}
	return err
}

var _ provider.HealthChecker = (*Provider)(nil)
