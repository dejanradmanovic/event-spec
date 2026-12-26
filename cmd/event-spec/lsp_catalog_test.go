package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/internal/lsp"
)

func TestLSPCatalogLocal(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	for _, args := range [][]string{
		{"init", "shop"},
		{"new", "shop/viewed"},
		{"new", "version", "shop/viewed"},
		{"new", "source", "web", "--language", "go"},
		{"new", "destination", "amp", "--provider", "amplitude"},
	} {
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	c, err := lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if c.Registry.Mode != "local" || c.Registry.Error != "" {
		t.Errorf("registry = %+v", c.Registry)
	}
	if len(c.Events) != 1 || c.Events[0].Namespace != "shop" || c.Events[0].Name != "viewed" || len(c.Events[0].Versions) != 2 {
		t.Fatalf("events = %+v", c.Events)
	}
	v0, v1 := c.Events[0].Versions[0], c.Events[0].Versions[1]
	if v0.Version != "1-0-0" || v1.Version != "1-1-0" || v1.Status != "draft" || v0.ReadOnly || v0.Published != nil ||
		!sameFileURI(t, v0.URI, filepath.Join(dir, "specs", "shop", "viewed", "1-0-0.yaml")) {
		t.Errorf("versions = %+v", c.Events[0].Versions)
	}
	if len(c.Sources) != 1 || c.Sources[0].Name != "web" || c.Sources[0].Language != "go" ||
		!sameFileURI(t, c.Sources[0].URI, filepath.Join(dir, "sources", "web.yaml")) {
		t.Errorf("sources = %+v", c.Sources)
	}
	if len(c.Destinations) != 1 || c.Destinations[0].Provider != "amplitude" || c.Destinations[0].ReadOnly {
		t.Errorf("destinations = %+v", c.Destinations)
	}
}

func TestLSPCatalogGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	content := pullEventYAML("ecommerce", "product_viewed", "1-0-0", "active")
	remote := pullTestBareRepo(t, map[string]string{"ecommerce/product_viewed/1-0-0.yaml": content})
	root := t.TempDir()
	writePullWorkspaceConfig(t, root, remote, filepath.Join(t.TempDir(), "cache"), "")
	withWorkDir(t, root)
	if out, err := runRoot(t, "new", "source", "web", "--language", "go"); err != nil {
		t.Fatalf("new source: %v\n%s", err, out)
	}

	c, err := lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Registry.Error, "event-spec pull") || len(c.Events) != 0 || len(c.Sources) != 1 {
		t.Errorf("before a pull: %+v", c)
	}

	if out, err := lspPull(); err != nil || !strings.Contains(out, "Indexed 1 event(s)") {
		t.Fatalf("pull: %v\n%s", err, out)
	}
	c, err = lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if c.Registry.Mode != "git" || c.Registry.Remote != remote || c.Registry.Ref != "main" || len(c.Registry.Commit) != 40 || c.Registry.Error != "" {
		t.Errorf("registry = %+v", c.Registry)
	}
	const uri = "event-spec:/git/ecommerce/product_viewed/1-0-0.yaml"
	if len(c.Events) != 1 || len(c.Events[0].Versions) != 1 || c.Events[0].Versions[0].URI != uri || !c.Events[0].Versions[0].ReadOnly {
		t.Fatalf("events = %+v", c.Events)
	}
	if text, err := lspDocument(uri); err != nil || strings.ReplaceAll(text, "\r\n", "\n") != content {
		t.Errorf("document = %q, %v", text, err)
	}
	for _, bad := range []string{"event-spec:/git/../event-spec.yaml", "event-spec:/server/events/a/b/1-0-0.yaml", "file:///x.yaml"} {
		if _, err := lspDocument(bad); err == nil {
			t.Errorf("document %s: want an error", bad)
		}
	}

	_, cliErr := runPublish("x.yaml")
	_, lspErr := lspPublish([]string{"x.yaml"})
	if cliErr == nil || lspErr == nil || cliErr.Error() != lspErr.Error() {
		t.Errorf("publish in git mode: CLI %v, language server %v", cliErr, lspErr)
	}
}

func TestLSPCatalogServer(t *testing.T) {
	root := newPublishWorkspace(t)
	published := writePublishSpec(t, root, "1-0-0", "string")
	if out, err := lspPublish([]string{published}); err != nil {
		t.Fatalf("publish: %v\n%s", err, out)
	}
	draft := writePublishSpec(t, root, "1-1-0", "string")

	c, err := lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if c.Registry.Mode != "server" || c.Registry.Error != "" || c.Registry.URL == "" {
		t.Errorf("registry = %+v", c.Registry)
	}
	if len(c.Events) != 1 || len(c.Events[0].Versions) != 2 {
		t.Fatalf("events = %+v", c.Events)
	}
	v0, v1 := c.Events[0].Versions[0], c.Events[0].Versions[1]
	if !sameFileURI(t, v0.URI, published) || v0.ReadOnly || v0.Published == nil || !*v0.Published {
		t.Errorf("a published version with a file = %+v", v0)
	}
	if !sameFileURI(t, v1.URI, draft) || v1.Published == nil || *v1.Published {
		t.Errorf("a version not published yet = %+v", v1)
	}

	// Without its file, a published version is the server's read-only copy.
	if err := os.Remove(published); err != nil {
		t.Fatal(err)
	}
	c, _ = lspCatalog()
	v0 = c.Events[0].Versions[0]
	if v0.URI != "event-spec:/server/events/shop/item_viewed/1-0-0.yaml" || !v0.ReadOnly || !*v0.Published {
		t.Errorf("a published version without a file = %+v", v0)
	}
	text, err := lspDocument(v0.URI)
	if err != nil || !strings.Contains(text, "name: item_viewed") || !strings.Contains(text, "version: 1-0-0") {
		t.Errorf("document = %q, %v", text, err)
	}

	// A change to a published version is refused, with the CLI's message.
	changed := writePublishSpec(t, root, "1-0-0", "integer")
	_, cliErr := runPublish(changed)
	_, lspErr := lspPublish([]string{changed})
	if cliErr == nil || lspErr == nil || cliErr.Error() != lspErr.Error() {
		t.Errorf("a refused publish: CLI %v, language server %v", cliErr, lspErr)
	}
}

func TestLSPCatalogServerUnreachable(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	if out, err := runRoot(t, "init", "shop", "--registry", "server", "--url", "http://127.0.0.1:1"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	t.Setenv("EVENT_SPEC_API_KEY", "k")
	if out, err := runRoot(t, "new", "source", "web", "--language", "go"); err != nil {
		t.Fatalf("new source: %v\n%s", err, out)
	}
	c, err := lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if c.Registry.Error == "" || len(c.Sources) != 1 {
		t.Errorf("an unreachable server: %+v", c)
	}
}

func sameFileURI(t *testing.T, uri, path string) bool {
	t.Helper()
	return uri == lsp.FileURI(path)
}

func TestLSPCatalogUsage(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	for _, args := range [][]string{
		{"init", "shop"},
		{"new", "shop/viewed"},
		{"new", "shop/bought"},
		{"new", "source", "api", "--language", "go"},
		{"new", "source", "ios", "--language", "swift"},
		{"new", "source", "android", "--language", "kotlin"},
	} {
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	// api scans ./api and calls shop/viewed there, android scans ./android and calls
	// shop/bought there, and ios scans ./ios, which calls nothing.
	for name, body := range map[string]string{
		"sources/api.yaml":     "$schema: \"https://event-spec.io/schemas/source/v1\"\nname: api\nlanguage: go\nevents: [\"**\"]\noutput:\n  path: ./gen\naudit:\n  path: ./api\n",
		"sources/ios.yaml":     "$schema: \"https://event-spec.io/schemas/source/v1\"\nname: ios\nlanguage: swift\nevents: [\"shop/viewed\"]\noutput:\n  path: ./gen\naudit:\n  path: ./ios\n",
		"api/main.go":          "package api\n\nfunc use(es EventSpec) {\n\tes.Viewed(nil)\n}\n",
		"ios/App.swift":        "func use() {}\n",
		"sources/android.yaml": "$schema: \"https://event-spec.io/schemas/source/v1\"\nname: android\nlanguage: kotlin\nevents: [\"**\"]\noutput:\n  path: ./gen\naudit:\n  path: ./android\n",
		"android/App.kt":       "fun use(eventSpec: EventSpec) {\n    // eventSpec.viewed()\n    eventSpec.bought()\n}\n",
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c, err := lspCatalog()
	if err != nil {
		t.Fatal(err)
	}
	usage := map[string][]lsp.CatalogUsage{}
	for _, e := range c.Events {
		usage[e.Name] = e.Usage
	}
	// Sources are listed by name. android's commented-out call doesn't count.
	viewed := usage["viewed"]
	if len(viewed) != 3 || viewed[0].Source != "android" || viewed[0].Used ||
		viewed[1].Source != "api" || !viewed[1].Used || viewed[2].Source != "ios" || viewed[2].Used {
		t.Fatalf("viewed usage = %+v", viewed)
	}
	if len(viewed[1].Locations) != 1 || viewed[1].Locations[0].Line != 4 ||
		!sameFileURI(t, viewed[1].Locations[0].URI, filepath.Join(dir, "api", "main.go")) {
		t.Errorf("viewed locations = %+v", viewed[1].Locations)
	}
	// ios doesn't include shop/bought.
	bought := usage["bought"]
	if len(bought) != 2 || bought[0].Source != "android" || !bought[0].Used || bought[1].Source != "api" || bought[1].Used {
		t.Errorf("bought usage = %+v", bought)
	}
	if len(bought) > 0 && (len(bought[0].Locations) != 1 || bought[0].Locations[0].Line != 3) {
		t.Errorf("bought locations = %+v", bought[0].Locations)
	}
}

func TestLSPPublished(t *testing.T) {
	root := newPublishWorkspace(t)
	file := writePublishSpec(t, root, "1-0-0", "string")
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := lspPublished(file, content); ok || err != nil {
		t.Fatalf("before publishing: %v, %v", ok, err)
	}
	if _, err := lspPublish([]string{file}); err != nil {
		t.Fatal(err)
	}
	if ok, err := lspPublished(file, content); !ok || err != nil {
		t.Errorf("after publishing: %v, %v", ok, err)
	}
	next := writePublishSpec(t, root, "1-1-0", "string")
	nextContent, _ := os.ReadFile(next)
	if ok, err := lspPublished(next, nextContent); ok || err != nil {
		t.Errorf("an unpublished version: %v, %v", ok, err)
	}
}

func TestLSPPublishedLocal(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte("version: 1\nworkspace: t\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)
	if ok, err := lspPublished("x.yaml", []byte("name: x\n")); ok || err != nil {
		t.Errorf("local mode: %v, %v", ok, err)
	}
}
