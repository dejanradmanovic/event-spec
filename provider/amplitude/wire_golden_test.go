package amplitude_test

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
	"github.com/dejanradmanovic/event-spec/provider/amplitude"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the exact request bodies this provider sends for a fixed set of
// inputs. The Python Amplitude provider (sdk/python/packages/event-spec-amplitude) builds the
// same inputs and compares its bodies against this file byte for byte, so it is the
// cross-SDK reference for the encoding.
//
// The inputs below are mirrored in that package's tests/test_wire.py. Change both together,
// then run `go test ./provider/amplitude -update`.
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
		"long":     strings.Repeat("é", 1500),
		"emoji":    strings.Repeat("😀", 1030),
		"list":     []any{"x", 1, 2.5, false, nil, strings.Repeat("a", 1100)},
		"nested":   map[string]any{"z": map[string]any{"deep": strings.Repeat("b", 1100)}, "a": []any{}},
		"empty":    map[string]any{},
	}
}

func wireContext() provider.MessageContext {
	return provider.MessageContext{
		IPAddress: "1.2.3.4",
		Locale:    "en-US",
		UserAgent: "UA/1.0",
		OS:        map[string]any{"name": "Android", "version": "15"},
		App:       map[string]any{"platform": "android", "name": "Shop"},
		Extra: map[string]any{
			"session_id": "sess-abc",
			"string":     "context must not override a property",
			"flags":      map[string]any{"dark": true},
			"long":       strings.Repeat("c", 1100),
		},
	}
}

func TestWireBodiesGolden(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p, err := amplitude.New(amplitude.Config{
		ProviderConfig: provider.ProviderConfig{
			APIKey:        "wire-key",
			BatchSize:     1000,
			FlushInterval: time.Hour,
		},
		Endpoint: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Shutdown(context.Background()) }()
	ctx := context.Background()

	// Each case sends exactly one request.
	cases := []struct {
		name string
		send func() error
	}{
		{"track_all_types", func() error {
			if err := p.Track(ctx, provider.TrackMessage{
				MessageID: "msg-1", Timestamp: wireTime, EventName: "Product Viewed",
				Properties: wireProperties(), UserID: "user-42", AnonymousID: "anon-99",
				MessageContext: wireContext(),
			}); err != nil {
				return err
			}
			return p.Flush(ctx)
		}},
		{"track_minimal", func() error {
			if err := p.Track(ctx, provider.TrackMessage{
				Timestamp: wireTime, EventName: "Session Started", AnonymousID: "anon-1",
			}); err != nil {
				return err
			}
			return p.Flush(ctx)
		}},
		{"track_context_only", func() error {
			if err := p.Track(ctx, provider.TrackMessage{
				MessageID: "msg-2", Timestamp: wireTime, EventName: "App Opened", UserID: "user-1",
				MessageContext: provider.MessageContext{Extra: map[string]any{"session_id": "s-1"}},
			}); err != nil {
				return err
			}
			return p.Flush(ctx)
		}},
		{"track_batch", func() error {
			for i, name := range []string{"First", "Second", "Third"} {
				if err := p.Track(ctx, provider.TrackMessage{
					MessageID: "batch-" + name, Timestamp: wireTime.Add(time.Duration(i) * time.Millisecond),
					EventName: name, Properties: map[string]any{"index": i}, UserID: "user-1",
				}); err != nil {
					return err
				}
			}
			return p.Flush(ctx)
		}},
		{"identify", func() error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "msg-3", Timestamp: wireTime, UserID: "user-42", AnonymousID: "anon-99",
				Traits:         map[string]any{"plan": "pro", "seats": 5, "long": strings.Repeat("d", 1100)},
				MessageContext: wireContext(),
			})
		}},
		{"identify_no_traits", func() error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "msg-4", Timestamp: wireTime, UserID: "user-42", Traits: map[string]any{},
			})
		}},
		{"group", func() error {
			return p.Group(ctx, provider.GroupMessage{
				MessageID: "msg-5", Timestamp: wireTime, UserID: "user-42", GroupID: "acme-corp",
				Traits: map[string]any{"industry": "retail", "employees": 250},
			})
		}},
		{"alias", func() error {
			return p.Alias(ctx, provider.AliasMessage{
				MessageID: "msg-6", Timestamp: wireTime, UserID: "user-new", PreviousID: "anon-old",
				MessageContext: provider.MessageContext{Locale: "de-DE"},
			})
		}},
	}

	got := make(map[string]string, len(cases))
	for _, c := range cases {
		mu.Lock()
		before := len(bodies)
		mu.Unlock()
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		mu.Lock()
		if len(bodies) != before+1 {
			t.Fatalf("%s: sent %d requests, want 1", c.name, len(bodies)-before)
		}
		got[c.name] = bodies[before]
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
		t.Fatalf("%v (run `go test ./provider/amplitude -update` to create it)", err)
	}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("request bodies differ from %s; if the change is intended, run "+
			"`go test ./provider/amplitude -update` and update the Python provider to match", wireBodiesPath)
	}
}
