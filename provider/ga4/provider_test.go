package ga4_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/ga4"
)

const secret = "s3cr3t-api-secret"

// recorder is a GA4 endpoint that records each request and answers with status.
type recorder struct {
	mu     sync.Mutex
	urls   []string
	bodies []map[string]any
	status atomic.Int32
	reply  string
}

func newRecorder(t *testing.T) (*recorder, *httptest.Server) {
	t.Helper()
	rec := &recorder{}
	rec.status.Store(http.StatusNoContent)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		rec.mu.Lock()
		rec.urls = append(rec.urls, r.URL.RequestURI())
		rec.bodies = append(rec.bodies, body)
		reply := rec.reply
		rec.mu.Unlock()
		w.WriteHeader(int(rec.status.Load()))
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return rec, srv
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.urls)
}

func newProvider(t *testing.T, srv *httptest.Server, edit func(*ga4.Config)) *ga4.Provider {
	t.Helper()
	cfg := ga4.Config{
		ProviderConfig: provider.ProviderConfig{
			APIKey: secret, FlushInterval: time.Hour,
			ProxyMode: provider.ProxyReverseProxy, ProxyURL: srv.URL,
			RetryConfig: provider.RetryConfig{MaxRetries: 2, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond},
		},
		MeasurementID: "G-TEST",
	}
	if edit != nil {
		edit(&cfg)
	}
	p, err := ga4.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Shutdown(context.Background()) })
	return p
}

func trackMsg(name string, props map[string]any) provider.TrackMessage {
	return provider.TrackMessage{EventName: name, Properties: props, AnonymousID: "client-1", Timestamp: time.Unix(1, 0)}
}

func TestNew_config(t *testing.T) {
	cases := []struct {
		name string
		cfg  ga4.Config
		want string
	}{
		{"no secret", ga4.Config{MeasurementID: "G-1"}, "api_key is required"},
		{"no stream", ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "k"}}, "measurement_id (a web data stream) or firebase_app_id"},
		{"both streams", ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "k"}, MeasurementID: "G-1", FirebaseAppID: "1:2:ios:3"}, "not both"},
		{"bad region", ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "k"}, MeasurementID: "G-1", Region: "us"}, `region "us"`},
		{"missing env secret", ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "GA4_TEST_UNSET_VAR", SecretType: provider.SecretEnvVar}, MeasurementID: "G-1"}, "api_key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ga4.New(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	for _, region := range []string{"", "global", "EU"} {
		p, err := ga4.New(ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "k"}, MeasurementID: "G-1", Region: region})
		if err != nil {
			t.Fatalf("region %q: %v", region, err)
		}
		_ = p.Shutdown(context.Background())
	}
}

func TestNew_secretFromFile(t *testing.T) {
	rec, srv := newRecorder(t)
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := newProvider(t, srv, func(c *ga4.Config) { c.APIKey, c.SecretType = path, provider.SecretFile })
	if err := p.Track(context.Background(), trackMsg("signup", nil)); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.urls[0], "api_secret="+secret) {
		t.Errorf("url %s", rec.urls[0])
	}
}

func TestEndpoints(t *testing.T) {
	cases := []struct {
		region string
		debug  bool
		want   string
	}{
		{"", false, "https://www.google-analytics.com/mp/collect"},
		{"eu", false, "https://region1.google-analytics.com/mp/collect"},
		{"", true, "https://www.google-analytics.com/debug/mp/collect"},
	}
	for _, tc := range cases {
		p, err := ga4.New(ga4.Config{ProviderConfig: provider.ProviderConfig{APIKey: "k"}, MeasurementID: "G-1", Region: tc.region, Debug: tc.debug})
		if err != nil {
			t.Fatal(err)
		}
		if got := ga4.Endpoint(p); got != tc.want {
			t.Errorf("region %q debug %v: %s, want %s", tc.region, tc.debug, got, tc.want)
		}
		_ = p.Shutdown(context.Background())
	}
}

func TestConfigString_redactsSecrets(t *testing.T) {
	cfg := ga4.Config{
		ProviderConfig: provider.ProviderConfig{APIKey: secret, ProxyURL: "https://user:pw@proxy.example", ProxyMode: provider.ProxyCustom},
		MeasurementID:  "G-1",
	}
	for _, s := range []string{cfg.String(), fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg)} {
		if strings.Contains(s, secret) || strings.Contains(s, "pw@") {
			t.Errorf("leaks a secret: %s", s)
		}
		if !strings.Contains(s, "G-1") {
			t.Errorf("drops the measurement ID: %s", s)
		}
	}
}

func TestMetadataAndUnsupported(t *testing.T) {
	_, srv := newRecorder(t)
	p := newProvider(t, srv, nil)
	md := p.Metadata()
	if md.Name != "ga4" || !md.Capabilities.Track || !md.Capabilities.Page || !md.Capabilities.Identify ||
		md.Capabilities.Group || md.Capabilities.Alias {
		t.Errorf("metadata %+v", md)
	}
	ctx := context.Background()
	if err := p.Group(ctx, provider.GroupMessage{GroupID: "g"}); !errors.Is(err, provider.ErrUnsupportedOperation) {
		t.Errorf("group: %v", err)
	}
	if err := p.Alias(ctx, provider.AliasMessage{UserID: "a", PreviousID: "b"}); !errors.Is(err, provider.ErrUnsupportedOperation) {
		t.Errorf("alias: %v", err)
	}

	off := newProvider(t, srv, func(c *ga4.Config) { c.DisableIdentifyUserProperties = true })
	if off.Metadata().Capabilities.Identify {
		t.Error("identify reported with DisableIdentifyUserProperties")
	}
	if err := off.Identify(ctx, provider.IdentifyMessage{UserID: "u"}); !errors.Is(err, provider.ErrUnsupportedOperation) {
		t.Errorf("identify: %v", err)
	}
}

func TestTrack_rejectsWhatGA4Drops(t *testing.T) {
	long := strings.Repeat("a", 41)
	many := map[string]any{}
	for i := range ga4.MaxParams + 1 {
		many[fmt.Sprintf("p%d", i)] = i
	}
	cases := []struct {
		name  string
		event string
		props map[string]any
		want  string
	}{
		{"long name", long, nil, "is 41 characters"},
		{"space in name", "Product Viewed", nil, "must start with a letter"},
		{"leading digit", "1st", nil, "must start with a letter"},
		{"reserved event", "session_start", nil, "reserved by GA4"},
		{"app-only event on web", "screen_view", nil, "only allowed for app data streams"},
		{"long param", "ok", map[string]any{long: 1}, "is 41 characters"},
		{"bad param", "ok", map[string]any{"a-b": 1}, "must start with a letter"},
		{"reserved prefix", "ok", map[string]any{"ga_x": 1}, "reserved by GA4"},
		{"reserved param", "ok", map[string]any{"firebase_conversion": 1}, "reserved by GA4"},
		{"long JSON param", "ok", map[string]any{"o": map[string]any{"a": strings.Repeat("x", 100)}}, `parameter "o" is 108 characters as JSON; GA4 takes at most 100`},
		{"unencodable param", "ok", map[string]any{"c": make(chan int)}, "GA4 takes strings, numbers and booleans"},
		{"items not array", "ok", map[string]any{"items": "x"}, "takes an array of objects"},
		{"item not object", "ok", map[string]any{"items": []any{1.5}}, "items[0] is a number"},
		{"NaN param", "ok", map[string]any{"n": math.NaN()}, "is not a finite number"},
		{"long JSON item value", "ok", map[string]any{"items": []any{map[string]any{"a": []any{strings.Repeat("x", 100)}}}}, "items[0].a is 104 characters as JSON"},
		{"too many params", "ok", many, "has 26 parameters"},
	}
	_, srv := newRecorder(t)
	p := newProvider(t, srv, nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Track(context.Background(), trackMsg(tc.event, tc.props))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("no anonymous ID", func(t *testing.T) {
		err := p.Track(context.Background(), provider.TrackMessage{EventName: "ok", UserID: "u"})
		if err == nil || !strings.Contains(err.Error(), "as the client_id") {
			t.Fatalf("err %v", err)
		}
		app := newProvider(t, srv, func(c *ga4.Config) { c.MeasurementID, c.FirebaseAppID = "", "1:2:ios:3" })
		err = app.Page(context.Background(), provider.PageMessage{UserID: "u"})
		if err == nil || !strings.Contains(err.Error(), "as the app_instance_id") {
			t.Fatalf("err %v", err)
		}
	})

	t.Run("too large", func(t *testing.T) {
		err := p.Track(context.Background(), trackMsg("big", map[string]any{"v": strings.Repeat("x", ga4.MaxRequestBytes)}))
		if err == nil || !strings.Contains(err.Error(), "under 130 kB") {
			t.Fatalf("err %v", err)
		}
	})
}

func TestIdentify_rejectsWhatGA4Drops(t *testing.T) {
	many := map[string]any{}
	for i := range ga4.MaxUserProperties + 1 {
		many[fmt.Sprintf("p%d", i)] = i
	}
	cases := []struct {
		name   string
		traits map[string]any
		want   string
	}{
		{"long name", map[string]any{strings.Repeat("a", 25): 1}, "is 25 characters"},
		{"reserved name", map[string]any{"first_open_time": 1}, "reserved by GA4"},
		{"reserved prefix", map[string]any{"google_x": 1}, "reserved by GA4"},
		{"long value", map[string]any{"plan": strings.Repeat("é", 37)}, "is 37 characters"},
		{"long JSON", map[string]any{"address": map[string]any{"city": strings.Repeat("x", 30)}}, `"address" is 41 characters`},
		{"too many", many, "has 26 user properties"},
	}
	_, srv := newRecorder(t)
	p := newProvider(t, srv, nil)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := p.Identify(context.Background(), provider.IdentifyMessage{UserID: "u", Traits: tc.traits})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	if err := p.Identify(context.Background(), provider.IdentifyMessage{Traits: map[string]any{"a": 1}}); err == nil {
		t.Error("identify without an ID succeeded")
	}
}

func TestIdentify_reachesOnlyThatUsersLaterEvents(t *testing.T) {
	rec, srv := newRecorder(t)
	p := newProvider(t, srv, nil)
	ctx := context.Background()
	user := func(id string) provider.TrackMessage {
		m := trackMsg("visit", nil)
		m.UserID = id
		return m
	}
	if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "u1", Traits: map[string]any{"plan": "pro"}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"u1", "u2"} {
		if err := p.Track(ctx, user(id)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// Remembered across flushes.
	if err := p.Track(ctx, user("u1")); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if rec.count() != 3 {
		t.Fatalf("%d requests, want 3", rec.count())
	}
	byUser := map[string][]any{}
	for _, b := range rec.bodies {
		byUser[b["user_id"].(string)] = append(byUser[b["user_id"].(string)], b["user_properties"])
	}
	want := map[string]any{"plan": map[string]any{"value": "pro"}}
	if got := byUser["u1"]; len(got) != 2 || fmt.Sprint(got[0]) != fmt.Sprint(want) || fmt.Sprint(got[1]) != fmt.Sprint(want) {
		t.Errorf("u1 user_properties %v", got)
	}
	if got := byUser["u2"]; len(got) != 1 || got[0] != nil {
		t.Errorf("u2 user_properties %v", got)
	}
}

func TestSend_retriesAndStatus(t *testing.T) {
	ctx := context.Background()
	t.Run("retries 5xx", func(t *testing.T) {
		rec, srv := newRecorder(t)
		rec.status.Store(http.StatusServiceUnavailable)
		p := newProvider(t, srv, nil)
		if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
			t.Fatal(err)
		}
		err := p.Flush(ctx)
		if err == nil || rec.count() != 3 {
			t.Fatalf("err %v after %d attempts, want an error after 3", err, rec.count())
		}
	})
	t.Run("4xx fails at once", func(t *testing.T) {
		rec, srv := newRecorder(t)
		rec.status.Store(http.StatusBadRequest)
		p := newProvider(t, srv, nil)
		if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
			t.Fatal(err)
		}
		err := p.Flush(ctx)
		if err == nil || !strings.Contains(err.Error(), "HTTP 400") || rec.count() != 1 {
			t.Fatalf("err %v after %d attempts", err, rec.count())
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error leaks the secret: %v", err)
		}
	})
	t.Run("redirect is not followed", func(t *testing.T) {
		rec, srv := newRecorder(t)
		rec.status.Store(http.StatusFound)
		p := newProvider(t, srv, nil)
		if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
			t.Fatal(err)
		}
		if err := p.Flush(ctx); err == nil || !strings.Contains(err.Error(), "redirects are not followed") {
			t.Fatalf("err %v", err)
		}
	})
}

func TestSend_networkErrorHidesSecret(t *testing.T) {
	_, srv := newRecorder(t)
	srv.Close()
	p := newProvider(t, srv, nil)
	ctx := context.Background()
	if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if err == nil {
		t.Fatal("no error from a closed server")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "api_secret") {
		t.Errorf("error leaks the secret: %v", err)
	}
}

func TestDebug_reportsValidationMessages(t *testing.T) {
	rec, srv := newRecorder(t)
	rec.status.Store(http.StatusOK)
	rec.reply = `{"validationMessages":[{"fieldPath":"events","description":"Event at index: [0] has invalid name.","validationCode":"NAME_INVALID"}]}`
	p := newProvider(t, srv, func(c *ga4.Config) { c.Debug = true })
	ctx := context.Background()
	if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
		t.Fatal(err)
	}
	err := p.Flush(ctx)
	if err == nil || !strings.Contains(err.Error(), "events: NAME_INVALID: Event at index: [0] has invalid name.") {
		t.Fatalf("err %v", err)
	}
	if !strings.HasPrefix(rec.urls[0], "/debug/mp/collect?") {
		t.Errorf("url %s", rec.urls[0])
	}
}

func TestCustomProxy_keepsQuery(t *testing.T) {
	rec, srv := newRecorder(t)
	p := newProvider(t, srv, func(c *ga4.Config) {
		c.ProxyMode, c.ProxyURL = provider.ProxyCustom, srv.URL+"/collect?tenant=a"
	})
	ctx := context.Background()
	if err := p.Track(ctx, trackMsg("ok", nil)); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if want := "/collect?api_secret=" + secret + "&measurement_id=G-TEST&tenant=a"; rec.urls[0] != want {
		t.Errorf("url %s, want %s", rec.urls[0], want)
	}
}

func TestPing(t *testing.T) {
	rec, srv := newRecorder(t)
	rec.status.Store(http.StatusMethodNotAllowed)
	p := newProvider(t, srv, nil)
	if err := p.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec.urls[0] != "/mp/collect" {
		t.Errorf("ping sent %s; it must not carry the secret", rec.urls[0])
	}
}

func TestNestedValues_sentAsJSON(t *testing.T) {
	rec, srv := newRecorder(t)
	p := newProvider(t, srv, nil)
	ctx := context.Background()
	if err := p.Identify(ctx, provider.IdentifyMessage{AnonymousID: "client-1", Traits: map[string]any{
		"opt_in": true, "tags": []any{"a", "b"}, "plan": "pro",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := p.Track(ctx, trackMsg("checkout", map[string]any{
		"address": map[string]any{"zip": "11000", "city": "Belgrade", "html": "<&>"},
		"tags":    []string{"x", "y"},
		"empty":   map[string]any{},
		"items":   []any{map[string]any{"item_id": "a", "dims": map[string]any{"w": 2, "h": 1}}},
	})); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	body := rec.bodies[0]
	params := body["events"].([]any)[0].(map[string]any)["params"].(map[string]any)
	want := map[string]any{
		"address": `{"city":"Belgrade","html":"<&>","zip":"11000"}`,
		"tags":    `["x","y"]`,
		"empty":   `{}`,
	}
	for k, v := range want {
		if params[k] != v {
			t.Errorf("param %s = %v, want %s", k, params[k], v)
		}
	}
	item := params["items"].([]any)[0].(map[string]any)
	if item["dims"] != `{"h":1,"w":2}` {
		t.Errorf("item dims = %v", item["dims"])
	}
	props := body["user_properties"].(map[string]any)
	for k, v := range map[string]string{"opt_in": "true", "tags": `["a","b"]`, "plan": "pro"} {
		if got := props[k].(map[string]any)["value"]; got != v {
			t.Errorf("user property %s = %v, want %s", k, got, v)
		}
	}
}

func TestAnalytics360_allowsLongerJSON(t *testing.T) {
	_, srv := newRecorder(t)
	long := map[string]any{"o": map[string]any{"a": strings.Repeat("x", 200)}}
	p := newProvider(t, srv, nil)
	if err := p.Track(context.Background(), trackMsg("ok", long)); err == nil {
		t.Fatal("a 208-character JSON value passed a standard property's limit")
	}
	p360 := newProvider(t, srv, func(c *ga4.Config) { c.Analytics360 = true })
	if err := p360.Track(context.Background(), trackMsg("ok", long)); err != nil {
		t.Fatal(err)
	}
	long["o"] = map[string]any{"a": strings.Repeat("x", 500)}
	if err := p360.Track(context.Background(), trackMsg("ok", long)); err == nil {
		t.Fatal("a 508-character JSON value passed a 360 property's limit")
	}
}
