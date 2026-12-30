package server_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/registry/server"
	_ "modernc.org/sqlite"
)

// received is what a collector got: each event's name (or type) and time.
type received struct {
	mu    sync.Mutex
	names []string
	times map[string]string
	hold  chan struct{} // when set, requests wait for it
}

func (c *received) got() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.names)
}

func collect(t *testing.T) (*received, string) {
	t.Helper()
	c := &received{times: map[string]string{}}
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if c.hold != nil {
			<-c.hold
		}
		var body struct {
			Batch []struct {
				Type      string `json:"type"`
				EventName string `json:"event_name"`
				Timestamp string `json:"timestamp"`
			} `json:"batch"`
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("%v in %s", err, raw)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, e := range body.Batch {
			name := e.EventName
			if e.Type != "track" {
				name = e.Type
			}
			c.names = append(c.names, name)
			c.times[name] = e.Timestamp
		}
	}))
	t.Cleanup(ts.Close)
	return c, ts.URL
}

// relayServer is a server on a real database, whose source "app" sends to "main" at url.
type relayServer struct {
	*server.Server
	t   *testing.T
	key string
}

func newRelayServer(t *testing.T, url string) *relayServer {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1) // Each connection would have a database of its own.
	t.Cleanup(func() { _ = db.Close() })
	srv, err := server.NewSQL(db, "sqlite", server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	s := &relayServer{Server: srv, t: t}
	var made struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(s.call("POST", "/v1/admin/keys", `{"role": "admin", "name": "test"}`, http.StatusCreated), &made); err != nil {
		t.Fatal(err)
	}
	s.key = made.Key
	s.call("POST", "/v1/admin/destinations", destination("main", url), http.StatusCreated)
	s.call("POST", "/v1/admin/sources", source("main"), http.StatusCreated)
	return s
}

func (s *relayServer) call(method, path, body string, want int) []byte {
	s.t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+s.key)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != want {
		s.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func (s *relayServer) track(name string) {
	s.t.Helper()
	s.call("POST", "/v1/track", `{"source": "app", "event_name": "`+name+`", "context": {"user_id": "u"}}`, http.StatusAccepted)
}

func (s *relayServer) stop() {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		s.t.Fatal(err)
	}
}

// destination never sends on its own during a test: only a flush or a shutdown does.
func destination(name, url string) string {
	return `{"name": "` + name + `", "provider": "generic-http", "config": {"base_url": "` + url + `", "flush_interval": "1h", "batch_size": 100}}`
}

func source(destinations string) string {
	return `{"name": "app", "platform": "web", "language": "typescript", "events": ["**"], "destinations": ["` + destinations + `"]}`
}

func want(t *testing.T, c *received, names ...string) {
	t.Helper()
	if got := c.got(); !slices.Equal(got, names) {
		t.Errorf("got %q, want %q", got, names)
	}
}

func TestRelay_ChangesCountForTheNextEvent(t *testing.T) {
	for name, change := range map[string]func(s *relayServer, url string){
		"destination": func(s *relayServer, url string) {
			s.call("PUT", "/v1/admin/destinations/main", destination("main", url), http.StatusOK)
		},
		"source": func(s *relayServer, url string) {
			s.call("POST", "/v1/admin/destinations", destination("other", url), http.StatusCreated)
			s.call("PUT", "/v1/admin/sources/app", source("other"), http.StatusOK)
		},
	} {
		t.Run(name, func(t *testing.T) {
			before, beforeURL := collect(t)
			after, afterURL := collect(t)
			s := newRelayServer(t, beforeURL)
			s.track("one")
			change(s, afterURL)
			s.track("two")
			s.stop()
			// What was accepted before the change still goes where it was going.
			want(t, before, "one")
			want(t, after, "two")
		})
	}
}

func TestRelay_DeletedSourceTakesNoEvents(t *testing.T) {
	c, url := collect(t)
	s := newRelayServer(t, url)
	s.track("one")
	s.call("DELETE", "/v1/admin/sources/app", "", http.StatusNoContent)
	s.call("POST", "/v1/track", `{"source": "app", "event_name": "two"}`, http.StatusBadRequest)
	s.stop()
	want(t, c, "one")
}

// No accepted event may be lost while a destination changes under load.
func TestRelay_ChangeWhileEventsArrive(t *testing.T) {
	c, url := collect(t)
	s := newRelayServer(t, url)
	const senders, each = 8, 40
	var wg sync.WaitGroup
	for range senders {
		wg.Go(func() {
			for range each {
				r := httptest.NewRequestWithContext(context.Background(), "POST", "/v1/track", strings.NewReader(`{"source": "app", "event_name": "e"}`))
				r.Header.Set("Authorization", "Bearer "+s.key)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code != http.StatusAccepted {
					t.Errorf("%d %s", w.Code, w.Body)
				}
			}
		})
	}
	for range 10 {
		s.call("PUT", "/v1/admin/destinations/main", destination("main", url), http.StatusOK)
	}
	wg.Wait()
	s.stop()
	if got := len(c.got()); got != senders*each {
		t.Errorf("%d events arrived, want %d", got, senders*each)
	}
}

func TestServer_Shutdown(t *testing.T) {
	c, url := collect(t)
	s := newRelayServer(t, url)
	s.track("one")
	want(t, c)
	s.stop()
	want(t, c, "one")
	s.stop() // Again is fine.

	// It doesn't wait longer than it may.
	slow, slowURL := collect(t)
	slow.hold = make(chan struct{})
	s = newRelayServer(t, slowURL)
	s.track("one")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Shutdown(ctx); err == nil {
		t.Error("no error, although an event wasn't sent")
	}
	close(slow.hold)
	s.stop()
}

func TestRelay_KeepsWhenEventsHappened(t *testing.T) {
	c, url := collect(t)
	s := newRelayServer(t, url)
	at := `"timestamp": "2026-01-02T03:04:05Z"`
	s.call("POST", "/v1/track", `{"source": "app", "event_name": "track", `+at+`}`, http.StatusAccepted)
	s.call("POST", "/v1/identify", `{"source": "app", "user_id": "u", `+at+`}`, http.StatusAccepted)
	s.call("POST", "/v1/group", `{"source": "app", "group_id": "g", `+at+`}`, http.StatusAccepted)
	s.call("POST", "/v1/page", `{"source": "app", "name": "p", `+at+`}`, http.StatusAccepted)
	s.call("POST", "/v1/alias", `{"source": "app", "user_id": "u", "previous_id": "a", `+at+`}`, http.StatusAccepted)
	s.call("POST", "/v1/batch", `{"source": "app", "events": [
		{"type": "track", "event_name": "in a batch", `+at+`}, {"type": "track", "event_name": "now"}]}`, http.StatusAccepted)
	s.stop()
	for _, name := range []string{"track", "identify", "group", "page", "alias", "in a batch"} {
		if got, err := time.Parse(time.RFC3339Nano, c.times[name]); err != nil || !got.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
			t.Errorf("%s has the time %q", name, c.times[name])
		}
	}
	if got, err := time.Parse(time.RFC3339Nano, c.times["now"]); err != nil || time.Since(got).Abs() > time.Minute {
		t.Errorf("without a time, it has %q", c.times["now"])
	}
}

// TestMessageIDs checks that destinations get the ID an event was sent with, so that they can
// tell an event that an app sends again from a new one.
func TestMessageIDs(t *testing.T) {
	var mu sync.Mutex
	ids := map[string][]string{}
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var body struct {
			Batch []struct {
				Type      string `json:"type"`
				MessageID string `json:"message_id"`
			} `json:"batch"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, e := range body.Batch {
			ids[e.Type] = append(ids[e.Type], e.MessageID)
		}
	}))
	t.Cleanup(ts.Close)

	s := newRelayServer(t, ts.URL)
	kinds := map[string]string{
		"track":    `"event_name": "A"`,
		"identify": `"user_id": "u"`,
		"group":    `"group_id": "g"`,
		"page":     `"name": "Home"`,
		"alias":    `"user_id": "u", "previous_id": "a"`,
	}
	for kind, fields := range kinds {
		fields += `, "context": {"user_id": "u"}`
		s.call("POST", "/v1/"+kind, `{"source": "app", "message_id": "one", `+fields+`}`, http.StatusAccepted)
		s.call("POST", "/v1/batch", `{"source": "app", "events": [{"type": "`+kind+`", "message_id": "two", `+fields+`}]}`, http.StatusAccepted)
		s.call("POST", "/v1/"+kind, `{"source": "app", `+fields+`}`, http.StatusAccepted)
	}
	s.stop()

	mu.Lock()
	defer mu.Unlock()
	for kind := range kinds {
		got := ids[kind]
		if len(got) != 3 || got[0] != "one" || got[1] != "two" || got[2] == "" || got[2] == "one" || got[2] == "two" {
			t.Errorf("%s: %q", kind, got)
		}
	}
}
