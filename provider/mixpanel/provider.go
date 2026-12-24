package mixpanel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/dejanradmanovic/event-spec/hooks"
	"github.com/dejanradmanovic/event-spec/provider"
)

const (
	defaultBatchSize = 100
	// maxBatchSize is the most events or profile updates Mixpanel takes in one request.
	maxBatchSize    = 2000
	maxResponseBody = 1 << 20
)

// Provider sends analytics calls to Mixpanel.
//
// Capabilities: Track, Identify and Group. Page and Alias return
// provider.ErrUnsupportedOperation: Mixpanel has no page concept, and links an anonymous
// user to an identified one through the $device_id and $user_id that every event
// carries. Every call is queued and sent in batches of up to BatchSize, at most 2000,
// one request per Mixpanel API.
//
// With APITrack every request is a form post with the token in its body, as Mixpanel's
// client SDKs send; with APIImport every request is JSON, and events are authenticated.
type Provider struct {
	token       string
	host        string // for error messages
	api         API
	eventsURL   string
	engageURL   string
	groupsURL   string
	eventsAuth  string
	groupKey    string
	batchSize   int
	transport   *provider.Transport
	queue       *provider.Queue
	rateLimiter *provider.RateLimiter
}

// New validates cfg, reads the secrets and starts the provider.
func New(cfg Config) (*Provider, error) {
	p, err := build(cfg)
	if err != nil {
		return nil, fmt.Errorf("mixpanel: %w", err)
	}
	p.queue = provider.NewQueue(cfg.ProviderConfig, p.flushBatch)
	return p, nil
}

func build(cfg Config) (*Provider, error) {
	token, err := provider.ResolveSecret(cfg.APIKey, cfg.SecretType)
	if err != nil {
		return nil, fmt.Errorf("api_key: %w", err)
	}
	if token == "" {
		return nil, errors.New("api_key is required: the Mixpanel project token")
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
		return nil, errors.New("host: credentials don't go in the host; set api_key or the service account")
	case u.RawQuery != "":
		return nil, errors.New("host: want a URL without a query")
	}
	host = strings.TrimRight(u.Scheme+"://"+u.Host+u.EscapedPath(), "/")

	api := cfg.API
	switch api {
	case "":
		api = APITrack
		if cfg.ServiceAccount != nil {
			api = APIImport
		}
	case APITrack:
		if cfg.ServiceAccount != nil {
			// A browser would carry the secret, and /track doesn't take it.
			return nil, errors.New("service account: it authenticates /import; set API to import")
		}
	case APIImport:
	default:
		return nil, fmt.Errorf("api: want %s or %s, got %q", APITrack, APIImport, cfg.API)
	}

	// /track and the profile APIs take ip=1 to place the update at the request's address:
	// in a browser, the user's.
	query := "?ip=1&verbose=1"
	eventsURL := host + "/track" + query
	eventsAuth := ""
	if api == APIImport {
		query = "?verbose=1"
		eventsURL = host + "/import?strict=1"
		eventsAuth = basicAuth(token, "")
	}
	if sa := cfg.ServiceAccount; sa != nil {
		secret, err := provider.ResolveSecret(sa.Secret, cfg.SecretType)
		if err != nil {
			return nil, fmt.Errorf("service account secret: %w", err)
		}
		switch {
		case sa.Username == "":
			return nil, errors.New("service account: the username is required")
		case secret == "":
			return nil, errors.New("service account: the secret is required")
		case sa.ProjectID == "":
			return nil, errors.New("service account: the project ID is required")
		}
		eventsURL += "&project_id=" + url.QueryEscape(sa.ProjectID)
		eventsAuth = basicAuth(sa.Username, secret)
	}

	groupKey := strings.TrimSpace(cfg.GroupKey)
	if groupKey == "" {
		groupKey = DefaultGroupKey
	}
	batchSize := cfg.BatchSize
	if batchSize <= 0 {
		batchSize = defaultBatchSize
	}

	p := &Provider{
		token:       token,
		host:        host,
		api:         api,
		eventsURL:   eventsURL,
		engageURL:   host + "/engage" + query,
		groupsURL:   host + "/groups" + query,
		eventsAuth:  eventsAuth,
		groupKey:    groupKey,
		batchSize:   min(batchSize, maxBatchSize),
		rateLimiter: provider.NewRateLimiter(cfg.RateLimitConfig),
	}
	if p.transport, err = provider.NewTransport(cfg.ProviderConfig); err != nil {
		return nil, err
	}
	// A redirect would send the credentials wherever the response points.
	p.transport.DisableRedirects()
	return p, nil
}

func basicAuth(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// Metadata returns the provider's identity and capabilities.
func (p *Provider) Metadata() provider.ProviderMetadata {
	return provider.ProviderMetadata{
		Name:    "mixpanel",
		Version: version,
		Capabilities: provider.ProviderCapabilities{
			Track: true, Identify: true, Group: true, Page: false, Alias: false,
		},
	}
}

// Hooks returns no provider-level hooks.
func (p *Provider) Hooks() []hooks.Hook { return nil }

// Track queues a track call as a Mixpanel event of the same name.
func (p *Provider) Track(ctx context.Context, msg provider.TrackMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "track", Track: &msg})
}

// Identify queues an identify call, which sets the traits on the user's profile.
func (p *Provider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "identify", Identify: &msg})
}

// Group queues a group call, which sets the traits on the group's profile and, with a
// user ID, adds the group to the user's profile.
func (p *Provider) Group(ctx context.Context, msg provider.GroupMessage) error {
	return p.enqueue(ctx, provider.QueuedMessage{Op: "group", Group: &msg})
}

// Page returns provider.ErrUnsupportedOperation: Mixpanel has no page concept.
func (p *Provider) Page(context.Context, provider.PageMessage) error {
	return provider.ErrUnsupportedOperation
}

// Alias returns provider.ErrUnsupportedOperation: Mixpanel links an anonymous user to an
// identified one through the $device_id and $user_id that every event carries.
func (p *Provider) Alias(context.Context, provider.AliasMessage) error {
	return provider.ErrUnsupportedOperation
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

// Ping implements provider.HealthChecker: any HTTP response from the host means Mixpanel
// is reachable; only a network error is returned.
func (p *Provider) Ping(ctx context.Context) error {
	target, err := p.transport.RewriteURL(p.host + "/" + string(p.api))
	if err != nil {
		return fmt.Errorf("mixpanel: ping: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return fmt.Errorf("mixpanel: ping: %w", err)
	}
	resp, err := p.transport.Do(ctx, req, nil)
	if err != nil {
		return fmt.Errorf("mixpanel: ping %s: %w", p.host, err)
	}
	_ = resp.Body.Close()
	return nil
}

// flushBatch sends the queued calls: events to /track or /import, user profile updates
// to /engage and group profile updates to /groups, each in requests of up to BatchSize
// and in call order. Every request is attempted; the errors are joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	m := mapBatch(batch, p.token, p.groupKey, p.api)
	var errs []error
	for start := 0; start < len(m.events); start += p.batchSize {
		chunk := m.events[start:min(start+p.batchSize, len(m.events))]
		if p.api == APITrack {
			errs = append(errs, sendVerbose(ctx, p, "events", p.eventsURL, chunk))
		} else {
			errs = append(errs, p.sendEvents(ctx, chunk))
		}
	}
	for start := 0; start < len(m.profiles); start += p.batchSize {
		errs = append(errs, sendVerbose(ctx, p, "user profiles", p.engageURL, m.profiles[start:min(start+p.batchSize, len(m.profiles))]))
	}
	for start := 0; start < len(m.groups); start += p.batchSize {
		chunk := m.groups[start:min(start+p.batchSize, len(m.groups))]
		errs = append(errs, sendVerbose(ctx, p, "group profiles", p.groupsURL, chunk))
	}
	return errors.Join(errs...)
}

// sendEvents sends events to /import. With strict validation Mixpanel stores the valid
// events of a batch and reports the others, which are not sent again: they would fail
// the same way.
func (p *Provider) sendEvents(ctx context.Context, events []importEvent) error {
	body, err := p.body(events)
	if err != nil {
		return err
	}
	label := "import to " + p.host
	status, respBody, err := p.post(ctx, label, p.eventsURL, p.eventsAuth, body)
	if err != nil {
		return err
	}
	if status >= 200 && status <= 299 {
		return nil
	}
	if status == http.StatusBadRequest {
		var resp struct {
			FailedRecords []struct {
				Field   string `json:"field"`
				Message string `json:"message"`
			} `json:"failed_records"`
		}
		if json.Unmarshal(respBody, &resp) == nil && len(resp.FailedRecords) > 0 {
			reasons := map[string]bool{}
			for _, r := range resp.FailedRecords {
				reason := r.Message
				if r.Field != "" {
					reason = r.Field + ": " + r.Message
				}
				reasons[reason] = true
			}
			return fmt.Errorf("mixpanel: Mixpanel rejected %d of %d events: %s",
				len(resp.FailedRecords), len(events), sortedKeys(reasons))
		}
	}
	return p.statusError(label, status)
}

// sendVerbose sends /track events, or user or group profile updates. Mixpanel answers
// 200 either way, and says in the body whether it took them.
func sendVerbose[T any](ctx context.Context, p *Provider, what, endpoint string, updates []T) error {
	body, err := p.body(updates)
	if err != nil {
		return err
	}
	label := what + " to " + p.host
	status, respBody, err := p.post(ctx, label, endpoint, "", body)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return p.statusError(label, status)
	}
	var resp struct {
		Status int    `json:"status"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(respBody, &resp) != nil {
		return fmt.Errorf("mixpanel: %s: unexpected response; check that Host is a Mixpanel API host", label)
	}
	if resp.Status != 1 {
		noun := "updates"
		if what == "events" {
			noun = "events"
		}
		return fmt.Errorf("mixpanel: %s: Mixpanel rejected the %s: %s", label, noun, resp.Error)
	}
	return nil
}

// post sends body with the transport's retries, and returns the final status and body.
func (p *Provider) post(ctx context.Context, label, endpoint, auth string, body []byte) (status int, respBody []byte, err error) {
	if werr := p.rateLimiter.Wait(ctx); werr != nil {
		return 0, nil, werr
	}
	target, err := p.transport.RewriteURL(endpoint)
	if err != nil {
		return 0, nil, fmt.Errorf("mixpanel: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, http.NoBody)
	if err != nil {
		return 0, nil, fmt.Errorf("mixpanel: build request: %w", err)
	}
	contentType := "application/json"
	if p.api == APITrack {
		contentType = "application/x-www-form-urlencoded"
	}
	req.Header.Set("Content-Type", contentType)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := p.transport.Do(ctx, req, body)
	if err != nil {
		return 0, nil, fmt.Errorf("mixpanel: %s: %w", label, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if respBody, err = io.ReadAll(io.LimitReader(resp.Body, maxResponseBody)); err != nil {
		return 0, nil, fmt.Errorf("mixpanel: %s: read response: %w", label, err)
	}
	return resp.StatusCode, respBody, nil
}

func (p *Provider) statusError(label string, status int) error {
	reason := ""
	switch {
	case status == http.StatusUnauthorized:
		reason = ": Mixpanel rejected the credentials; check the project token or service account"
	case status == http.StatusForbidden:
		reason = ": Mixpanel refused the request; check that Host is the project's region " +
			"and that the service account can reach the project"
	case status == http.StatusRequestEntityTooLarge:
		reason = ": the request is too large; lower BatchSize"
	case status >= 300 && status < 400:
		reason = ": redirects are not followed"
	}
	return fmt.Errorf("mixpanel: %s: HTTP %d%s", label, status, reason)
}

// body encodes a request's items: as JSON for /import, or for /track as a form with the
// JSON in its data field, which a browser sends without a CORS preflight.
func (p *Provider) body(items any) ([]byte, error) {
	b, err := encode(items)
	if err != nil {
		return nil, fmt.Errorf("mixpanel: encode: %w", err)
	}
	if p.api == APITrack {
		b = []byte(url.Values{"data": {string(b)}}.Encode())
	}
	return b, nil
}

func sortedKeys(m map[string]bool) string {
	list := make([]string, 0, len(m))
	for k := range m {
		list = append(list, k)
	}
	sort.Strings(list)
	return strings.Join(list, "; ")
}

var _ provider.HealthChecker = (*Provider)(nil)
