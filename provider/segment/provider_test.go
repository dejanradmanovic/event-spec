package segment_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/segment"
)

// request is one request the test server received.
type request struct {
	Path   string
	Header http.Header
	Body   string
}

// server is a local Segment stand-in that records requests and answers with the queued
// statuses, then with success.
type server struct {
	*httptest.Server
	mu       sync.Mutex
	reqs     []request
	statuses []int
}

func newServer(t *testing.T, statuses ...int) *server {
	t.Helper()
	s := &server{statuses: statuses}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, request{r.URL.Path, r.Header.Clone(), string(b)})
		code := http.StatusOK
		if len(s.statuses) > 0 {
			code, s.statuses = s.statuses[0], s.statuses[1:]
		}
		s.mu.Unlock()
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = io.WriteString(w, `{"success":true}`)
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

const writeKey = "write-key-secret-1"

func config(url string, edit ...func(*segment.Config)) segment.Config {
	c := segment.Config{
		ProviderConfig: provider.ProviderConfig{
			APIKey:        writeKey,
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

func newProvider(t *testing.T, cfg segment.Config) *segment.Provider {
	t.Helper()
	p, err := segment.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

func track(name string) provider.TrackMessage {
	return provider.TrackMessage{MessageID: "m-" + name, Timestamp: wireTime, EventName: name, UserID: "u1"}
}

// batchOf returns the messages a request carries.
func batchOf(t *testing.T, r request) []map[string]any {
	t.Helper()
	var body struct {
		Batch []map[string]any `json:"batch"`
	}
	if err := json.Unmarshal([]byte(r.Body), &body); err != nil {
		t.Fatalf("body %q: %v", r.Body, err)
	}
	return body.Batch
}

// --- configuration ---------------------------------------------------------------------

func TestRejectsAnInvalidConfiguration(t *testing.T) {
	for _, c := range []struct {
		edit func(*segment.Config)
		want string
	}{
		{func(c *segment.Config) { c.APIKey = "" }, "api_key is required"},
		{func(c *segment.Config) { c.Host = "api.segment.io" }, "host: want an http or https URL"},
		{func(c *segment.Config) { c.Host = "https://sg.example?x=1" }, "host: want a URL without a query"},
		{func(c *segment.Config) { c.Host = "https://u:p@sg.example" }, "credentials don't go in the host"},
	} {
		_, err := segment.New(config(segment.USHost, c.edit))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want an error containing %q", err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "u:p") {
			t.Errorf("error quotes the credentials: %v", err)
		}
	}
}

func TestReadsTheWriteKeyFromTheEnvironmentAndFiles(t *testing.T) {
	srv := newServer(t)
	t.Setenv("SEGMENT_WRITE_KEY", "key-from-env")
	p := newProvider(t, config(srv.URL, func(c *segment.Config) {
		c.APIKey = "${SEGMENT_WRITE_KEY}"
		c.SecretType = provider.SecretEnvVar
	}))
	if err := p.Track(context.Background(), track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("key-from-env:"))
	if got := srv.requests()[0].Header.Get("Authorization"); got != want {
		t.Errorf("Authorization %q, want %q", got, want)
	}

	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte("key-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := segment.New(config(srv.URL, func(c *segment.Config) {
		c.APIKey = file
		c.SecretType = provider.SecretFile
	})); err != nil {
		t.Fatal(err)
	}
}

func TestReportsItsCapabilities(t *testing.T) {
	p := newProvider(t, config(segment.USHost))
	m := p.Metadata()
	want := provider.ProviderCapabilities{Track: true, Identify: true, Group: true, Page: true, Alias: true}
	if m.Name != "segment" || m.Capabilities != want {
		t.Errorf("metadata %+v", m)
	}
}

func TestRedactsTheSecrets(t *testing.T) {
	cfg := config("https://u:host-pass@sg.example", func(c *segment.Config) {
		c.ProxyURL = "https://user:proxy-pass@proxy.example"
		c.ProxyMode = provider.ProxyReverseProxy
	})
	for _, s := range []string{
		cfg.String(), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg),
		fmt.Sprintf("%d", cfg), // a verb that doesn't call String
	} {
		for _, secret := range []string{writeKey, "proxy-pass", "host-pass"} {
			if strings.Contains(s, secret) {
				t.Errorf("%q shows %s", s, secret)
			}
		}
	}
}

// --- sending ---------------------------------------------------------------------------

func TestRejectsACallSegmentWouldReject(t *testing.T) {
	p := newProvider(t, config(segment.USHost))
	ctx := context.Background()
	for _, c := range []struct {
		name string
		call func() error
		want string
	}{
		{"track", func() error { return p.Track(ctx, provider.TrackMessage{EventName: "A"}) }, "neither a user ID nor an anonymous ID"},
		{"identify", func() error { return p.Identify(ctx, provider.IdentifyMessage{}) }, "neither a user ID nor an anonymous ID"},
		{"page", func() error { return p.Page(ctx, provider.PageMessage{Name: "Home"}) }, "neither a user ID nor an anonymous ID"},
		{"group", func() error { return p.Group(ctx, provider.GroupMessage{UserID: "u1"}) }, "group needs a group ID"},
		{"group without IDs", func() error { return p.Group(ctx, provider.GroupMessage{GroupID: "g1"}) }, "neither a user ID nor an anonymous ID"},
		{"alias", func() error { return p.Alias(ctx, provider.AliasMessage{UserID: "u1"}) }, "alias needs a user ID and a previous ID"},
		{"unencodable", func() error {
			return p.Track(ctx, provider.TrackMessage{UserID: "u1", EventName: "A", Properties: map[string]any{"f": func() {}}})
		}, "encode"},
	} {
		if err := c.call(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.name, err, c.want)
		}
	}
}

func TestRejectsAMessageOverSegmentsLimit(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	msg := sized(0, segment.MaxMessageBytes+1)
	err := p.Track(ctx, msg)
	if err == nil || !strings.Contains(err.Error(), "the track call is 32769 bytes as JSON; Segment takes at most 32768") {
		t.Errorf("got %v", err)
	}
	if err := p.Track(ctx, sized(0, segment.MaxMessageBytes)); err != nil {
		t.Fatalf("a message of exactly %d bytes: %v", segment.MaxMessageBytes, err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(srv.requests()); n != 1 {
		t.Errorf("%d requests", n)
	}
}

// sized returns a track call whose message is exactly size bytes as JSON.
func sized(i, size int) provider.TrackMessage {
	const base = len(`{"type":"track","messageId":"m-00","timestamp":"2026-01-01T12:00:00.123Z","userId":"u1","event":"A","properties":{"s":""},"context":{}}`)
	return provider.TrackMessage{
		MessageID: fmt.Sprintf("m-%02d", i), Timestamp: wireTime, UserID: "u1", EventName: "A",
		Properties: map[string]any{"s": strings.Repeat("x", size-base)},
	}
}

// 17 messages of 29,408 bytes, with the commas between them and the body around them,
// make exactly MaxRequestBytes.
const fill, perRequest = 29_408, 17

func TestFillsARequestToSegmentsLimitExactly(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *segment.Config) { c.BatchSize = 1000 }))
	ctx := context.Background()
	for i := range 2 * perRequest {
		if err := p.Track(ctx, sized(i, fill)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 2 || len(reqs[0].Body) != segment.MaxRequestBytes || len(reqs[1].Body) != segment.MaxRequestBytes {
		for _, r := range reqs {
			t.Logf("request of %d bytes", len(r.Body))
		}
		t.Fatalf("%d requests, want 2 of exactly %d bytes", len(reqs), segment.MaxRequestBytes)
	}
}

func TestSplitsARequestOneByteOverSegmentsLimit(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *segment.Config) { c.BatchSize = 1000 }))
	ctx := context.Background()
	for i := range perRequest {
		size := fill
		if i == perRequest-1 {
			size++
		}
		if err := p.Track(ctx, sized(i, size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	if len(reqs) != 2 || len(batchOf(t, reqs[0])) != perRequest-1 || len(batchOf(t, reqs[1])) != 1 {
		t.Fatalf("%d requests, want %d messages then 1", len(reqs), perRequest-1)
	}
}

func TestSplitsBatchesBySize(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *segment.Config) { c.BatchSize = 1000 }))
	ctx := context.Background()
	// 40 messages of about 30 KB: about 1.2 MB in all.
	for i := range 40 {
		if err := p.Track(ctx, provider.TrackMessage{
			MessageID: fmt.Sprint("m-", i), Timestamp: wireTime, UserID: "u1", EventName: "A",
			Properties: map[string]any{"s": strings.Repeat("x", 30_000)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := srv.requests()
	total := 0
	for i, r := range reqs {
		if len(r.Body) > segment.MaxRequestBytes {
			t.Errorf("request %d is %d bytes", i, len(r.Body))
		}
		// Each request but the last is as full as it can be.
		if i < len(reqs)-1 && len(r.Body)+30_200 <= segment.MaxRequestBytes {
			t.Errorf("request %d is %d bytes; the next message would have fit", i, len(r.Body))
		}
		msgs := batchOf(t, r)
		for j, m := range msgs {
			if want := fmt.Sprint("m-", total+j); m["messageId"] != want {
				t.Errorf("request %d message %d is %v, want %s", i, j, m["messageId"], want)
			}
		}
		total += len(msgs)
	}
	if len(reqs) != 3 || total != 40 {
		t.Errorf("%d requests carrying %d messages", len(reqs), total)
	}
}

func TestSendsInBatchesOfBatchSize(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL, func(c *segment.Config) { c.BatchSize = 2 }))
	ctx := context.Background()
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		if err := p.Track(ctx, track(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// A full batch is sent in the background as soon as it fills, so the requests can
	// arrive in any order.
	var sizes []int
	for _, r := range srv.requests() {
		sizes = append(sizes, len(batchOf(t, r)))
	}
	slices.Sort(sizes)
	if fmt.Sprint(sizes) != "[1 2 2]" {
		t.Errorf("batch sizes %v", sizes)
	}
}

func TestGivesACallWithoutAMessageIDARandomOne(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	for range 2 {
		if err := p.Track(ctx, provider.TrackMessage{UserID: "u1", EventName: "A"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	msgs := batchOf(t, srv.requests()[0])
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	a, _ := msgs[0]["messageId"].(string)
	b, _ := msgs[1]["messageId"].(string)
	if !uuid.MatchString(a) || !uuid.MatchString(b) || a == b {
		t.Errorf("message IDs %q and %q", a, b)
	}
	if ts, _ := msgs[0]["timestamp"].(string); !strings.HasSuffix(ts, "Z") || ts < "2026" {
		t.Errorf("timestamp %q, want the current time", ts)
	}
}

func TestSendsToTheUSHostByDefault(t *testing.T) {
	srv := newServer(t, 401)
	p := newProvider(t, config("", func(c *segment.Config) {
		c.ProxyURL = srv.URL
		c.ProxyMode = provider.ProxyCustom
	}))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err == nil || !strings.Contains(err.Error(), "batch to https://api.segment.io: HTTP 401") {
		t.Errorf("got %v", err)
	}
}

func TestSendsThroughAReverseProxy(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(segment.EUHost, func(c *segment.Config) {
		c.ProxyURL = srv.URL + "/sg"
		c.ProxyMode = provider.ProxyReverseProxy
	}))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if r := srv.requests(); len(r) != 1 || r[0].Path != "/sg/v1/batch" {
		t.Fatalf("requests %+v", r)
	}
}

func TestSendsEveryRequestToACustomProxy(t *testing.T) {
	srv := newServer(t)
	p := newProvider(t, config(segment.USHost, func(c *segment.Config) {
		c.ProxyURL = srv.URL + "/collect"
		c.ProxyMode = provider.ProxyCustom
		c.BatchSize = 1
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

func TestRetriesWhatSegmentRetriesWithTheSameBody(t *testing.T) {
	srv := newServer(t, 429, 503, 408, 460)
	p := newProvider(t, config(srv.URL, func(c *segment.Config) { c.RetryConfig.MaxRetries = 4 }))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	r := srv.requests()
	if len(r) != 5 {
		t.Fatalf("%d requests, want 5", len(r))
	}
	for _, x := range r[1:] {
		if x.Body != r[0].Body {
			t.Error("a retry sent a different body")
		}
	}
}

func TestGivesUpAfterTheRetries(t *testing.T) {
	srv := newServer(t, 503, 503, 503, 503)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	if err := p.Track(ctx, track("A")); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Errorf("got %v", err)
	}
	if n := len(srv.requests()); n != 4 {
		t.Errorf("%d requests, want 4", n)
	}
}

func TestClientErrorsFailWithoutARetry(t *testing.T) {
	for _, c := range []struct {
		status int
		want   string
	}{
		{400, "HTTP 400: Segment rejected the batch as malformed or too large"},
		{401, "HTTP 401: Segment rejected the write key"},
		{403, "HTTP 403: Segment rejected the write key"},
		{413, "HTTP 413: the request is too large; lower BatchSize"},
		{422, "HTTP 422"},
		{501, "HTTP 501"},
		{302, "HTTP 302: redirects are not followed"},
	} {
		srv := newServer(t, c.status)
		p := newProvider(t, config(srv.URL))
		ctx := context.Background()
		if err := p.Track(ctx, track("A")); err != nil {
			t.Fatal(err)
		}
		err := p.Flush(ctx)
		if err == nil || !strings.Contains(err.Error(), "segment: batch to "+srv.URL+": "+c.want) {
			t.Errorf("%d: got %v, want %q", c.status, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), writeKey) {
			t.Errorf("%d: error shows the write key: %v", c.status, err)
		}
		if n := len(srv.requests()); n != 1 {
			t.Errorf("%d: %d requests", c.status, n)
		}
	}
}

func TestSendsEveryBatchAndJoinsTheErrors(t *testing.T) {
	srv := newServer(t, 401, 200, 400)
	p := newProvider(t, config(srv.URL))
	ctx := context.Background()
	// Three requests' worth of messages, split by size within one flush.
	for i := range 40 {
		if err := p.Track(ctx, provider.TrackMessage{
			UserID: "u1", EventName: "A", Properties: map[string]any{"i": i, "s": strings.Repeat("x", 30_000)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("got %v", err)
	}
	if n := len(srv.requests()); n != 3 {
		t.Errorf("%d requests", n)
	}
}

func TestPing(t *testing.T) {
	srv := newServer(t, 405)
	p := newProvider(t, config(srv.URL))
	if err := p.Ping(context.Background()); err != nil {
		t.Errorf("ping: %v", err)
	}
	srv.Close()
	if err := p.Ping(context.Background()); err == nil {
		t.Error("ping to a closed server succeeded")
	}
}

func TestFlushesOnTheIntervalAndOnShutdown(t *testing.T) {
	srv := newServer(t)
	p, err := segment.New(config(srv.URL, func(c *segment.Config) { c.FlushInterval = 20 * time.Millisecond }))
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
