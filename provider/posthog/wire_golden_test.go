package posthog_test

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
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
	"github.com/dejanradmanovic/event-spec/provider/posthog"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the exact requests this provider sends for a fixed set of inputs:
// method, path, the PostHog headers and body. It is the cross-SDK reference for the
// PostHog provider: every other SDK's provider builds the same inputs and compares its
// requests against this file.
//
// Three header values differ by request or SDK and are recorded as placeholders:
// PostHog-Request-Id as <uuid> (it must be a UUID, the same on every attempt), and
// User-Agent and PostHog-Sdk-Info as <sdk> (each SDK's own event-spec-<language>/<version>).
//
// Change the inputs below and the other SDKs' copies together, then run
// `go test ./provider/posthog -update`.
const wireBodiesPath = "testdata/wire_bodies.json"

var (
	wireTime = time.Date(2026, 1, 1, 12, 0, 0, 123_000_000, time.UTC)
	// wireNow is the clock the provider reads for created_at and PostHog-Request-Timestamp.
	wireNow = time.Date(2026, 1, 1, 12, 0, 5, 0, time.UTC)

	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	sdkPattern  = regexp.MustCompile(`^event-spec-[a-z]+/\d+\.\d+\.\d+$`)
)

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
		"$ip":      "9.9.9.9", // a property wins over the context's value
	}
}

func wireContext() provider.MessageContext {
	return provider.MessageContext{
		Library:   map[string]any{"name": "event-spec", "version": "1.0.0"},
		App:       map[string]any{"name": "Shop", "version": "2.1.0", "build": "42", "namespace": "com.example.shop", "unmapped": "x"},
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
var wireHeaders = []string{
	"Authorization", "Content-Type", "User-Agent", "PostHog-Sdk-Info", "PostHog-Request-Id",
	"PostHog-Attempt", "PostHog-Request-Timestamp",
}

// okResults answers a capture v1 request with ok for every event, as PostHog does.
func okResults(body []byte) []byte {
	var req struct {
		Batch []struct {
			UUID string `json:"uuid"`
		} `json:"batch"`
	}
	_ = json.Unmarshal(body, &req)
	results := map[string]any{}
	for _, ev := range req.Batch {
		results[ev.UUID] = map[string]string{"result": "ok"}
	}
	out, _ := json.Marshal(map[string]any{"results": results})
	return out
}

func TestWireBodiesGolden(t *testing.T) {
	var mu sync.Mutex
	var reqs []wireRequest
	var bad []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		headers := map[string]string{}
		for _, name := range wireHeaders {
			v := r.Header.Get(name)
			if v == "" {
				continue
			}
			switch name {
			case "PostHog-Request-Id":
				if !uuidPattern.MatchString(v) {
					bad = append(bad, name+": "+v)
				}
				v = "<uuid>"
			case "User-Agent", "PostHog-Sdk-Info":
				if !sdkPattern.MatchString(v) {
					bad = append(bad, name+": "+v)
				}
				v = "<sdk>"
			}
			headers[name] = v
		}
		mu.Lock()
		reqs = append(reqs, wireRequest{r.Method, r.URL.RequestURI(), headers, string(b)})
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/batch/") {
			_, _ = w.Write([]byte(`{"status":1}`))
			return
		}
		_, _ = w.Write(okResults(b))
	}))
	defer srv.Close()
	ctx := context.Background()

	config := func(edit func(*posthog.Config)) posthog.Config {
		c := posthog.Config{
			ProviderConfig: provider.ProviderConfig{APIKey: "phc_wire", BatchSize: 1000, FlushInterval: time.Hour},
			Host:           srv.URL,
		}
		if edit != nil {
			edit(&c)
		}
		return c
	}
	same := config(nil)
	trackMinimal := func(p *posthog.Provider) error {
		return p.Track(ctx, provider.TrackMessage{MessageID: "msg-2", Timestamp: wireTime, EventName: "Session Started", AnonymousID: "anon-1"})
	}
	batch := func(p *posthog.Provider) error {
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
		cfg  posthog.Config
		send func(*posthog.Provider) error
	}{
		{"track_all_types", same, func(p *posthog.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "msg-1", Timestamp: wireTime, EventName: "Product Viewed",
				Properties: wireProperties(), UserID: "user-42", AnonymousID: "anon-99",
				MessageContext: wireContext(),
			})
		}},
		{"track_minimal", same, trackMinimal},
		{"track_uuid_message_id", same, func(p *posthog.Provider) error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "0190F2A4-5B6C-4D7E-8F90-A1B2C3D4E5F6", Timestamp: wireTime, EventName: "Signed Up", UserID: "user-1",
			})
		}},
		{"track_batch", same, batch},
		{"identify", same, func(p *posthog.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "msg-3", Timestamp: wireTime, UserID: "user-42", AnonymousID: "anon-99",
				Traits: map[string]any{"plan": "pro", "seats": 5}, MessageContext: wireContext(),
			})
		}},
		{"identify_no_traits", same, func(p *posthog.Provider) error {
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-4", Timestamp: wireTime, UserID: "user-42"})
		}},
		{"group", same, func(p *posthog.Provider) error {
			return p.Group(ctx, provider.GroupMessage{
				MessageID: "msg-5", Timestamp: wireTime, UserID: "user-42", GroupID: "acme-corp",
				Traits: map[string]any{"industry": "retail", "employees": 250},
			})
		}},
		{"group_without_user", config(func(c *posthog.Config) { c.GroupType = "team" }), func(p *posthog.Provider) error {
			return p.Group(ctx, provider.GroupMessage{MessageID: "msg-6", Timestamp: wireTime, GroupID: "blue"})
		}},
		{"page", same, func(p *posthog.Provider) error {
			return p.Page(ctx, provider.PageMessage{
				MessageID: "msg-7", Timestamp: wireTime, AnonymousID: "anon-99", Name: "Pricing",
				Properties: map[string]any{"url": "https://shop.example/pricing?plan=pro", "path": "/pricing", "title": "Pricing"},
			})
		}},
		{"alias", same, func(p *posthog.Provider) error {
			return p.Alias(ctx, provider.AliasMessage{
				MessageID: "msg-8", Timestamp: wireTime, UserID: "user-new", PreviousID: "anon-old",
				MessageContext: provider.MessageContext{Locale: "de-DE"},
			})
		}},
		{"calls_in_order", same, func(p *posthog.Provider) error {
			if err := p.Alias(ctx, provider.AliasMessage{MessageID: "msg-9", Timestamp: wireTime, UserID: "u2", PreviousID: "u1"}); err != nil {
				return err
			}
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-10", Timestamp: wireTime, UserID: "u2"})
		}},
		{"batch_size", config(func(c *posthog.Config) { c.BatchSize = 2 }), batch},
		{"host_with_path", config(func(c *posthog.Config) { c.Host = srv.URL + "/ingest/" }), trackMinimal},
		{"legacy_batch", config(func(c *posthog.Config) { c.API = posthog.APIBatch }), func(p *posthog.Provider) error {
			if err := trackMinimal(p); err != nil {
				return err
			}
			return p.Identify(ctx, provider.IdentifyMessage{MessageID: "msg-11", Timestamp: wireTime, UserID: "u1", Traits: map[string]any{"plan": "pro"}})
		}},
	}

	got := make(map[string][]wireRequest, len(cases))
	for _, c := range cases {
		p, err := posthog.New(c.cfg)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		posthog.SetClock(p, func() time.Time { return wireNow })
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
	if len(bad) > 0 {
		t.Errorf("malformed headers: %v", bad)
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
		t.Fatalf("%v (run `go test ./provider/posthog -update` to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("requests differ from %s; if the change is intended, run "+
			"`go test ./provider/posthog -update` and update the other SDKs to match", wireBodiesPath)
	}
}
