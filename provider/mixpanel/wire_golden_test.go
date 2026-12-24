package mixpanel_test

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
	"github.com/dejanradmanovic/event-spec/provider/mixpanel"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the exact requests this provider sends for a fixed set of inputs:
// method, path and query, the Authorization and Content-Type headers, and body: for the
// track API a form whose data field holds the JSON, for the import API the JSON. It is the
// cross-SDK reference for the Mixpanel provider: every other SDK's provider builds the
// same inputs and compares its requests against this file.
//
// Change the inputs below and the other SDKs' copies together, then run
// `go test ./provider/mixpanel -update`.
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
		"ip":       "9.9.9.9", // a property wins over the context's value
	}
}

func wireContext() provider.MessageContext {
	return provider.MessageContext{
		Library:   map[string]any{"name": "event-spec", "version": "1.0.0"},
		App:       map[string]any{"name": "Shop", "version": "2.1.0", "build": "42", "namespace": "com.example.shop"},
		Device:    map[string]any{"manufacturer": "Google", "model": "Pixel 9", "name": "pixel", "type": "Mobile"},
		OS:        map[string]any{"name": "Android", "version": "15"},
		Network:   map[string]any{"wifi": true, "cellular": false, "carrier": "Carrier"},
		Screen:    map[string]any{"width": 1080, "height": 2400},
		Locale:    "en-US",
		Timezone:  "Europe/Belgrade",
		UserAgent: "UA/1.0",
		IPAddress: "1.2.3.4",
		Extra: map[string]any{
			"session_id": "sess-abc",
			"string":     "context must not override a property",
			"flags":      map[string]any{"dark": true},
		},
	}
}

type wireRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// wireHeaders are the headers the contract sets; the rest are the HTTP client's own.
var wireHeaders = []string{"Authorization", "Content-Type"}

// wireReply answers as Mixpanel does: /import with the number of events stored, the profile
// APIs with verbose success.
func wireReply(r *http.Request, body []byte) []byte {
	if strings.HasSuffix(r.URL.Path, "/import") {
		var events []any
		_ = json.Unmarshal(body, &events)
		out, _ := json.Marshal(map[string]any{"code": 200, "num_records_imported": len(events), "status": "OK"})
		return out
	}
	return []byte(`{"status":1,"error":null}`)
}

func TestWireBodiesGolden(t *testing.T) {
	var mu sync.Mutex
	var reqs []wireRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		headers := map[string]string{}
		for _, name := range wireHeaders {
			if v := r.Header.Get(name); v != "" {
				headers[name] = v
			}
		}
		mu.Lock()
		reqs = append(reqs, wireRequest{r.Method, r.URL.RequestURI(), headers, string(b)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(wireReply(r, b))
	}))
	defer srv.Close()

	ctx := context.Background()
	config := func(edit func(*mixpanel.Config)) mixpanel.Config {
		c := mixpanel.Config{
			ProviderConfig: provider.ProviderConfig{
				APIKey:        "token-wire",
				SecretType:    provider.SecretInline,
				BatchSize:     1000,
				FlushInterval: time.Hour,
			},
			Host: srv.URL,
		}
		if edit != nil {
			edit(&c)
		}
		return c
	}
	trackMinimal := func(p *mixpanel.Provider) error {
		return p.Track(ctx, provider.TrackMessage{MessageID: "msg-2", Timestamp: wireTime, EventName: "Session Started", AnonymousID: "anon-1"})
	}
	batch := func(p *mixpanel.Provider) error {
		for i, name := range []string{"First", "Second", "Third"} {
			if err := p.Track(ctx, provider.TrackMessage{
				MessageID: "batch-" + name, Timestamp: wireTime.Add(time.Duration(i) * time.Millisecond),
				EventName: name, Properties: map[string]any{"index": i}, UserID: "user-1",
			}); err != nil {
				return err
			}
		}
		return nil
	}

	cases := []struct {
		name string
		cfg  mixpanel.Config
		send func(*mixpanel.Provider) error
	}{
		{"track_all_types", config(nil), func(p *mixpanel.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "msg-1", Timestamp: wireTime, EventName: "Product Viewed",
				Properties: wireProperties(), UserID: "user-42", AnonymousID: "anon-99", MessageContext: wireContext(),
			})
		}},
		{"track_minimal", config(nil), trackMinimal},
		{"track_user_only", config(nil), func(p *mixpanel.Provider) error {
			return p.Track(ctx, provider.TrackMessage{MessageID: "msg-3", Timestamp: wireTime, EventName: "Signed Up", UserID: "user-1"})
		}},
		{"track_uuid_message_id", config(nil), func(p *mixpanel.Provider) error {
			return p.Track(ctx, provider.TrackMessage{MessageID: "0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6", Timestamp: wireTime, EventName: "Signed Up", UserID: "user-1"})
		}},
		{"track_derived_insert_id", config(nil), func(p *mixpanel.Provider) error {
			return p.Track(ctx, provider.TrackMessage{MessageID: "order:2026/01/01#a-message-id-longer-than-36", Timestamp: wireTime, EventName: "Signed Up", UserID: "user-1"})
		}},
		{"track_insert_ids", config(nil), func(p *mixpanel.Provider) error {
			// Each breaks one of Mixpanel's $insert_id rules, so each gets a derived ID.
			for _, id := range []string{
				"abcdefghijklmnopqrstuvwxyz0123456789",  // 36: kept
				"abcdefghijklmnopqrstuvwxyz0123456789a", // 37: too long
				"order:1",                               // a character Mixpanel rejects
				"NULL",                                  // a value Mixpanel rejects
			} {
				if err := p.Track(ctx, provider.TrackMessage{MessageID: id, Timestamp: wireTime, EventName: "Signed Up", UserID: "user-1"}); err != nil {
					return err
				}
			}
			return nil
		}},
		{"track_batch", config(nil), batch},
		{"identify", config(nil), func(p *mixpanel.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "msg-4", Timestamp: wireTime, UserID: "user-42", AnonymousID: "anon-99",
				Traits: map[string]any{"plan": "pro", "seats": 5, "address": map[string]any{"city": "Belgrade"}}, MessageContext: wireContext(),
			})
		}},
		{"identify_no_traits", config(nil), func(p *mixpanel.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-5", Timestamp: wireTime, UserID: "user-42"})
		}},
		{"group", config(nil), func(p *mixpanel.Provider) error {
			return p.Group(ctx, provider.GroupMessage{
				MessageID: "msg-6", Timestamp: wireTime, UserID: "user-42", GroupID: "acme-corp",
				Traits: map[string]any{"industry": "retail", "employees": 250},
			})
		}},
		{"group_without_user", config(func(c *mixpanel.Config) { c.GroupKey = "team" }), func(p *mixpanel.Provider) error {
			return p.Group(ctx, provider.GroupMessage{MessageID: "msg-7", Timestamp: wireTime, AnonymousID: "anon-1", GroupID: "blue"})
		}},
		{"calls_in_order", config(nil), func(p *mixpanel.Provider) error {
			if err := p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-8", Timestamp: wireTime, UserID: "u1", Traits: map[string]any{"plan": "pro"}}); err != nil {
				return err
			}
			if err := trackMinimal(p); err != nil {
				return err
			}
			if err := p.Group(ctx, provider.GroupMessage{MessageID: "msg-9", Timestamp: wireTime, UserID: "u1", GroupID: "acme"}); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-10", Timestamp: wireTime, UserID: "u2"})
		}},
		{"batch_size", config(func(c *mixpanel.Config) { c.BatchSize = 2 }), batch},
		{"host_with_path", config(func(c *mixpanel.Config) { c.Host = srv.URL + "/mixpanel/" }), func(p *mixpanel.Provider) error {
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-11", Timestamp: wireTime, UserID: "u1"})
		}},
		{"import_all_types", config(func(c *mixpanel.Config) { c.API = mixpanel.APIImport }), func(p *mixpanel.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "msg-1", Timestamp: wireTime, EventName: "Product Viewed",
				Properties: wireProperties(), UserID: "user-42", AnonymousID: "anon-99", MessageContext: wireContext(),
			})
		}},
		{"import_minimal", config(func(c *mixpanel.Config) { c.API = mixpanel.APIImport }), trackMinimal},
		{"import_calls_in_order", config(func(c *mixpanel.Config) { c.API = mixpanel.APIImport }), func(p *mixpanel.Provider) error {
			if err := p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-13", Timestamp: wireTime, UserID: "u1", Traits: map[string]any{"plan": "pro"}}); err != nil {
				return err
			}
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Group(ctx, provider.GroupMessage{MessageID: "msg-14", Timestamp: wireTime, UserID: "u1", GroupID: "acme"})
		}},
		// A service account means the import API.
		{"service_account", config(func(c *mixpanel.Config) {
			c.ServiceAccount = &mixpanel.ServiceAccount{Username: "sa-user.mp-service-account", Secret: "sa-secret", ProjectID: "12345"}
		}), func(p *mixpanel.Provider) error {
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-12", Timestamp: wireTime, UserID: "u1"})
		}},
	}

	got := make(map[string][]wireRequest, len(cases))
	for _, c := range cases {
		p, err := mixpanel.New(c.cfg)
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
		t.Fatalf("%v (run `go test ./provider/mixpanel -update` to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("requests differ from %s; if the change is intended, run "+
			"`go test ./provider/mixpanel -update` and update the other SDKs to match", wireBodiesPath)
	}
}
