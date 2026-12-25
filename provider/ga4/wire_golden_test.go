package ga4_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/ga4"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the exact requests this provider sends for a fixed set of inputs:
// method, URL with its query, the Content-Type header, and body. It is the cross-SDK
// reference for the GA4 provider: every other SDK's provider builds the same inputs and
// compares its requests against this file.
//
// Change the inputs below and the other SDKs' copies together, then run
// `go test ./provider/ga4 -update`.
const wireBodiesPath = "testdata/wire_bodies.json"

// Whole milliseconds, which every SDK's timestamps can hold.
var wireTime = time.Date(2026, 1, 1, 12, 0, 0, 123_000_000, time.UTC)

type wireRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

func TestWireBodiesGolden(t *testing.T) {
	var mu sync.Mutex
	var reqs []wireRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		headers := map[string]string{}
		if v := r.Header.Get("Content-Type"); v != "" {
			headers["Content-Type"] = v
		}
		mu.Lock()
		reqs = append(reqs, wireRequest{r.Method, r.URL.RequestURI(), headers, string(b)})
		mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/debug/") {
			_, _ = w.Write([]byte(`{"validationMessages":[]}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	ctx := context.Background()

	config := func(edit func(*ga4.Config)) ga4.Config {
		c := ga4.Config{
			ProviderConfig: provider.ProviderConfig{
				APIKey: "secret-wire", BatchSize: 1000, FlushInterval: time.Hour,
				ProxyMode: provider.ProxyReverseProxy, ProxyURL: srv.URL,
			},
			MeasurementID: "G-WIRE",
		}
		if edit != nil {
			edit(&c)
		}
		return c
	}
	web := config(nil)
	at := func(i int) time.Time { return wireTime.Add(time.Duration(i) * time.Millisecond) }
	track := func(p *ga4.Provider, i int, name, userID, anonymousID string) error {
		return p.Track(ctx, provider.TrackMessage{
			Timestamp: at(i), EventName: name, Properties: map[string]any{"index": i},
			UserID: userID, AnonymousID: anonymousID,
		})
	}

	cases := []struct {
		name string
		cfg  ga4.Config
		send func(*ga4.Provider) error
	}{
		{"track_all_types", web, func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				Timestamp: wireTime, EventName: "view_item", UserID: "user-42", AnonymousID: "client-99",
				Properties: map[string]any{
					"string": "signup", "int": 3, "big": int64(9007199254740993), "whole": 3.0,
					"fraction": 9.5, "tenth": 0.1, "huge": 1e21, "tiny": 1e-7,
					"yes": true, "no": false, "none": nil,
					"html": `<a href="x">&</a>`, "unicode": "é😀",
					"items": []any{
						map[string]any{"item_id": "SKU-1", "price": 9.99, "quantity": 2, "gone": nil},
						map[string]any{"item_id": "SKU-2"},
					},
				},
				MessageContext: provider.MessageContext{IPAddress: "1.2.3.4", Locale: "en-US"},
			})
		}},
		{"track_nested", web, func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				Timestamp: wireTime, EventName: "purchase", AnonymousID: "client-1",
				Properties: map[string]any{
					"shipping_address": map[string]any{"zip": "11000", "city": "Beograd é", "line": `<a & "b">`, "none": nil},
					"tags":             []any{"gift", 2, 2.5, true, nil},
					"deep":             map[string]any{"a": map[string]any{"b": []any{map[string]any{"c": 1}}}},
					"empty_object":     map[string]any{},
					"empty_list":       []any{},
					"items": []any{map[string]any{
						"item_id": "SKU-1", "dims": map[string]any{"w": 2, "h": 1.5}, "colors": []any{"red"},
					}},
				},
			})
		}},
		{"identify_converted_traits", web, func(p *ga4.Provider) error {
			if err := p.Identify(ctx, provider.IdentifyMessage{UserID: "user-1", Traits: map[string]any{
				"opt_in": true, "opt_out": false, "tags": []any{"a", "b"}, "geo": map[string]any{"cc": "RS"},
			}}); err != nil {
				return err
			}
			return track(p, 0, "after", "user-1", "client-1")
		}},
		{"analytics_360", config(func(c *ga4.Config) { c.Analytics360 = true }), func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				Timestamp: wireTime, EventName: "long_value", AnonymousID: "client-1",
				Properties: map[string]any{"notes": []any{strings.Repeat("n", 150)}},
			})
		}},
		{"track_minimal", web, func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{Timestamp: wireTime, EventName: "session_ping", AnonymousID: "client-1"})
		}},
		{"page", web, func(p *ga4.Provider) error {
			return p.Page(ctx, provider.PageMessage{
				Timestamp: wireTime, AnonymousID: "client-1", Name: "Pricing",
				Properties: map[string]any{
					"url": "https://shop.example/pricing?plan=pro", "referrer": "https://example.com/",
					"title": "Ignored for the name", "path": "/pricing",
				},
			})
		}},
		{"page_unnamed", web, func(p *ga4.Provider) error {
			return p.Page(ctx, provider.PageMessage{Timestamp: wireTime, AnonymousID: "client-1"})
		}},
		{"identify_then_track", web, func(p *ga4.Provider) error {
			if err := track(p, 0, "before", "user-1", "client-1"); err != nil {
				return err
			}
			if err := p.Identify(ctx, provider.IdentifyMessage{
				Timestamp: wireTime, UserID: "user-1", Traits: map[string]any{"plan": "pro", "seats": 5, "none": nil},
			}); err != nil {
				return err
			}
			if err := p.Identify(ctx, provider.IdentifyMessage{
				Timestamp: wireTime, UserID: "user-1", Traits: map[string]any{"plan": "team"},
			}); err != nil {
				return err
			}
			return track(p, 1, "after", "user-1", "client-1")
		}},
		{"identify_anonymous", web, func(p *ga4.Provider) error {
			if err := p.Identify(ctx, provider.IdentifyMessage{AnonymousID: "client-7", Traits: map[string]any{"theme": "dark"}}); err != nil {
				return err
			}
			return track(p, 0, "themed", "", "client-7")
		}},
		{"batch_by_user", web, func(p *ga4.Provider) error {
			for i, id := range []string{"client-a", "client-b", "client-a", "client-b", "client-a"} {
				if err := track(p, i, "step", "", id); err != nil {
					return err
				}
			}
			return nil
		}},
		{"batch_size", config(func(c *ga4.Config) { c.BatchSize = 2 }), func(p *ga4.Provider) error {
			for i := range 3 {
				if err := track(p, i, "step", "", "client-1"); err != nil {
					return err
				}
			}
			return nil
		}},
		{"batch_max_events", web, func(p *ga4.Provider) error {
			for i := range ga4.MaxEventsPerRequest + 1 {
				if err := track(p, i, "step", "", "client-1"); err != nil {
					return err
				}
			}
			return nil
		}},
		{"app_stream", config(func(c *ga4.Config) { c.MeasurementID, c.FirebaseAppID = "", "1:123:android:abc" }), func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				Timestamp: wireTime, EventName: "screen_view", UserID: "user-1",
				AnonymousID: "0123456789abcdef0123456789abcdef", Properties: map[string]any{"screen_name": "Home"},
			})
		}},
		{"debug", config(func(c *ga4.Config) { c.Debug = true }), func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{Timestamp: wireTime, EventName: "session_ping", AnonymousID: "client-1"})
		}},
		{"proxy_with_path", config(func(c *ga4.Config) { c.ProxyURL = srv.URL + "/ga/" }), func(p *ga4.Provider) error {
			return p.Track(ctx, provider.TrackMessage{Timestamp: wireTime, EventName: "session_ping", AnonymousID: "client-1"})
		}},
	}

	got := make(map[string][]wireRequest, len(cases))
	for _, c := range cases {
		p, err := ga4.New(c.cfg)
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
		t.Fatalf("%v (run `go test ./provider/ga4 -update` to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("requests differ from %s; if the change is intended, run "+
			"`go test ./provider/ga4 -update` and update the other SDKs to match", wireBodiesPath)
	}
}
