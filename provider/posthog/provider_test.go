package posthog_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/posthog"
)

// request is one request the test server received.
type request struct {
	Path   string
	Header http.Header
	Body   string
}

// reply answers one request: a status and a body. A nil body answers capture v1 with
// ok for every event.
type reply struct {
	status int
	body   func(req []byte) []byte
}

// server is a local PostHog stand-in that records requests and answers with the
// queued replies, then with ok results.
type server struct {
	*httptest.Server
	mu      sync.Mutex
	reqs    []request
	replies []reply
}

func newServer(t *testing.T, replies ...reply) *server {
	t.Helper()
	s := &server{replies: replies}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, request{r.URL.Path, r.Header.Clone(), string(b)})
		rep := reply{status: http.StatusOK}
		if len(s.replies) > 0 {
			rep, s.replies = s.replies[0], s.replies[1:]
		}
		s.mu.Unlock()
		if rep.status >= 300 && rep.status < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(rep.status)
		switch {
		case rep.body != nil:
			_, _ = w.Write(rep.body(b))
		case rep.status == http.StatusOK:
			_, _ = w.Write(okResults(b))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *server) requests() []request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]request(nil), s.reqs...)
}

func status(code int) reply { return reply{status: code} }

// results answers with the given result for each event, in order; events past the list
// are ok.
func results(each ...string) reply {
	return reply{status: http.StatusOK, body: func(b []byte) []byte {
		var req struct {
			Batch []struct {
				UUID string `json:"uuid"`
			} `json:"batch"`
		}
		_ = json.Unmarshal(b, &req)
		out := map[string]any{}
		for i, ev := range req.Batch {
			r := map[string]string{"result": "ok"}
			if i < len(each) {
				parts := strings.SplitN(each[i], ":", 2)
				r["result"] = parts[0]
				if len(parts) == 2 {
					r["details"] = parts[1]
				}
			}
			out[ev.UUID] = r
		}
		body, _ := json.Marshal(map[string]any{"results": out})
		return body
	}}
}

func config(host string) posthog.Config {
	return posthog.Config{
		ProviderConfig: provider.ProviderConfig{
			APIKey:        "phc_secret_key",
			FlushInterval: time.Hour,
			RetryConfig:   provider.RetryConfig{InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond},
		},
		Host: host,
	}
}

func newProvider(t *testing.T, cfg posthog.Config) *posthog.Provider {
	t.Helper()
	p, err := posthog.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

func track(name string) provider.TrackMessage {
	return provider.TrackMessage{MessageID: "m-" + name, Timestamp: time.Now(), EventName: name, UserID: "u1"}
}

func batchOf(t *testing.T, body string) []map[string]any {
	t.Helper()
	var b struct {
		Batch []map[string]any `json:"batch"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("body %s: %v", body, err)
	}
	return b.Batch
}

func names(t *testing.T, body string) []string {
	var out []string
	for _, ev := range batchOf(t, body) {
		out = append(out, ev["event"].(string))
	}
	return out
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*posthog.Config)
		want string
	}{
		"no api key":      {func(c *posthog.Config) { c.APIKey = "" }, "api_key is required"},
		"relative host":   {func(c *posthog.Config) { c.Host = "us.i.posthog.com" }, "host: want an http or https URL"},
		"host with query": {func(c *posthog.Config) { c.Host = "https://ph.example?x=1" }, "host:"},
		"host with user":  {func(c *posthog.Config) { c.Host = "https://u:p@ph.example" }, "host:"},
		"unknown api":     {func(c *posthog.Config) { c.API = "v2" }, "api: want capture_v1 or batch"},
		"missing env key": {func(c *posthog.Config) { c.APIKey = "${EVENT_SPEC_TEST_UNSET}"; c.SecretType = provider.SecretEnvVar }, "api_key:"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := config("https://ph.example")
			tc.edit(&cfg)
			_, err := posthog.New(cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "u:p") {
				t.Errorf("error quotes credentials: %v", err)
			}
		})
	}
}

func TestMetadata_ReportsEveryOperation(t *testing.T) {
	p := newProvider(t, config("https://ph.example"))
	m := p.Metadata()
	want := provider.ProviderCapabilities{Track: true, Identify: true, Group: true, Page: true, Alias: true}
	if m.Name != "posthog" || m.Capabilities != want {
		t.Errorf("metadata = %+v", m)
	}
}

func TestConfig_RedactsSecrets(t *testing.T) {
	cfg := config("https://ph.example")
	cfg.ProxyURL = "https://user:proxy-pass@proxy.example"
	cfg.ProxyMode = provider.ProxyReverseProxy
	for _, s := range []string{fmt.Sprint(cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg), cfg.String()} {
		if strings.Contains(s, "phc_secret_key") || strings.Contains(s, "proxy-pass") {
			t.Errorf("config string leaks a secret: %s", s)
		}
		if !strings.Contains(s, "[redacted]") {
			t.Errorf("config string = %s", s)
		}
	}
}

func TestReadsTheAPIKeyFromTheEnvironment(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_POSTHOG_KEY", "phc_from_env")
	srv := newServer(t)
	cfg := config(srv.URL)
	cfg.APIKey, cfg.SecretType = "${EVENT_SPEC_TEST_POSTHOG_KEY}", provider.SecretEnvVar
	p := newProvider(t, cfg)
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := srv.requests()[0].Header.Get("Authorization"); got != "Bearer phc_from_env" {
		t.Errorf("Authorization = %q", got)
	}
}

// The default host is PostHog US; a reverse proxy keeps PostHog's path under its own.
func TestDefaultHostThroughAReverseProxy(t *testing.T) {
	srv := newServer(t)
	cfg := config("")
	cfg.ProxyURL, cfg.ProxyMode = srv.URL+"/ph", provider.ProxyReverseProxy
	p := newProvider(t, cfg)
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if got := srv.requests()[0].Path; got != "/ph/i/v1/analytics/events" {
		t.Errorf("path = %s", got)
	}
}

func TestSendsCallsInOrderInOneBatch(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	_ = p.Identify(ctx, provider.IdentifyMessage{UserID: "u1", Traits: map[string]any{"plan": "pro"}})
	_ = p.Track(ctx, track("A"))
	_ = p.Group(ctx, provider.GroupMessage{UserID: "u1", GroupID: "acme"})
	_ = p.Page(ctx, provider.PageMessage{UserID: "u1", Name: "Home"})
	_ = p.Alias(ctx, provider.AliasMessage{UserID: "u1", PreviousID: "anon"})
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	want := "$identify A $groupidentify $pageview $create_alias"
	if got := strings.Join(names(t, reqs[0].Body), " "); got != want {
		t.Errorf("events = %s, want %s", got, want)
	}
	for _, ev := range batchOf(t, reqs[0].Body) {
		if !uuidPattern.MatchString(ev["uuid"].(string)) {
			t.Errorf("uuid = %v", ev["uuid"])
		}
	}
}

func TestRejectsACallPostHogWouldDrop(t *testing.T) {
	p := newProvider(t, config("https://ph.example"))
	ctx := context.Background()
	for name, err := range map[string]error{
		"track":    p.Track(ctx, provider.TrackMessage{EventName: "A"}),
		"page":     p.Page(ctx, provider.PageMessage{Name: "Home"}),
		"identify": p.Identify(ctx, provider.IdentifyMessage{AnonymousID: "anon"}),
		"group":    p.Group(ctx, provider.GroupMessage{UserID: "u1"}),
		"alias":    p.Alias(ctx, provider.AliasMessage{UserID: "u1"}),
	} {
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

// A server error is retried with the same request ID and event UUIDs, and a higher
// PostHog-Attempt.
func TestRetriesServerErrorsWithTheSameRequestID(t *testing.T) {
	srv := newServer(t, status(503), status(404))
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	for i, r := range reqs {
		if got := r.Header.Get("PostHog-Attempt"); got != fmt.Sprint(i+1) {
			t.Errorf("attempt %d: PostHog-Attempt = %s", i+1, got)
		}
		if r.Header.Get("PostHog-Request-Id") != reqs[0].Header.Get("PostHog-Request-Id") {
			t.Errorf("attempt %d: the request ID changed", i+1)
		}
		if batchOf(t, r.Body)[0]["uuid"] != batchOf(t, reqs[0].Body)[0]["uuid"] {
			t.Errorf("attempt %d: the event UUID changed", i+1)
		}
	}
}

func TestClientErrorsAreNotRetried(t *testing.T) {
	for code, want := range map[int]string{
		400: "HTTP 400",
		401: "HTTP 401: PostHog rejected the project API key",
		402: "HTTP 402: the PostHog project is over its billing quota",
		413: "HTTP 413: the request is too large",
		302: "HTTP 302: redirects are not followed",
	} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := newServer(t, status(code))
			p := newProvider(t, config(srv.URL))
			ctx := context.Background()
			_ = p.Track(ctx, track("A"))
			err := p.Flush(ctx)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if strings.Contains(err.Error(), "phc_secret_key") {
				t.Errorf("error leaks the API key: %v", err)
			}
			if n := len(srv.requests()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
		})
	}
}

// Only the events PostHog asks to be retried are sent again, under the same request ID.
func TestResendsOnlyTheEventsToRetry(t *testing.T) {
	srv := newServer(t, results("ok", "retry:not_persisted", "ok"))
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	for _, n := range []string{"A", "B", "C"} {
		_ = p.Track(ctx, track(n))
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if got := strings.Join(names(t, reqs[1].Body), " "); got != "B" {
		t.Errorf("resent %s, want B", got)
	}
	if reqs[1].Header.Get("PostHog-Request-Id") != reqs[0].Header.Get("PostHog-Request-Id") ||
		reqs[1].Header.Get("PostHog-Attempt") != "2" {
		t.Errorf("resend headers = %v", reqs[1].Header)
	}
}

func TestReportsDroppedEvents(t *testing.T) {
	srv := newServer(t, results("drop:events_over_quota", "ok", "warning:person_processing_disabled"))
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	for _, n := range []string{"A", "B", "C"} {
		_ = p.Track(ctx, track(n))
	}
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "dropped 1 of 3 events: events_over_quota") {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestGivesUpOnEventsStillToRetry(t *testing.T) {
	srv := newServer(t, results("retry"), results("retry"), results("retry"), results("retry"), results("retry"))
	cfg := config(srv.URL)
	cfg.RetryConfig.MaxRetries = 2
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "1 events were still not stored after 3 attempts") {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.requests()); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

// A 2xx without per-event results isn't PostHog capture v1: it fails without a retry.
func TestASuccessWithoutResultsFails(t *testing.T) {
	srv := newServer(t, reply{status: 200, body: func([]byte) []byte { return []byte(`{"status":1}`) }})
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "no per-event results") {
		t.Fatalf("err = %v", err)
	}
	if n := len(srv.requests()); n != 1 {
		t.Errorf("requests = %d, want 1", n)
	}
}

func TestLegacyBatchSendsTheKeyInTheBody(t *testing.T) {
	srv := newServer(t, reply{status: 200, body: func([]byte) []byte { return []byte(`{"status":1}`) }}, status(503))
	cfg := config(srv.URL)
	cfg.API = posthog.APIBatch
	p := newProvider(t, cfg)
	ctx := context.Background()
	_ = p.Track(ctx, track("A"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = p.Track(ctx, track("B"))
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3 (one retried)", len(reqs))
	}
	r := reqs[0]
	if r.Path != "/batch/" || r.Header.Get("Authorization") != "" || !strings.Contains(r.Body, `"api_key":"phc_secret_key"`) {
		t.Errorf("request = %+v", r)
	}
}

func TestEventUUID(t *testing.T) {
	if got := posthog.EventUUID("ABCDEF01-2345-6789-ABCD-EF0123456789"); got != "abcdef01-2345-6789-abcd-ef0123456789" {
		t.Errorf("a UUID message ID: %s", got)
	}
	if a, b := posthog.EventUUID("msg-1"), posthog.EventUUID("msg-1"); a != b || a != "688f4877-4ce3-5a23-9833-f56cc57e134a" {
		t.Errorf("a derived UUID: %s, %s", a, b)
	}
	if a, b := posthog.EventUUID(""), posthog.EventUUID(""); a == b || !uuidPattern.MatchString(a) {
		t.Errorf("random UUIDs: %s, %s", a, b)
	}
}

// Each batch has its own request ID; only its retries share it.
func TestEachBatchHasItsOwnRequestID(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	for _, n := range []string{"A", "B"} {
		_ = p.Track(ctx, track(n))
		if err := p.Flush(ctx); err != nil {
			t.Fatal(err)
		}
	}
	reqs := srv.requests()
	if len(reqs) != 2 || reqs[0].Header.Get("PostHog-Request-Id") == reqs[1].Header.Get("PostHog-Request-Id") {
		t.Errorf("request IDs = %q, %q", reqs[0].Header.Get("PostHog-Request-Id"), reqs[1].Header.Get("PostHog-Request-Id"))
	}
}
