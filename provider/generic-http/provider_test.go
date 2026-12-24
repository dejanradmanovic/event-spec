package generichttp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
)

// request is one request a test server received.
type request struct {
	Method string
	Path   string
	Query  string
	Header http.Header
	Body   string
}

// recorder is a local HTTP server that records requests and answers with the statuses
// queued in replies, then 200.
type recorder struct {
	*httptest.Server
	mu      sync.Mutex
	reqs    []request
	replies []int
}

func newRecorder(t *testing.T, replies ...int) *recorder {
	t.Helper()
	r := &recorder{replies: replies}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, request{req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Clone(), string(b)})
		status := http.StatusOK
		if len(r.replies) > 0 {
			status, r.replies = r.replies[0], r.replies[1:]
		}
		r.mu.Unlock()
		if status >= 300 && status < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) requests() []request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]request(nil), r.reqs...)
}

func fastConfig(base string) generichttp.Config {
	return generichttp.Config{
		ProviderConfig: provider.ProviderConfig{
			FlushInterval: time.Hour,
			RetryConfig:   provider.RetryConfig{InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond},
		},
		BaseURL: base,
	}
}

func newProvider(t *testing.T, cfg generichttp.Config) *generichttp.Provider {
	t.Helper()
	p, err := generichttp.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

var ts = time.Date(2026, 1, 1, 12, 0, 0, 123_000_000, time.UTC)

func track(name string) provider.TrackMessage {
	return provider.TrackMessage{MessageID: "m-" + name, Timestamp: ts, EventName: name, UserID: "u1"}
}

func decode(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	auth := func() *generichttp.OAuth2 {
		return &generichttp.OAuth2{TokenURL: "https://auth.example.com/token", ClientID: "id"}
	}
	cases := []struct {
		name string
		edit func(*generichttp.Config)
		want string
	}{
		{"no base_url", func(c *generichttp.Config) { c.BaseURL = "" }, "base_url is required"},
		{"relative base_url", func(c *generichttp.Config) { c.BaseURL = "collector/api" }, "base_url: want an absolute"},
		{"ftp base_url", func(c *generichttp.Config) { c.BaseURL = "ftp://example.com" }, "base_url: want an absolute"},
		{"bad endpoint", func(c *generichttp.Config) { c.Endpoints.Track = "ftp://x/y" }, "endpoints.track"},
		{"bad absolute endpoint", func(c *generichttp.Config) { c.Endpoints.Page = "https://" }, "endpoints.page"},
		{"method", func(c *generichttp.Config) { c.Method = "PATCH" }, "method: want POST or PUT"},
		{"header name", func(c *generichttp.Config) { c.Headers = map[string]string{"X Bad": "1"} }, "not a valid header name"},
		{"header value", func(c *generichttp.Config) { c.Headers = map[string]string{"X-A": "a\r\nb"} }, "line break"},
		{"content-type header", func(c *generichttp.Config) { c.Headers = map[string]string{"content-type": "text/plain"} }, "Content-Type"},
		{"authorization with api_key", func(c *generichttp.Config) {
			c.APIKey = "k"
			c.Headers = map[string]string{"Authorization": "Basic x"}
		}, "Authorization can't be set"},
		{"api_key with auth", func(c *generichttp.Config) { c.APIKey = "k"; c.Auth = auth() }, "only one of"},
		{"auth with token source", func(c *generichttp.Config) {
			c.Auth = auth()
			c.TokenSource = func(context.Context) (generichttp.Token, error) { return generichttp.Token{}, nil }
		}, "only one of"},
		{"no token_url", func(c *generichttp.Config) { a := auth(); a.TokenURL = ""; c.Auth = a }, "auth: token_url is required"},
		{"no client_id", func(c *generichttp.Config) { a := auth(); a.ClientID = ""; c.Auth = a }, "client_id is required"},
		{"grant", func(c *generichttp.Config) { a := auth(); a.GrantType = "password"; c.Auth = a }, "grant_type"},
		{"client_auth", func(c *generichttp.Config) { a := auth(); a.ClientAuth = "jwt"; c.Auth = a }, "client_auth"},
		{"refresh grant without token", func(c *generichttp.Config) {
			a := auth()
			a.GrantType = generichttp.GrantRefreshToken
			c.Auth = a
		}, "refresh_token is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fastConfig("https://collector.example.com")
			tc.edit(&cfg)
			_, err := generichttp.New(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestEndpointsResolve(t *testing.T) {
	rec := newRecorder(t)
	other := newRecorder(t)
	cfg := fastConfig(rec.URL + "/api?tenant=acme")
	cfg.Endpoints = generichttp.Endpoints{
		Track:    "/v1/track/custom",
		Identify: "people?v=2",
		Alias:    other.URL + "/merge",
	}
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	_ = p.Identify(ctx, provider.IdentifyMessage{UserID: "u1", Timestamp: ts})
	_ = p.Group(ctx, provider.GroupMessage{UserID: "u1", GroupID: "g1", Timestamp: ts})
	_ = p.Page(ctx, provider.PageMessage{UserID: "u1", Name: "Home", Timestamp: ts})
	_ = p.Alias(ctx, provider.AliasMessage{UserID: "u2", PreviousID: "u1", Timestamp: ts})
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rec.requests() {
		got = append(got, r.Path+"?"+r.Query)
	}
	want := []string{
		"/api/v1/track/custom?tenant=acme",
		"/api/people?tenant=acme&v=2",
		"/api/group?tenant=acme",
		"/api/page?tenant=acme",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("requests = %v, want %v", got, want)
	}
	if o := other.requests(); len(o) != 1 || o[0].Path != "/merge" || o[0].Query != "" {
		t.Errorf("alias requests = %+v, want one to /merge", o)
	}
}

func TestFlushSendsOneRequestPerOperation(t *testing.T) {
	rec := newRecorder(t)
	cfg := fastConfig(rec.URL)
	cfg.BatchSize = 2
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Identify(ctx, provider.IdentifyMessage{UserID: "u1", Timestamp: ts})
	for _, n := range []string{"A", "B", "C"} {
		_ = p.Track(ctx, track(n))
	}
	_ = p.Identify(ctx, provider.IdentifyMessage{UserID: "u2", Timestamp: ts})
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// Filling a batch starts a background flush, which takes whatever is queued at that
	// moment, so how the calls split into requests depends on timing. What holds every
	// time: each request carries one operation and at most BatchSize events, and every
	// event arrives once, in order. The exact grouping for one flush is pinned by the
	// flush_several_operations case in wire_golden_test.go.
	var tracks, identifies []string
	for _, r := range rec.requests() {
		batch := decode(t, r.Body)["batch"].([]any)
		if len(batch) == 0 || len(batch) > cfg.BatchSize {
			t.Errorf("%s request holds %d events, want 1 to %d", r.Path, len(batch), cfg.BatchSize)
		}
		for _, ev := range batch {
			e := ev.(map[string]any)
			if typ := e["type"]; "/"+typ.(string) != r.Path {
				t.Errorf("event type %v sent to %s", typ, r.Path)
			}
			switch r.Path {
			case "/track":
				tracks = append(tracks, e["event_name"].(string))
			case "/identify":
				identifies = append(identifies, e["user_id"].(string))
			}
		}
	}
	if got, want := fmt.Sprint(tracks), "[A B C]"; got != want {
		t.Errorf("tracks = %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(identifies), "[u1 u2]"; got != want {
		t.Errorf("identifies = %s, want %s", got, want)
	}
}

func TestSingleEventSendsBareObjects(t *testing.T) {
	rec := newRecorder(t)
	cfg := fastConfig(rec.URL)
	cfg.SingleEvent = true
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	_ = p.Track(ctx, track("B"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := rec.requests()
	if len(reqs) != 2 {
		t.Fatalf("got %d requests, want 2", len(reqs))
	}
	for i, name := range []string{"A", "B"} {
		ev := decode(t, reqs[i].Body)
		if ev["event_name"] != name || ev["type"] != "track" || ev["batch"] != nil {
			t.Errorf("request %d body = %s", i, reqs[i].Body)
		}
	}
}

func TestMethodHeadersAndAPIKey(t *testing.T) {
	rec := newRecorder(t)
	t.Setenv("GENERIC_HTTP_TEST_KEY", "s3cret")
	cfg := fastConfig(rec.URL)
	cfg.Method = "put"
	cfg.APIKey = "${GENERIC_HTTP_TEST_KEY}"
	cfg.SecretType = provider.SecretEnvVar
	cfg.Headers = map[string]string{"X-Tenant": "acme"}
	p := newProvider(t, cfg)
	_ = p.Track(context.Background(), track("A"))
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := rec.requests()[0]
	if r.Method != http.MethodPut {
		t.Errorf("method = %s, want PUT", r.Method)
	}
	for k, want := range map[string]string{
		"Authorization": "s3cret", "X-Tenant": "acme", "Content-Type": "application/json",
	} {
		if got := r.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestRetriesKeepMessageID(t *testing.T) {
	rec := newRecorder(t, http.StatusServiceUnavailable, http.StatusTooManyRequests)
	p := newProvider(t, fastConfig(rec.URL))
	_ = p.Track(context.Background(), track("A"))
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	reqs := rec.requests()
	if len(reqs) != 3 {
		t.Fatalf("got %d attempts, want 3", len(reqs))
	}
	for _, r := range reqs {
		if r.Body != reqs[0].Body {
			t.Errorf("retried body differs: %s", r.Body)
		}
	}
}

func TestClientErrorsAndRedirectsFailWithoutRetry(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusFound} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			rec := newRecorder(t, status)
			p := newProvider(t, fastConfig(rec.URL))
			_ = p.Track(context.Background(), track("A"))
			err := p.Flush(context.Background())
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status)) {
				t.Fatalf("err = %v, want HTTP %d", err, status)
			}
			if reqs := rec.requests(); len(reqs) != 1 {
				t.Errorf("got %d requests, want 1 (no retry, no redirect)", len(reqs))
			}
		})
	}
}

// tokenServer is a local OAuth 2.0 token endpoint.
type tokenServer struct {
	*httptest.Server
	mu        sync.Mutex
	forms     []url.Values
	basic     []string
	expiresIn int
	rotate    bool
	replies   []int
	issued    int
}

func newTokenServer(t *testing.T, expiresIn int) *tokenServer {
	t.Helper()
	s := &tokenServer{expiresIn: expiresIn}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.forms = append(s.forms, r.PostForm)
		user, pass, _ := r.BasicAuth()
		s.basic = append(s.basic, user+":"+pass)
		if len(s.replies) > 0 {
			status := s.replies[0]
			s.replies = s.replies[1:]
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"try again"}`)
			return
		}
		s.issued++
		resp := map[string]any{"access_token": fmt.Sprintf("tok-%d", s.issued), "token_type": "bearer"}
		if s.expiresIn > 0 {
			resp["expires_in"] = s.expiresIn
		}
		if s.rotate {
			resp["refresh_token"] = fmt.Sprintf("rt-%d", s.issued)
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *tokenServer) requests() ([]url.Values, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]url.Values(nil), s.forms...), append([]string(nil), s.basic...)
}

func authHeaders(rec *recorder) []string {
	var out []string
	for _, r := range rec.requests() {
		out = append(out, r.Header.Get("Authorization"))
	}
	return out
}

func TestClientCredentialsTokenIsCached(t *testing.T) {
	tok := newTokenServer(t, 3600)
	rec := newRecorder(t)
	cfg := fastConfig(rec.URL)
	cfg.Auth = &generichttp.OAuth2{
		TokenURL: tok.URL, ClientID: "my id", ClientSecret: "sec&ret",
		Scopes: []string{"events:write", "events:read"}, Params: map[string]string{"audience": "collector"},
	}
	p := newProvider(t, cfg)
	ctx := context.Background()
	for _, n := range []string{"A", "B"} {
		_ = p.Track(ctx, track(n))
		if err := p.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	forms, basic := tok.requests()
	if len(forms) != 1 {
		t.Fatalf("token requests = %d, want 1", len(forms))
	}
	f := forms[0]
	if f.Get("grant_type") != "client_credentials" || f.Get("scope") != "events:write events:read" ||
		f.Get("audience") != "collector" || f.Has("client_secret") {
		t.Errorf("token form = %v", f)
	}
	// Basic credentials are form-encoded first (RFC 6749 section 2.3.1).
	if basic[0] != "my+id:sec%26ret" {
		t.Errorf("basic = %q", basic[0])
	}
	if got := authHeaders(rec); fmt.Sprint(got) != "[Bearer tok-1 Bearer tok-1]" {
		t.Errorf("authorization = %v", got)
	}
}

func TestClientAuthPostSendsCredentialsInForm(t *testing.T) {
	tok := newTokenServer(t, 3600)
	rec := newRecorder(t)
	cfg := fastConfig(rec.URL)
	cfg.Auth = &generichttp.OAuth2{TokenURL: tok.URL, ClientID: "id", ClientSecret: "secret", ClientAuth: generichttp.ClientAuthPost}
	p := newProvider(t, cfg)
	_ = p.Track(context.Background(), track("A"))
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	forms, basic := tok.requests()
	if forms[0].Get("client_id") != "id" || forms[0].Get("client_secret") != "secret" || basic[0] != ":" {
		t.Errorf("form = %v, basic = %q", forms[0], basic[0])
	}
}

func TestUnauthorizedRefreshesAndResendsOnce(t *testing.T) {
	tok := newTokenServer(t, 0) // no expires_in: used until rejected
	rec := newRecorder(t, http.StatusUnauthorized, http.StatusUnauthorized, http.StatusUnauthorized)
	cfg := fastConfig(rec.URL)
	cfg.Auth = &generichttp.OAuth2{TokenURL: tok.URL, ClientID: "id", ClientSecret: "secret"}
	p := newProvider(t, cfg)
	ctx := context.Background()

	_ = p.Track(ctx, track("A"))
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("err = %v, want HTTP 401 after one resend", err)
	}
	if got := authHeaders(rec); fmt.Sprint(got) != "[Bearer tok-1 Bearer tok-2]" {
		t.Errorf("authorization = %v", got)
	}

	// The next call refreshes once more, then succeeds.
	_ = p.Track(ctx, track("B"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := authHeaders(rec); fmt.Sprint(got) != "[Bearer tok-1 Bearer tok-2 Bearer tok-3 Bearer tok-4]" {
		t.Errorf("authorization = %v", got)
	}
}

func TestExpiringTokenIsRefreshedBeforeExpiry(t *testing.T) {
	tok := newTokenServer(t, 1) // refreshed a tenth of a second early
	rec := newRecorder(t)
	cfg := fastConfig(rec.URL)
	cfg.Auth = &generichttp.OAuth2{TokenURL: tok.URL, ClientID: "id"}
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	_ = p.Flush(ctx)
	time.Sleep(950 * time.Millisecond)
	_ = p.Track(ctx, track("B"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := authHeaders(rec); fmt.Sprint(got) != "[Bearer tok-1 Bearer tok-2]" {
		t.Errorf("authorization = %v", got)
	}
	// Without a client secret, client_id goes in the form.
	if forms, _ := tok.requests(); forms[0].Get("client_id") != "id" {
		t.Errorf("form = %v", forms[0])
	}
}

func TestRefreshTokenGrantRotates(t *testing.T) {
	tok := newTokenServer(t, 0)
	tok.rotate = true
	rec := newRecorder(t, http.StatusUnauthorized)
	var stored []string
	cfg := fastConfig(rec.URL)
	cfg.Auth = &generichttp.OAuth2{
		TokenURL: tok.URL, GrantType: generichttp.GrantRefreshToken, ClientID: "id", RefreshToken: "rt-0",
		OnRefreshToken: func(rt string) { stored = append(stored, rt) },
	}
	p := newProvider(t, cfg)
	_ = p.Track(context.Background(), track("A"))
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	forms, _ := tok.requests()
	if len(forms) != 2 || forms[0].Get("refresh_token") != "rt-0" || forms[1].Get("refresh_token") != "rt-1" {
		t.Errorf("token forms = %v", forms)
	}
	if fmt.Sprint(stored) != "[rt-1 rt-2]" {
		t.Errorf("stored refresh tokens = %v", stored)
	}
}

func TestTokenEndpointFailures(t *testing.T) {
	t.Run("5xx is retried", func(t *testing.T) {
		tok := newTokenServer(t, 3600)
		tok.replies = []int{http.StatusServiceUnavailable}
		rec := newRecorder(t)
		cfg := fastConfig(rec.URL)
		cfg.Auth = &generichttp.OAuth2{TokenURL: tok.URL, ClientID: "id", ClientSecret: "secret"}
		p := newProvider(t, cfg)
		_ = p.Track(context.Background(), track("A"))
		if err := p.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("4xx fails the request", func(t *testing.T) {
		tok := newTokenServer(t, 3600)
		tok.replies = []int{http.StatusBadRequest}
		rec := newRecorder(t)
		cfg := fastConfig(rec.URL)
		cfg.Auth = &generichttp.OAuth2{TokenURL: tok.URL, ClientID: "id", ClientSecret: "very-secret"}
		p := newProvider(t, cfg)
		_ = p.Track(context.Background(), track("A"))
		err := p.Flush(context.Background())
		if err == nil || !strings.Contains(err.Error(), "invalid_grant") {
			t.Fatalf("err = %v, want invalid_grant", err)
		}
		if strings.Contains(err.Error(), "very-secret") {
			t.Errorf("error leaks the secret: %v", err)
		}
		if len(rec.requests()) != 0 {
			t.Error("the event was sent without a token")
		}
	})
}

func TestTokenSourceIsCalledAgainAfter401(t *testing.T) {
	rec := newRecorder(t, http.StatusUnauthorized)
	var calls atomic.Int32
	cfg := fastConfig(rec.URL)
	cfg.TokenSource = func(context.Context) (generichttp.Token, error) {
		n := calls.Add(1)
		return generichttp.Token{AccessToken: fmt.Sprintf("src-%d", n), Expiry: time.Now().Add(time.Hour)}, nil
	}
	p := newProvider(t, cfg)
	for _, n := range []string{"A", "B"} {
		_ = p.Track(context.Background(), track(n))
		if err := p.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := authHeaders(rec); fmt.Sprint(got) != "[Bearer src-1 Bearer src-2 Bearer src-2]" {
		t.Errorf("authorization = %v", got)
	}

	failing := fastConfig(rec.URL)
	failing.TokenSource = func(context.Context) (generichttp.Token, error) { return generichttp.Token{}, errors.New("vault down") }
	p2 := newProvider(t, failing)
	_ = p2.Track(context.Background(), track("C"))
	if err := p2.Flush(context.Background()); err == nil || !strings.Contains(err.Error(), "vault down") {
		t.Errorf("err = %v, want the token source's error", err)
	}
}

func TestReverseProxyCoversEndpointsAndTokenEndpoint(t *testing.T) {
	proxy := newRecorder(t)
	cfg := fastConfig("https://collector.invalid/api")
	cfg.ProxyMode = provider.ProxyReverseProxy
	cfg.ProxyURL = proxy.URL + "/relay"
	cfg.Auth = &generichttp.OAuth2{TokenURL: "https://auth.invalid/oauth/token", ClientID: "id"}
	// The proxy answers the token request with 200 and no JSON token, so only check
	// that it went through the proxy.
	p := newProvider(t, cfg)
	_ = p.Track(context.Background(), track("A"))
	_ = p.Flush(context.Background())
	reqs := proxy.requests()
	if len(reqs) == 0 || reqs[0].Path != "/relay/oauth/token" {
		t.Fatalf("proxy requests = %+v, want the token request first", reqs)
	}

	cfg.Auth = nil
	p2 := newProvider(t, cfg)
	_ = p2.Track(context.Background(), track("B"))
	if err := p2.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	reqs = proxy.requests()
	if last := reqs[len(reqs)-1]; last.Path != "/relay/api/track" {
		t.Errorf("track went to %s, want /relay/api/track", last.Path)
	}
}

func TestSecretsAreRedacted(t *testing.T) {
	cfg := generichttp.Config{
		ProviderConfig: provider.ProviderConfig{APIKey: "key-secret"},
		BaseURL:        "https://user:url-secret@collector.example.com/api?token=query-secret",
		Endpoints:      generichttp.Endpoints{Track: "/t?sig=endpoint-secret"},
		Headers:        map[string]string{"X-Api-Token": "header-secret"},
		Auth: &generichttp.OAuth2{
			TokenURL: "https://auth.example.com/token", ClientID: "id",
			ClientSecret: "client-secret", RefreshToken: "refresh-secret",
			Params: map[string]string{"assertion": "param-secret"},
		},
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		out := fmt.Sprintf(verb, cfg) + fmt.Sprintf(verb, cfg.Auth)
		for _, secret := range []string{"key-secret", "url-secret", "query-secret", "endpoint-secret", "header-secret", "client-secret", "refresh-secret", "param-secret"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s leaks %s: %s", verb, secret, out)
			}
		}
	}

	// A failed request's error names the endpoint without its credentials or query.
	rec := newRecorder(t, http.StatusBadRequest)
	u, _ := url.Parse(rec.URL)
	c := fastConfig(fmt.Sprintf("http://user:url-secret@%s/api?token=query-secret", u.Host))
	p := newProvider(t, c)
	_ = p.Track(context.Background(), track("A"))
	err := p.Flush(context.Background())
	if err == nil || strings.Contains(err.Error(), "url-secret") || strings.Contains(err.Error(), "query-secret") {
		t.Errorf("err = %v", err)
	}
	_, err = generichttp.New(generichttp.Config{BaseURL: "gopher://user:url-secret@x"})
	if err == nil || strings.Contains(err.Error(), "url-secret") {
		t.Errorf("validation err = %v", err)
	}
}

func TestPingAndMetadata(t *testing.T) {
	rec := newRecorder(t, http.StatusNotFound)
	p := newProvider(t, fastConfig(rec.URL))
	if err := p.Ping(context.Background()); err != nil {
		t.Errorf("ping: %v", err)
	}
	caps := p.Metadata().Capabilities
	if p.Metadata().Name != "generic-http" || !caps.Track || !caps.Identify || !caps.Group || !caps.Page || !caps.Alias {
		t.Errorf("metadata = %+v", p.Metadata())
	}
}

func TestShutdownFlushesAndCloses(t *testing.T) {
	rec := newRecorder(t)
	p, err := generichttp.New(fastConfig(rec.URL))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Track(context.Background(), track("A"))
	if err := p.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.requests()) != 1 {
		t.Errorf("shutdown sent %d requests, want 1", len(rec.requests()))
	}
	if err := p.Track(context.Background(), track("B")); !errors.Is(err, provider.ErrQueueClosed) {
		t.Errorf("track after shutdown = %v", err)
	}
}
