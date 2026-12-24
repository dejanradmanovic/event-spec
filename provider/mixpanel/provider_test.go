package mixpanel_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/mixpanel"
)

// request is one request the test server received.
type request struct {
	Path   string
	Query  string
	Header http.Header
	Body   string
}

// reply answers one request with a status and a body; an empty body answers as Mixpanel
// does on success.
type reply struct {
	status int
	body   string
}

// server is a local Mixpanel stand-in that records requests and answers with the queued
// replies, then with success.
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
		s.reqs = append(s.reqs, request{r.URL.Path, r.URL.RawQuery, r.Header.Clone(), string(b)})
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
		case rep.body != "":
			_, _ = io.WriteString(w, rep.body)
		case rep.status == http.StatusOK:
			_, _ = w.Write(wireReply(r, b))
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

const token = "token-secret-1"

func config(url string, edit ...func(*mixpanel.Config)) mixpanel.Config {
	c := mixpanel.Config{
		ProviderConfig: provider.ProviderConfig{
			APIKey:        token,
			SecretType:    provider.SecretInline,
			FlushInterval: time.Hour,
			RetryConfig: provider.RetryConfig{
				MaxRetries: 3, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond,
			},
		},
		Host: url,
	}
	for _, e := range edit {
		e(&c)
	}
	return c
}

func newProvider(t *testing.T, cfg mixpanel.Config) *mixpanel.Provider {
	t.Helper()
	p, err := mixpanel.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

func track(name string) provider.TrackMessage {
	return provider.TrackMessage{MessageID: "m-" + name, Timestamp: wireTime, EventName: name, UserID: "u1"}
}

// payload returns a request's JSON: the body, or for the track API the form's data field.
func payload(t *testing.T, r request) string {
	t.Helper()
	if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		return r.Body
	}
	form, err := url.ParseQuery(r.Body)
	if err != nil {
		t.Fatalf("body %q: %v", r.Body, err)
	}
	return form.Get("data")
}

func events(t *testing.T, r request) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal([]byte(payload(t, r)), &out); err != nil {
		t.Fatalf("body %q: %v", r.Body, err)
	}
	return out
}

func importAPI(c *mixpanel.Config) { c.API = mixpanel.APIImport }

// --- configuration ---------------------------------------------------------------------

func TestRejectsAnInvalidConfiguration(t *testing.T) {
	for _, c := range []struct {
		edit func(*mixpanel.Config)
		want string
	}{
		{func(c *mixpanel.Config) { c.APIKey = "" }, "api_key is required"},
		{func(c *mixpanel.Config) { c.Host = "api.mixpanel.com" }, "host: want an http or https URL"},
		{func(c *mixpanel.Config) { c.Host = "https://mp.example?x=1" }, "host: want a URL without a query"},
		{func(c *mixpanel.Config) { c.Host = "https://u:p@mp.example" }, "credentials don't go in the host"},
		{func(c *mixpanel.Config) { c.ServiceAccount = &mixpanel.ServiceAccount{Secret: "s", ProjectID: "1"} }, "the username is required"},
		{func(c *mixpanel.Config) { c.ServiceAccount = &mixpanel.ServiceAccount{Username: "u", ProjectID: "1"} }, "the secret is required"},
		{func(c *mixpanel.Config) { c.ServiceAccount = &mixpanel.ServiceAccount{Username: "u", Secret: "s"} }, "the project ID is required"},
		{func(c *mixpanel.Config) { c.API = "batch" }, `api: want track or import, got "batch"`},
		{func(c *mixpanel.Config) {
			c.API = mixpanel.APITrack
			c.ServiceAccount = &mixpanel.ServiceAccount{Username: "u", Secret: "s", ProjectID: "1"}
		}, "service account: it authenticates /import; set API to import"},
	} {
		_, err := mixpanel.New(config("https://api.mixpanel.com", c.edit))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want an error containing %q", err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "u:p") {
			t.Errorf("error quotes the credentials: %v", err)
		}
	}
}

func TestReadsSecretsFromTheEnvironmentAndFiles(t *testing.T) {
	srv := newServer(t)
	t.Setenv("MP_TOKEN", "token-from-env")
	secretFile := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretFile, []byte("sa-secret-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	p := newProvider(t, config(srv.URL, func(c *mixpanel.Config) {
		c.APIKey = "${MP_TOKEN}"
		c.SecretType = provider.SecretEnvVar
	}))
	if err := p.Identify(context.Background(), provider.IdentifyMessage{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if body := payload(t, srv.requests()[0]); !strings.Contains(body, `"$token":"token-from-env"`) {
		t.Errorf("profile update %s doesn't carry the token from the environment", body)
	}

	_, err := mixpanel.New(config(srv.URL, func(c *mixpanel.Config) {
		c.APIKey = secretFile
		c.SecretType = provider.SecretFile
		c.ServiceAccount = &mixpanel.ServiceAccount{Username: "sa", Secret: secretFile, ProjectID: "1"}
	}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestReportsItsCapabilities(t *testing.T) {
	p := newProvider(t, config("https://api.mixpanel.com"))
	m := p.Metadata()
	want := provider.ProviderCapabilities{Track: true, Identify: true, Group: true}
	if m.Name != "mixpanel" || m.Capabilities != want {
		t.Errorf("metadata %+v", m)
	}
}

func TestPageAndAliasAreUnsupported(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Page(ctx, provider.PageMessage{UserID: "u1", Name: "Home"}); !errors.Is(err, provider.ErrUnsupportedOperation) {
		t.Errorf("page: %v", err)
	}
	if err := p.Alias(ctx, provider.AliasMessage{UserID: "u1", PreviousID: "a"}); !errors.Is(err, provider.ErrUnsupportedOperation) {
		t.Errorf("alias: %v", err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

func TestRedactsTheSecrets(t *testing.T) {
	cfg := config("https://api.mixpanel.com", func(c *mixpanel.Config) {
		c.ServiceAccount = &mixpanel.ServiceAccount{Username: "sa", Secret: "sa-secret-1", ProjectID: "1"}
		c.ProxyURL = "https://user:proxy-pass@proxy.example"
		c.ProxyMode = provider.ProxyReverseProxy
	})
	for _, s := range []string{
		cfg.String(), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg),
		fmt.Sprintf("%v", cfg.ServiceAccount), fmt.Sprintf("%+v", *cfg.ServiceAccount), fmt.Sprintf("%#v", cfg.ServiceAccount),
		fmt.Sprintf("%d %d", cfg, *cfg.ServiceAccount), // a verb that doesn't call String
	} {
		for _, secret := range []string{token, "sa-secret-1", "proxy-pass"} {
			if strings.Contains(s, secret) {
				t.Errorf("%q shows %s", s, secret)
			}
		}
	}
}

// --- sending ---------------------------------------------------------------------------

func TestRejectsACallMixpanelWouldReject(t *testing.T) {
	p := newProvider(t, config("https://api.mixpanel.com"))
	ctx := context.Background()
	if err := p.Identify(ctx, provider.IdentifyMessage{AnonymousID: "a"}); err == nil || !strings.Contains(err.Error(), "identify needs a user ID") {
		t.Errorf("identify: %v", err)
	}
	if err := p.Group(ctx, provider.GroupMessage{UserID: "u1"}); err == nil || !strings.Contains(err.Error(), "group needs a group ID") {
		t.Errorf("group: %v", err)
	}
}

func TestSendsThroughAReverseProxy(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(mixpanel.EUHost, func(c *mixpanel.Config) {
		c.ProxyURL = srv.URL + "/mp"
		c.ProxyMode = provider.ProxyReverseProxy
	}))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 1 || r[0].Path != "/mp/track" || r[0].Query != "ip=1&verbose=1" {
		t.Fatalf("requests %+v", r)
	}
}

func TestCapsBatchesAtMixpanelsLimit(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *mixpanel.Config) {
		c.BatchSize = 5000
		c.MaxQueueSize = 10_000
	}))
	ctx := context.Background()
	for i := range 2001 {
		if err := p.Track(ctx, track(fmt.Sprint(i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 2 || len(events(t, r[0])) != 2000 || len(events(t, r[1])) != 1 {
		t.Fatalf("got %d requests", len(r))
	}
}

func TestRetriesRateLimitsAndServerErrorsWithTheSameBody(t *testing.T) {
	srv := newServer(t, status(429), status(503))
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 3 || r[0].Body != r[2].Body || r[1].Body != r[2].Body {
		t.Fatalf("requests %+v", r)
	}
}

func TestClientErrorsFailWithoutARetry(t *testing.T) {
	for _, c := range []struct {
		status int
		want   string
	}{
		{401, "HTTP 401: Mixpanel rejected the credentials"},
		{403, "HTTP 403: Mixpanel refused the request; check that Host is the project's region"},
		{413, "HTTP 413: the request is too large; lower BatchSize"},
		{302, "HTTP 302: redirects are not followed"},
		{400, "HTTP 400"},
	} {
		srv := newServer(t, status(c.status))
		p := newProvider(t, config(srv.URL))
		ctx := context.Background()
		if err := p.Track(ctx, track("A")); err != nil {
			t.Fatal(err)
		}
		err := p.Flush(ctx)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d: got %v, want %q", c.status, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), token) {
			t.Errorf("%d: the error shows the token", c.status)
		}
		if n := len(srv.requests()); n != 1 {
			t.Errorf("%d: %d requests", c.status, n)
		}
	}
}

func TestReportsTheEventsMixpanelRejected(t *testing.T) {
	srv := newServer(t, reply{400, `{"code":400,"error":"some data points in the request failed validation",` +
		`"failed_records":[{"index":0,"$insert_id":"m-A","field":"properties.time","message":"'properties.time' is invalid"},` +
		`{"index":2,"$insert_id":"m-C","field":"properties.time","message":"'properties.time' is invalid"}],` +
		`"num_records_imported":1,"status":"Bad Request"}`})
	p := newProvider(t, config(srv.URL, importAPI))
	ctx := context.Background()
	for _, n := range []string{"A", "B", "C"} {
		if err := p.Track(ctx, track(n)); err != nil {
			t.Fatal(err)
		}
	}
	err := p.Flush(ctx)
	want := "Mixpanel rejected 2 of 3 events: properties.time: 'properties.time' is invalid"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
	if n := len(srv.requests()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

func TestReportsRejectedProfileUpdates(t *testing.T) {
	for _, c := range []struct {
		body, want string
	}{
		{`{"status":0,"error":"$set must be an object"}`, ": Mixpanel rejected the updates: $set must be an object"},
		{`0`, "unexpected response"},
		{`<html>`, "unexpected response"},
	} {
		srv := newServer(t, reply{200, c.body})
		p := newProvider(t, config(srv.URL))
		ctx := context.Background()
		if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "u1"}); err != nil {
			t.Fatal(err)
		}
		err := p.Flush(ctx)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.body, err, c.want)
		}
	}
	srv := newServer(t, reply{200, `{"status":0,"error":"$set must be an object"}`})
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Group(ctx, provider.GroupMessage{GroupID: "g1"}); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if want := "group profiles to " + srv.URL + ": Mixpanel rejected the updates: $set must be an object"; err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestSendsEveryRequestAndJoinsTheErrors(t *testing.T) {
	srv := newServer(t, status(401), reply{200, `{"status":0,"error":"bad"}`})
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Group(ctx, provider.GroupMessage{GroupID: "g1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "rejected the updates: bad") {
		t.Errorf("got %v", err)
	}
	if n := len(srv.requests()); n != 3 {
		t.Errorf("%d requests", n)
	}
}

func TestPing(t *testing.T) {
	srv := newServer(t, status(405))
	p := newProvider(t, config(srv.URL))
	if err := p.Ping(context.Background()); err != nil {
		t.Errorf("ping: %v", err)
	}
	srv.Close()
	if err := p.Ping(context.Background()); err == nil {
		t.Error("ping to a closed server succeeded")
	}
}

func TestSendsEveryRequestToACustomProxy(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(mixpanel.USHost, func(c *mixpanel.Config) {
		c.ProxyURL = srv.URL + "/collect"
		c.ProxyMode = provider.ProxyCustom
	}))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 2 || r[0].Path != "/collect" || r[1].Path != "/collect" {
		t.Fatalf("requests %+v", r)
	}
}

func TestFlushesOnTheIntervalAndOnShutdown(t *testing.T) {
	srv := newServer(t)
	p, err := mixpanel.New(config(srv.URL, func(c *mixpanel.Config) { c.FlushInterval = 20 * time.Millisecond }))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(srv.requests()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if len(srv.requests()) != 1 {
		t.Fatal("the interval didn't flush the queue")
	}
	if err := p.Track(ctx, track("B")); err != nil {
		t.Fatal(err)
	}
	if err := p.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.requests()); n != 2 {
		t.Errorf("%d requests after shutdown", n)
	}
	if err := p.Track(ctx, track("C")); err == nil {
		t.Error("track after shutdown succeeded")
	}
}

func TestTrackAPISendsWhatABrowserCan(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "u1"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 2 || r[0].Path != "/track" || r[1].Path != "/engage" {
		t.Fatalf("requests %+v", r)
	}
	for _, req := range r {
		// No Authorization header and a form post: a browser sends it without a preflight.
		if req.Header.Get("Authorization") != "" || req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("%s headers %v", req.Path, req.Header)
		}
		if req.Query != "ip=1&verbose=1" {
			t.Errorf("%s query %q", req.Path, req.Query)
		}
	}
	ev := events(t, r[0])[0]["properties"].(map[string]any)
	if ev["token"] != token {
		t.Errorf("event properties %v don't carry the token", ev)
	}
	if _, set := ev["ip"]; set {
		t.Errorf("ip set to %v: /track should place the event at the request's address", ev["ip"])
	}
}

func TestReportsEventsTheTrackAPIRejected(t *testing.T) {
	srv := newServer(t, reply{200, `{"status":0,"error":"event name is required"}`})
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if want := "events to " + srv.URL + ": Mixpanel rejected the events: event name is required"; err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestAServiceAccountMeansTheImportAPI(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *mixpanel.Config) {
		c.ServiceAccount = &mixpanel.ServiceAccount{Username: "sa", Secret: "sa-secret-1", ProjectID: "7"}
	}))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if r := srv.requests(); len(r) != 1 || r[0].Path != "/import" || r[0].Query != "strict=1&project_id=7" {
		t.Fatalf("requests %+v", r)
	}
}
