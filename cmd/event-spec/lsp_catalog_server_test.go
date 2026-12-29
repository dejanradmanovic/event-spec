package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/registry/server"
	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// TestLSPCatalogServerSources: with a server registry, the catalog lists the server's sources
// and destinations, as its read-only copies.
func TestLSPCatalogServerSources(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "r.db?_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	srv, err := server.NewSQL(db, "sqlite", server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	admin, err := serverclient.New(serverclient.Config{BaseURL: ts.URL}).CreateAPIKey(context.Background(), "admin", "a", "")
	if err != nil {
		t.Fatal(err)
	}
	ac := serverclient.New(serverclient.Config{BaseURL: ts.URL, APIKey: admin.Key})
	if _, err := ac.CreateApp(context.Background(), spec.SourceDef{Name: "web", Language: "typescript"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ac.CreateDestination(context.Background(), spec.DestinationDef{Name: "ph", Provider: "posthog", Config: map[string]any{"api_key": "x"}}); err != nil {
		t.Fatal(err)
	}
	viewer, err := ac.CreateAPIKey(context.Background(), "viewer", "v", "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := fmt.Sprintf("version: 1\nworkspace: t\nregistry:\n  mode: server\n  url: %s\n  api_key: %q\n", ts.URL, viewer.Key)
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)
	c, err := lspCatalog()
	if err != nil || c.Registry.Error != "" {
		t.Fatalf("catalog: %v, %+v", err, c.Registry)
	}
	if len(c.Sources) != 1 || c.Sources[0].Name != "web" || !c.Sources[0].ReadOnly || c.Sources[0].URI != "event-spec:/server/sources/web.yaml" {
		t.Errorf("sources = %+v", c.Sources)
	}
	if len(c.Destinations) != 1 || c.Destinations[0].Name != "ph" || c.Destinations[0].Provider != "posthog" || !c.Destinations[0].ReadOnly {
		t.Errorf("destinations = %+v", c.Destinations)
	}
	text, err := lspDocument(c.Sources[0].URI)
	if err != nil || !strings.Contains(text, "name: web") {
		t.Errorf("source document = %q, %v", text, err)
	}
}
