package eventspec_test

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
	eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

var updateWire = flag.Bool("update", false, "rewrite testdata/wire_bodies.json")

// wireBodiesPath holds the request bodies this provider sends for a fixed set of inputs. Other
// SDKs' event-spec providers (sdk/kotlin/provider-event-spec, sdk/python/packages/
// event-spec-provider) build the same inputs and compare their bodies against this file, so it
// is the cross-SDK reference for the wire format. Each case is one call, sent in a batch of its
// own; "flush" is what a flush sends after the batch.
const wireBodiesPath = "testdata/wire_bodies.json"

// The inputs below are mirrored in sdk/kotlin/provider-event-spec/src/test/kotlin/.../
// WireParityTest.kt and sdk/python/packages/event-spec-provider/tests/test_event_spec_wire.py.
// Change them together, then run `go test ./provider/event-spec -update`.

var wireTime = time.Date(2026, 1, 1, 12, 0, 0, 123_000_000, time.UTC)

func wireAllTypes() map[string]any {
	return map[string]any{
		"button": "signup",
		"count":  3,
		"big":    int64(9007199254740993),
		"price":  9.5,
		"ok":     true,
		"none":   nil,
		"list":   []any{"x", "y"},
		"nested": map[string]any{"tags": []any{"a", 1, false}, "depth": map[string]any{"x": 1}},
		"long":   strings.Repeat("é", 1500),
	}
}

func wireContext() provider.MessageContext {
	return provider.MessageContext{
		IPAddress: "1.2.3.4",
		UserAgent: "UA/1.0",
		Locale:    "en-US",
		Timezone:  "Europe/Belgrade",
		Library:   map[string]any{"name": "event-spec", "version": "1.0.0"},
		App:       map[string]any{"name": "Shop", "version": "2.1.0", "build": "210"},
		Device:    map[string]any{"model": "Pixel 9", "manufacturer": "Google"},
		OS:        map[string]any{"name": "Android", "version": "16"},
		Network:   map[string]any{"wifi": true, "carrier": "Telenor"},
		Screen:    map[string]any{"width": 1080, "height": 2400, "density": 2.75},
		Extra: map[string]any{
			"session_id": "sess-abc",
			"build":      42,
			"beta":       true,
			"flags":      map[string]any{"dark": true},
			"ids":        []any{1, 2},
			"none":       nil,
		},
	}
}

func TestWireBodiesGolden(t *testing.T) {
	var mu sync.Mutex
	var bodies []json.RawMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	p, err := eventspec.New(eventspec.Config{BaseURL: srv.URL, APIKey: "k", Source: "android-app"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	cases := []struct {
		name string
		send func() error
	}{
		{"track", func() error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "m1", Timestamp: wireTime, EventName: "Button Clicked",
				Properties: wireAllTypes(), UserID: "user-42", AnonymousID: "anon-99",
				MessageContext: wireContext(),
			})
		}},
		{"track_bare", func() error {
			return p.Track(ctx, provider.TrackMessage{
				MessageID: "m2", Timestamp: wireTime.Add(time.Second), EventName: "Bare",
			})
		}},
		{"identify", func() error {
			return p.Identify(ctx, provider.IdentifyMessage{
				MessageID: "m3", Timestamp: wireTime, UserID: "user-1", AnonymousID: "anon-1",
				Traits: wireAllTypes(), MessageContext: wireContext(),
			})
		}},
		{"group", func() error {
			return p.Group(ctx, provider.GroupMessage{
				MessageID: "m4", Timestamp: wireTime, UserID: "user-1", AnonymousID: "anon-1",
				GroupID: "acme-corp", Traits: wireAllTypes(), MessageContext: wireContext(),
			})
		}},
		{"page", func() error {
			return p.Page(ctx, provider.PageMessage{
				MessageID: "m5", Timestamp: wireTime, AnonymousID: "anon-1", Name: "Home",
				Properties: wireAllTypes(), MessageContext: wireContext(),
			})
		}},
		{"alias", func() error {
			return p.Alias(ctx, provider.AliasMessage{
				MessageID: "m6", Timestamp: wireTime, UserID: "user-new", PreviousID: "anon-old",
				MessageContext: wireContext(),
			})
		}},
		{"flush", func() error { return p.Flush(ctx) }},
	}

	got := make(map[string]json.RawMessage, len(cases))
	for i, c := range cases {
		if err := c.send(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if c.name != "flush" { // the queued call's batch, then the request of the flush case
			if err := p.Flush(ctx); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		got[c.name] = bodies[2*i]
	}

	// MarshalIndent sorts map keys, so the file is stable across runs.
	out, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, '\n')

	if *updateWire {
		if err := os.MkdirAll(filepath.Dir(wireBodiesPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wireBodiesPath, out, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(wireBodiesPath)
	if err != nil {
		t.Fatalf("%v (run `go test ./provider/event-spec -update` to create it)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), out) {
		t.Errorf("%s is out of date with the provider's request bodies; run "+
			"`go test ./provider/event-spec -update` and update the other SDKs' parity tests if the "+
			"wire format changed on purpose", wireBodiesPath)
	}
}
