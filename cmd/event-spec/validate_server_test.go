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

// workspaceAdminKey is the admin key of the last serverWorkspace.
var workspaceAdminKey string

// serverWorkspace makes a workspace with files, whose registry is a server that holds
// shop/item_viewed 1-0-0 and the deleted 0-9-0, a source web, and a destination prod. The
// workspace's key can only read.
func serverWorkspace(t *testing.T, files map[string]string) *httptest.Server {
	t.Helper()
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
	ctx := context.Background()
	admin, err := serverclient.New(serverclient.Config{BaseURL: ts.URL}).CreateAPIKey(ctx, "admin", "a", "")
	if err != nil {
		t.Fatal(err)
	}
	workspaceAdminKey = admin.Key
	c := serverclient.New(serverclient.Config{BaseURL: ts.URL, APIKey: admin.Key})
	if _, err := c.CreateDestination(ctx, spec.DestinationDef{Name: "prod", Provider: "posthog", Config: map[string]any{"api_key": "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateApp(ctx, spec.SourceDef{Name: "web", Language: "typescript", Events: []string{"shop/**"}, Destinations: []string{"prod"}}); err != nil {
		t.Fatal(err)
	}
	for _, one := range []spec.EventDef{{Version: "0-9-0", Status: spec.StatusDeleted}, {Version: "1-0-0", Status: spec.StatusActive}} {
		if err := c.PublishEvent(ctx, spec.EventDef{
			Schema: spec.SchemaURL("event"), Namespace: "shop", Name: "item_viewed", EventName: "Item Viewed",
			Version: one.Version, Status: one.Status, Type: spec.TypeTrack,
		}); err != nil {
			t.Fatal(err)
		}
	}
	viewer, err := c.CreateAPIKey(ctx, "viewer", "v", "")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	files["event-spec.yaml"] = fmt.Sprintf("version: 1\nworkspace: t\nregistry:\n  mode: server\n  url: %s\n  api_key: %q\n", ts.URL, viewer.Key)
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	withWorkDir(t, root)
	return ts
}

const (
	pinsPublished = "name: ios\nlanguage: swift\ndestinations: [prod]\nversion_pinning:\n  shop/item_viewed: 1-0-0\n"
	newVersion    = `$schema: "https://event-spec.io/schemas/event/v1"
namespace: shop
name: item_viewed
event_name: Item Viewed
version: 1-1-0
status: active
type: track
`
)

func TestValidateServerRegistry(t *testing.T) {
	// There is no specs directory: the specs are on the server.
	serverWorkspace(t, map[string]string{"sources/ios.yaml": pinsPublished})
	stdout, stderr, err := runValidateOut(t)
	if err != nil || stderr != "" || !strings.HasPrefix(stdout, "validated 0 event spec(s), 1 source(s): ok\nchecked against 2 published event version(s) at http") {
		t.Errorf("%v %q %q", err, stdout, stderr)
	}
	// JSON stays one document.
	stdout, _, err = runValidateOut(t, "--format", "json")
	if got := decodeResult(t, stdout); err != nil || !got.OK {
		t.Errorf("%v %+v", err, got)
	}
}

func TestValidateServerRegistryFindings(t *testing.T) {
	serverWorkspace(t, map[string]string{
		// The new version isn't published yet.
		"sources/ios.yaml":                  strings.Replace(pinsPublished, "1-0-0", "1-1-0", 1),
		"sources/tv.yaml":                   "name: tv\nlanguage: kotlin\nversion_pinning:\n  shop/item_viewed: 0-9-0\n  shop/item_sold: 1-0-0\n",
		"sources/watch.yaml":                "name: watch\nlanguage: swift\ndestinations: [nowhere]\n",
		"specs/shop/item_viewed/1-1-0.yaml": newVersion + "destinations: [prod, elsewhere]\n",
	})
	_, stderr, err := runValidateOut(t)
	if err == nil {
		t.Fatal("no error")
	}
	want := []string{
		filepath.FromSlash("sources/tv.yaml") + ": pins shop/item_sold 1-0-0, which no spec defines",
		filepath.FromSlash("sources/tv.yaml") + ": pins shop/item_viewed 0-9-0, which is deleted; the latest active version is 1-1-0",
		`no destination is named "nowhere"`,
		`"elsewhere" is not a destination of any source that sends this event (web)`,
	}
	for _, one := range want {
		if !strings.Contains(stderr, one) {
			t.Errorf("no %q in\n%s", one, stderr)
		}
	}
	if got := strings.Count(stderr, "error: ") + strings.Count(stderr, "warning: "); got != len(want) {
		t.Errorf("%d findings:\n%s", got, stderr)
	}
}

func TestValidateServerRegistryUnreachable(t *testing.T) {
	serverWorkspace(t, map[string]string{"sources/ios.yaml": pinsPublished}).Close()
	if _, _, err := runValidateOut(t); err == nil || !strings.Contains(err.Error(), "read the registry at http") {
		t.Errorf("%v", err)
	}
}

// TestLSPServerRegistry: an editor reports what validate does, and doesn't ask the server
// after every edit.
func TestLSPServerRegistry(t *testing.T) {
	ts := serverWorkspace(t, map[string]string{"sources/ios.yaml": pinsPublished})
	opts, err := lspWorkspace(nil)
	if err != nil || opts.SpecsDir != "" {
		t.Fatalf("%+v %v", opts, err)
	}
	var cache publishedCache
	found, err := cache.of(opts.Config)
	if err != nil || len(found.Events) != 2 {
		t.Fatalf("%+v %v", found, err)
	}
	opts.Published = found
	if report := spec.ValidateWorkspace(opts); len(report.Findings) != 0 {
		t.Errorf("%+v", report.Findings)
	}
	ts.Close()
	if again, err := cache.of(opts.Config); err != nil || again != found {
		t.Errorf("asked again: %v", err)
	}
	cache.forget()
	if _, err := cache.of(opts.Config); err == nil {
		t.Error("remembered after forgetting")
	}
	// Without the server, a reference to what it may have isn't reported.
	opts.Published, opts.Incomplete = nil, true
	if report := spec.ValidateWorkspace(opts); len(report.Findings) != 0 {
		t.Errorf("%+v", report.Findings)
	}
}
