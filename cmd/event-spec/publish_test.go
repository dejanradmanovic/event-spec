package main

import (
	"bytes"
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
)

// newPublishWorkspace starts a registry server with an empty SQLite database, and a
// workspace in server mode that publishes to it with a publisher key.
func newPublishWorkspace(t *testing.T) string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "registry.db?_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	// Registered after TempDir's cleanup, so it runs first: Windows can't remove an open file.
	t.Cleanup(func() { _ = db.Close() })
	srv, err := server.NewSQL(db, "sqlite", server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	key, err := serverclient.New(serverclient.Config{BaseURL: ts.URL}).CreateAPIKey(context.Background(), "publisher", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	cfg := fmt.Sprintf("version: 1\nworkspace: t\nregistry:\n  mode: server\n  url: %s\n  api_key: %q\n", ts.URL, key.Key)
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)
	return root
}

// writePublishSpec writes shop/item_viewed at version, with a sku property of propType.
func writePublishSpec(t *testing.T, root, version, propType string) string {
	t.Helper()
	path := filepath.Join(root, "specs", "shop", "item_viewed", version+".yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`$schema: "https://event-spec.io/schemas/event/v1"
namespace: shop
name: item_viewed
event_name: Item Viewed
version: %q
status: active
type: track
properties:
  sku:
    type: %s
    required: true
`, version, propType)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runPublish(args ...string) (string, error) {
	cmd := newPublishCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestPublishCmd_VersioningRule(t *testing.T) {
	root := newPublishWorkspace(t)
	v1 := writePublishSpec(t, root, "1-0-0", "string")
	v2 := writePublishSpec(t, root, "2-0-0", "integer")

	// Given newest first, the versions are still published oldest first, and the dry run
	// checks 2-0-0 against 1-0-0 from the same run.
	out, err := runPublish("--dry-run", v2, v1)
	if err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	for _, want := range []string{
		"shop/item_viewed@1-0-0: new (not yet published)",
		"shop/item_viewed@2-0-0: new version, 1 change(s) from 1-0-0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}
	if out, err = runPublish(v2, v1); err != nil {
		t.Fatalf("publish: %v\n%s", err, out)
	}
	if !strings.Contains(out, "published shop/item_viewed@1-0-0\npublished shop/item_viewed@2-0-0\n") {
		t.Errorf("publish order:\n%s", out)
	}

	// Republishing unchanged is accepted.
	if out, err = runPublish(v1, v2); err != nil {
		t.Fatalf("unchanged republish: %v\n%s", err, out)
	}

	// Changing a published version is refused, in the dry run and by the server.
	writePublishSpec(t, root, "2-0-0", "number")
	out, err = runPublish("--dry-run", v2)
	if err == nil || !strings.Contains(out, "rejected: shop/item_viewed@2-0-0 is already published and can't be changed; publish the change as a new version (suggested: 3-0-0)") {
		t.Errorf("dry run of a changed version: err = %v\n%s", err, out)
	}
	if _, err = runPublish(v2); err == nil || !strings.Contains(err.Error(), "already published") {
		t.Errorf("publish of a changed version: err = %v", err)
	}

	// So is a new version whose bump doesn't cover its changes.
	v21 := writePublishSpec(t, root, "2-1-0", "string")
	out, err = runPublish("--dry-run", v21)
	if err == nil || !strings.Contains(out, "rejected:") || !strings.Contains(out, "suggested version 3-0-0") {
		t.Errorf("dry run of a bump too small: err = %v\n%s", err, out)
	}
}
