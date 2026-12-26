package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/registry/server"
	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// A SQLite database opened from its DSN takes concurrent publishes, each firing a webhook,
// and concurrent reads, without failing on a locked database: a write waits for the lock.
func TestSQLiteConcurrentPublishes(t *testing.T) {
	// Not t.TempDir: the server keeps the database open, and Windows can't remove an open
	// file, so the directory is removed only as far as it can be.
	dir, err := os.MkdirTemp("", "event-spec-sqlite-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	srv, err := server.NewFromDSN("file:"+filepath.ToSlash(filepath.Join(dir, "registry.db")), server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	var hooks atomic.Int32
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hooks.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(hook.Close)

	ctx := context.Background()
	key, err := serverclient.New(serverclient.Config{BaseURL: ts.URL}).CreateAPIKey(ctx, "admin", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	client := serverclient.New(serverclient.Config{BaseURL: ts.URL, APIKey: key.Key})
	if err := client.RegisterWebhook(ctx, hook.URL); err != nil {
		t.Fatal(err)
	}

	const publishes, readers = 40, 8
	var wg sync.WaitGroup
	errs := make(chan error, publishes+readers*publishes)
	done := make(chan struct{})
	for i := range publishes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ev := spec.EventDef{
				Name: fmt.Sprintf("event_%d", i), Namespace: "load", Version: "1-0-0",
				Status: spec.StatusActive, Type: "track", EventName: fmt.Sprintf("Event %d", i),
				Properties: map[string]spec.PropertyDef{"n": {Type: "number", Required: true}},
			}
			if err := client.PublishEvent(ctx, ev); err != nil {
				errs <- fmt.Errorf("publish %s: %w", ev.Name, err)
			}
		}()
	}
	var readersWG sync.WaitGroup
	for range readers {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				if _, err := client.ListEvents(ctx, registry.ListFilter{}); err != nil {
					errs <- fmt.Errorf("list: %w", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(done)
	readersWG.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	events, err := client.ListEvents(ctx, registry.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != publishes {
		t.Errorf("%d events published, want %d", len(events), publishes)
	}
}
