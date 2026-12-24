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
type Provider struct {
	token       string
	host        string // for error messages
	importURL   string
	engageURL   string
	groupsURL   string
	importAuth  string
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

	importURL := host + "/import?strict=1"
	importAuth := basicAuth(token, "")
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
		importURL += "&project_id=" + url.QueryEscape(sa.ProjectID)
		importAuth = basicAuth(sa.Username, secret)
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
		importURL:   importURL,
		engageURL:   host + "/engage?verbose=1",
		groupsURL:   host + "/groups?verbose=1",
		importAuth:  importAuth,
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
	target, err := p.transport.RewriteURL(p.host + "/import")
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

// flushBatch sends the queued calls: events to /import, user profile updates to
// /engage and group profile updates to /groups, each in requests of up to BatchSize and
// in call order. Every request is attempted; the errors are joined.
func (p *Provider) flushBatch(ctx context.Context, batch []provider.QueuedMessage) error {
	m := mapBatch(batch, p.token, p.groupKey)
	var errs []error
	for start := 0; start < len(m.events); start += p.batchSize {
		errs = append(errs, p.sendEvents(ctx, m.events[start:min(start+p.batchSize, len(m.events))]))
	}
	for start := 0; start < len(m.profiles); start += p.batchSize {
		errs = append(errs, p.sendProfiles(ctx, "user profiles", p.engageURL, m.profiles[start:min(start+p.batchSize, len(m.profiles))]))
	}
	for start := 0; start < len(m.groups); start += p.batchSize {
		chunk := m.groups[start:min(start+p.batchSize, len(m.groups))]
		updates := make([]any, len(chunk))
		for i := range chunk {
			updates[i] = chunk[i]
		}
		errs = append(errs, p.sendProfiles(ctx, "group profiles", p.groupsURL, updates))
	}
	return errors.Join(errs...)
}

// sendEvents sends events to /import. With strict validation Mixpanel stores the valid
// events of a batch and reports the others, which are not sent again: they would fail
// the same way.
func (p *Provider) sendEvents(ctx context.Context, events []importEvent) error {
	body, err := encode(events)
	if err != nil {
		return fmt.Errorf("mixpanel: encode: %w", err)
	}
	label := "import to " + p.host
	status, respBody, err := p.post(ctx, label, p.importURL, p.importAuth, body)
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

// sendProfiles sends user or group profile updates. Mixpanel answers 200 either way, and
// says in the body whether it took them.
func (p *Provider) sendProfiles(ctx context.Context, what, endpoint string, updates []any) error {
	body, err := encode(updates)
	if err != nil {
		return fmt.Errorf("mixpanel: encode: %w", err)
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
		return fmt.Errorf("mixpanel: %s: Mixpanel rejected the updates: %s", label, resp.Error)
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
	req.Header.Set("Content-Type", "application/json")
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

func sortedKeys(m map[string]bool) string {
	list := make([]string, 0, len(m))
	for k := range m {
		list = append(list, k)
	}
	sort.Strings(list)
	return strings.Join(list, "; ")
}

var _ provider.HealthChecker = (*Provider)(nil)
