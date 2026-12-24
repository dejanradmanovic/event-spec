package generichttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the exact requests this provider sends for a fixed set of inputs:
// method, path and query, headers and body, token endpoint requests included. It is the
// cross-SDK reference for the generic HTTP contract: every other SDK's provider builds
// the same inputs and compares its requests against this file.
//
// Change the inputs below and the other SDKs' copies together, then run
// `go test ./provider/generic-http -update`.
const wireBodiesPath = "testdata/wire_bodies.json"

var wireTime = time.Date(2026, 1, 1, 12, 0, 0, 123_000_000, time.UTC)

func wireProperties() map[string]any {
	return map[string]any{
		"string":   "signup",
		"int":      3,
		"big":      int64(9007199254740993),
		"whole":    3.0,
		"fraction": 9.5,
		"tenth":    0.1,
		"huge":     1e21,
		"tiny":     1e-7,
		"negzero":  math.Copysign(0, -1),
		"true":     true,
		"false":    false,
		"none":     nil,
		"html":     `<a href="x">&</a>`,
		"controls": "tab\tnl\ncr\r\x01\x1f\u007f\u2028\u2029",
		"unicode":  "é😀",
		"list":     []any{"x", 1, 2.5, false, nil},
		"nested":   map[string]any{"z": map[string]any{"deep": "b"}, "a": []any{}},
		"empty":    map[string]any{},
	}
}

func wireContext() provider.MessageContext {
	return provider.MessageContext{
		Library:   map[string]any{"name": "event-spec", "version": "1.0.0"},
		App:       map[string]any{"name": "Shop", "build": "42"},
		Device:    map[string]any{"model": "Pixel 9"},
		OS:        map[string]any{"name": "Android", "version": "15"},
		Network:   map[string]any{"wifi": true},
		Screen:    map[string]any{"width": 1080, "height": 2400},
		Locale:    "en-US",
		Timezone:  "Europe/Belgrade",
		UserAgent: "UA/1.0",
		IPAddress: "1.2.3.4",
		Extra:     map[string]any{"session_id": "sess-abc", "flags": map[string]any{"dark": true}},
	}
}

// wireRequest is one recorded request.
type wireRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// Headers every HTTP client sets on its own; they aren't part of the contract.
var clientHeaders = map[string]bool{"User-Agent": true, "Accept-Encoding": true, "Content-Length": true}

func TestWireRequestsGolden(t *testing.T) {
	var mu sync.Mutex
	var reqs []wireRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		headers := map[string]string{}
		for k, v := range r.Header {
			if !clientHeaders[k] {
				headers[k] = strings.Join(v, ", ")
			}
		}
		mu.Lock()
		reqs = append(reqs, wireRequest{r.Method, r.URL.RequestURI(), headers, string(b)})
		mu.Unlock()
		if r.URL.Path == "/oauth/token" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"access-1","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh-2"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ctx := context.Background()

	config := func(edit func(*generichttp.Config)) generichttp.Config {
		c := generichttp.Config{
			ProviderConfig: provider.ProviderConfig{BatchSize: 1000, FlushInterval: time.Hour},
			BaseURL:        srv.URL,
		}
		if edit != nil {
			edit(&c)
		}
		return c
	}
	trackAll := func(p *generichttp.Provider) error {
		return p.Track(ctx, provider.TrackMessage{
			MessageID: "msg-1", Timestamp: wireTime, EventName: "Product Viewed",
			Properties: wireProperties(), UserID: "user-42", AnonymousID: "anon-99",
			MessageContext: wireContext(),
		})
	}
	trackMinimal := func(p *generichttp.Provider) error {
		return p.Track(ctx, provider.TrackMessage{MessageID: "msg-2", Timestamp: wireTime, EventName: "Session Started", AnonymousID: "anon-1"})
	}

	cases := []struct {
		name string
		cfg  generichttp.Config
		send func(p *generichttp.Provider) error
	}{
		{"track_all_types", config(nil), trackAll},
		{"track_minimal", config(nil), trackMinimal},
		{"track_batch", config(nil), func(p *generichttp.Provider) error {
			for i, name := range []string{"First", "Second", "Third"} {
				if err := p.Track(ctx, provider.TrackMessage{
					MessageID: "batch-" + name, Timestamp: wireTime.Add(time.Duration(i) * time.Millisecond),
					EventName: name, Properties: map[string]any{"index": i}, UserID: "user-1",
				}); err != nil {
					return err
				}
			}
			return nil
		}},
		{"identify", config(nil), func(p *generichttp.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "msg-3", Timestamp: wireTime, UserID: "user-42", AnonymousID: "anon-99",
				Traits: map[string]any{"plan": "pro", "seats": 5}, MessageContext: wireContext(),
			})
		}},
		{"identify_no_traits", config(nil), func(p *generichttp.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-4", Timestamp: wireTime, UserID: "user-42"})
		}},
		{"group", config(nil), func(p *generichttp.Provider) error {
			return p.Group(ctx, provider.GroupMessage{
				MessageID: "msg-5", Timestamp: wireTime, UserID: "user-42", GroupID: "acme-corp",
				Traits: map[string]any{"industry": "retail", "employees": 250},
			})
		}},
		{"page", config(nil), func(p *generichttp.Provider) error {
			return p.Page(ctx, provider.PageMessage{
				MessageID: "msg-6", Timestamp: wireTime, AnonymousID: "anon-99", Name: "Pricing",
				Properties: map[string]any{"path": "/pricing"},
			})
		}},
		{"alias", config(nil), func(p *generichttp.Provider) error {
			return p.Alias(ctx, provider.AliasMessage{
				MessageID: "msg-7", Timestamp: wireTime, UserID: "user-new", PreviousID: "anon-old",
				MessageContext: provider.MessageContext{Locale: "de-DE"},
			})
		}},
		{"flush_several_operations", config(nil), func(p *generichttp.Provider) error {
			if err := p.Alias(ctx, provider.AliasMessage{MessageID: "msg-8", Timestamp: wireTime, UserID: "u2", PreviousID: "u1"}); err != nil {
				return err
			}
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-9", Timestamp: wireTime, UserID: "u2"})
		}},
		{"endpoints_overridden", config(func(c *generichttp.Config) {
			c.BaseURL = srv.URL + "/api?tenant=acme"
			c.Endpoints = generichttp.Endpoints{Track: "/v1/track/custom", Alias: srv.URL + "/elsewhere/merge?v=2"}
		}), func(p *generichttp.Provider) error {
			if err := trackMinimal(p); err != nil {
				return err
			}
			if err := p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-10", Timestamp: wireTime, UserID: "u1"}); err != nil {
				return err
			}
			return p.Alias(ctx, provider.AliasMessage{MessageID: "msg-11", Timestamp: wireTime, UserID: "u2", PreviousID: "u1"})
		}},
		{"put_headers_api_key", config(func(c *generichttp.Config) {
			c.Method = "PUT"
			c.APIKey = "wire-key"
			c.Headers = map[string]string{"X-Tenant": "acme", "X-Source": "web"}
		}), trackMinimal},
		{"single_event", config(func(c *generichttp.Config) { c.SingleEvent = true }), func(p *generichttp.Provider) error {
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Track(ctx, provider.TrackMessage{MessageID: "msg-12", Timestamp: wireTime, EventName: "Second", UserID: "u1"})
		}},
		{"oauth2_client_credentials", config(func(c *generichttp.Config) {
			c.Auth = &generichttp.OAuth2{
				TokenURL: srv.URL + "/oauth/token", ClientID: "client-1", ClientSecret: "secret-1",
				Scopes: []string{"events:write"}, Params: map[string]string{"audience": "collector"},
			}
		}), trackMinimal},
		{"oauth2_client_credentials_post", config(func(c *generichttp.Config) {
			c.Auth = &generichttp.OAuth2{
				TokenURL: srv.URL + "/oauth/token", ClientID: "client-1", ClientSecret: "secret-1",
				ClientAuth: generichttp.ClientAuthPost,
			}
		}), trackMinimal},
		{"oauth2_refresh_token", config(func(c *generichttp.Config) {
			c.Auth = &generichttp.OAuth2{
				TokenURL: srv.URL + "/oauth/token", GrantType: generichttp.GrantRefreshToken,
				ClientID: "client-1", RefreshToken: "refresh-1",
			}
		}), trackMinimal},
	}

	got := make(map[string][]wireRequest, len(cases))
	for _, c := range cases {
		p, err := generichttp.New(c.cfg)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		mu.Lock()
		reqs = nil
		mu.Unlock()
		if err := c.send(p); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if err := p.Shutdown(ctx); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		mu.Lock()
		got[c.name] = reqs
		mu.Unlock()
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(got); err != nil {
		t.Fatal(err)
	}

	if *updateWire {
		if err := os.MkdirAll(filepath.Dir(wireBodiesPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wireBodiesPath, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(wireBodiesPath)
	if err != nil {
		t.Fatalf("%v (run `go test ./provider/generic-http -update` to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("requests differ from %s; if the change is intended, run "+
			"`go test ./provider/generic-http -update` and update the other SDKs to match", wireBodiesPath)
	}
}
