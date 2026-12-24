package generichttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
)

// maxRefreshMargin is how long before a token expires it is refreshed, unless a tenth of
// the token's lifetime is shorter.
const maxRefreshMargin = 60 * time.Second

// tokenCache holds one access token and refreshes it: before it expires, and when an
// endpoint rejects it. Only one fetch runs at a time; callers that need a token meanwhile
// wait for it.
type tokenCache struct {
	fetch TokenSource
	now   func() time.Time

	mu        sync.Mutex
	token     string
	refreshAt time.Time // zero: use until rejected
	inflight  *tokenCall
}

type tokenCall struct {
	done  chan struct{}
	token string
	err   error
}

func newTokenCache(fetch TokenSource) *tokenCache {
	return &tokenCache{fetch: fetch, now: time.Now}
}

// get returns a valid token, fetching one when there is none or it is due for refresh.
func (c *tokenCache) get(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && (c.refreshAt.IsZero() || c.now().Before(c.refreshAt)) {
		t := c.token
		c.mu.Unlock()
		return t, nil
	}
	call := c.inflight
	if call == nil {
		call = &tokenCall{done: make(chan struct{})}
		c.inflight = call
		// The fetch outlives the caller that started it: other callers wait for it too.
		go c.run(context.WithoutCancel(ctx), call)
	}
	c.mu.Unlock()

	select {
	case <-call.done:
		return call.token, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (c *tokenCache) run(ctx context.Context, call *tokenCall) {
	start := c.now()
	tok, err := c.fetch(ctx)
	if err == nil && tok.AccessToken == "" {
		err = errors.New("the token source returned an empty access token")
	}
	c.mu.Lock()
	if err == nil {
		c.token = tok.AccessToken
		c.refreshAt = refreshTime(start, tok.Expiry)
	}
	c.inflight = nil
	c.mu.Unlock()
	call.token, call.err = tok.AccessToken, err
	close(call.done)
}

// invalidate drops the token if it is still the one an endpoint rejected, so concurrent
// rejections of the same token cause one refresh.
func (c *tokenCache) invalidate(rejected string) {
	c.mu.Lock()
	if c.token == rejected {
		c.token = ""
	}
	c.mu.Unlock()
}

// refreshTime is when a token obtained at start and expiring at expiry is refreshed.
func refreshTime(start, expiry time.Time) time.Time {
	if expiry.IsZero() {
		return time.Time{}
	}
	margin := expiry.Sub(start) / 10
	if margin > maxRefreshMargin {
		margin = maxRefreshMargin
	}
	return expiry.Add(-margin)
}

// oauth2Source fetches tokens from an OAuth 2.0 token endpoint.
type oauth2Source struct {
	cfg       OAuth2
	tokenURL  *url.URL
	transport *provider.Transport

	mu           sync.Mutex
	refreshToken string
}

func (s *oauth2Source) token(ctx context.Context) (Token, error) {
	form := url.Values{}
	grant := s.cfg.GrantType
	form.Set("grant_type", string(grant))
	s.mu.Lock()
	if grant == GrantRefreshToken {
		form.Set("refresh_token", s.refreshToken)
	}
	s.mu.Unlock()
	if len(s.cfg.Scopes) > 0 {
		form.Set("scope", strings.Join(s.cfg.Scopes, " "))
	}
	for k, v := range s.cfg.Params {
		form.Set(k, v)
	}
	basic := s.cfg.ClientSecret != "" && s.cfg.ClientAuth != ClientAuthPost
	if !basic {
		form.Set("client_id", s.cfg.ClientID)
		if s.cfg.ClientSecret != "" {
			form.Set("client_secret", s.cfg.ClientSecret)
		}
	}
	body := []byte(form.Encode())

	effective, err := s.transport.RewriteURL(s.tokenURL.String())
	if err != nil {
		return Token{}, fmt.Errorf("token endpoint: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, effective, http.NoBody)
	if err != nil {
		return Token{}, fmt.Errorf("token endpoint: build request: %w", safeErr(err))
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		// RFC 6749 section 2.3.1: the credentials are form-encoded before Basic encoding.
		req.SetBasicAuth(url.QueryEscape(s.cfg.ClientID), url.QueryEscape(s.cfg.ClientSecret))
	}

	start := time.Now()
	resp, err := s.transport.Do(ctx, req, body)
	if err != nil {
		return Token{}, fmt.Errorf("token endpoint %s: %w", redacted(s.tokenURL), safeErr(err))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Token{}, fmt.Errorf("token endpoint %s: read response: %w", redacted(s.tokenURL), safeErr(err))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("token endpoint %s: %s", redacted(s.tokenURL), tokenError(resp.StatusCode, raw))
	}

	var tr struct {
		AccessToken  string          `json:"access_token"`
		TokenType    string          `json:"token_type"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
		RefreshToken string          `json:"refresh_token"`
	}
	if err := json.Unmarshal(raw, &tr); err != nil {
		return Token{}, fmt.Errorf("token endpoint %s: the response is not a JSON token response", redacted(s.tokenURL))
	}
	if tr.AccessToken == "" {
		return Token{}, fmt.Errorf("token endpoint %s: the response has no access_token", redacted(s.tokenURL))
	}
	if tr.TokenType != "" && !strings.EqualFold(tr.TokenType, "bearer") {
		return Token{}, fmt.Errorf("token endpoint %s: token_type %q is not supported; want Bearer", redacted(s.tokenURL), tr.TokenType)
	}
	tok := Token{AccessToken: tr.AccessToken}
	if secs, ok := expiresIn(tr.ExpiresIn); ok && secs > 0 {
		tok.Expiry = start.Add(time.Duration(secs * float64(time.Second)))
	}
	if tr.RefreshToken != "" {
		s.mu.Lock()
		rotated := tr.RefreshToken != s.refreshToken
		s.refreshToken = tr.RefreshToken
		s.mu.Unlock()
		if rotated && s.cfg.OnRefreshToken != nil {
			s.cfg.OnRefreshToken(tr.RefreshToken)
		}
	}
	return tok, nil
}

// expiresIn reads expires_in, which some servers send as a string.
func expiresIn(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

// tokenError describes a failed token response by its status and its RFC 6749 error
// code and description, which carry no secrets.
func tokenError(status int, body []byte) string {
	var e struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	msg := fmt.Sprintf("HTTP %d", status)
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		msg += ": " + e.Error
		if e.Description != "" {
			msg += " (" + e.Description + ")"
		}
	}
	return msg
}

// safeErr removes the request URL, which can carry credentials or query secrets, from
// an error returned by the HTTP client.
func safeErr(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return fmt.Errorf("%s: %w", uerr.Op, uerr.Err)
	}
	return err
}
