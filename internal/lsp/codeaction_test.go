package lsp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func actionTitles(t *testing.T, resp map[string]any) []string {
	t.Helper()
	if resp["error"] != nil {
		t.Fatalf("codeAction: %v", resp["error"])
	}
	var titles []string
	for _, a := range resp["result"].([]any) {
		titles = append(titles, a.(map[string]any)["title"].(string))
	}
	return titles
}

func codeActionsFor(c *client, uri string) map[string]any {
	return c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"range":        map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 0, "character": 0}},
		"context":      map[string]any{"diagnostics": []any{}},
	})
}

func TestCodeActionsAreOffByDefault(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws, Generate: func([]string) (string, error) { return "", nil }})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	if _, ok := resp["result"].(map[string]any)["capabilities"].(map[string]any)["codeActionProvider"]; ok {
		t.Error("codeActionProvider without initializationOptions.codeActions")
	}
	c.notify("initialized", map[string]any{})
	path := filepath.Join(dir, "sources", "web.yaml")
	uri := c.open(path, "name: web\nlanguage: cobol\n")
	if got := actionTitles(t, codeActionsFor(c, uri)); len(got) != 0 {
		t.Errorf("code actions = %v, want none", got)
	}
}

func TestCodeActions(t *testing.T) {
	dir, ws := workspace(t)
	written := filepath.Join(dir, "specs", "shop", "order_placed", "1-1-0.yaml")
	var scaffolded map[string]string
	c := start(t, Config{
		Workspace: ws,
		Generate:  func([]string) (string, error) { return "generated", nil },
		Scaffold: func(_ string, args map[string]string) (string, error) {
			scaffolded = args
			return written, nil
		},
		Pull:    func() (string, error) { return "", nil },
		Publish: func([]string) (string, error) { return "", nil },
	})
	resp := c.request("initialize", map[string]any{
		"rootUri":               pathToURI(dir),
		"initializationOptions": map[string]any{"codeActions": true},
		"capabilities":          map[string]any{"window": map[string]any{"showDocument": map[string]any{"support": true}}},
	})
	provider := resp["result"].(map[string]any)["capabilities"].(map[string]any)["codeActionProvider"]
	if !reflect.DeepEqual(provider, map[string]any{"codeActionKinds": []any{"source"}}) {
		t.Errorf("codeActionProvider = %v", provider)
	}
	c.notify("initialized", map[string]any{})

	source := c.open(filepath.Join(dir, "sources", "web.yaml"), "name: web\nlanguage: cobol\n")
	want := []string{
		"Event Spec: Validate the source web", "Event Spec: Generate the source web",
		"Event Spec: Validate the workspace", "Event Spec: Generate every source",
	}
	if got := actionTitles(t, codeActionsFor(c, source)); !reflect.DeepEqual(got, want) {
		t.Errorf("a source's code actions = %v, want %v", got, want)
	}

	event := c.open(filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml"), eventSpec)
	resp = codeActionsFor(c, event)
	want = []string{
		"Event Spec: New minor version of this event", "Event Spec: New major version of this event",
		"Event Spec: New patch version of this event",
		"Event Spec: Validate the workspace", "Event Spec: Generate every source",
	}
	if got := actionTitles(t, resp); !reflect.DeepEqual(got, want) {
		t.Errorf("an event spec's code actions = %v, want %v", got, want)
	}

	// The action's command runs as the client sends it, and the server opens the file it wrote.
	cmd := resp["result"].([]any)[1].(map[string]any)["command"].(map[string]any)
	result := c.request("workspace/executeCommand", map[string]any{"command": cmd["command"], "arguments": cmd["arguments"]})
	if result["error"] != nil {
		t.Fatalf("new version: %v", result["error"])
	}
	if scaffolded["bump"] != "major" || scaffolded["file"] != filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml") {
		t.Errorf("Scaffold got %v", scaffolded)
	}
	var show map[string]any
	for _, m := range c.skipped {
		if m["method"] == "window/showDocument" {
			show = m
		}
	}
	if show == nil {
		t.Fatal("no window/showDocument")
	}
	if p := show["params"].(map[string]any); p["uri"] != pathToURI(written) || p["takeFocus"] != true {
		t.Errorf("showDocument = %v", p)
	}
	// The client's response to it gets no answer, and the server goes on.
	if err := c.w.write(map[string]any{"jsonrpc": "2.0", "id": show["id"], "result": map[string]any{"success": true}}); err != nil {
		t.Fatal(err)
	}
	c.skipped = nil
	if got := actionTitles(t, codeActionsFor(c, source)); len(got) == 0 {
		t.Error("no code actions after the showDocument response")
	}
	for _, m := range c.skipped {
		if m["id"] == show["id"] {
			t.Errorf("the server answered the client's response: %v", m)
		}
	}

	// Outside the workspace's files there are none.
	other := c.open(filepath.Join(dir, ".github", "workflows", "ci.yml"), "name: ci\n")
	if got := actionTitles(t, codeActionsFor(c, other)); len(got) != 0 {
		t.Errorf("code actions on a file outside the workspace = %v", got)
	}
}

func TestCodeActionsByRegistry(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   []string
	}{
		{"version: 1\nworkspace: shop\nregistry:\n  mode: git\n  remote: https://example.com/plan.git\n", []string{
			"Event Spec: New minor version of this event", "Event Spec: New major version of this event",
			"Event Spec: New patch version of this event",
			"Event Spec: Validate the workspace", "Event Spec: Pull the git registry",
		}},
		{"version: 1\nworkspace: shop\nregistry:\n  mode: server\n  url: https://registry.example.com\n", []string{
			"Event Spec: Publish this event spec", "Event Spec: Validate the workspace",
		}},
	} {
		dir, ws := workspace(t)
		if err := os.WriteFile(filepath.Join(dir, "event-spec.yaml"), []byte(tc.config), 0o644); err != nil {
			t.Fatal(err)
		}
		c := start(t, Config{
			Workspace: ws,
			Scaffold:  func(string, map[string]string) (string, error) { return "", nil },
			Pull:      func() (string, error) { return "", nil },
			Publish:   func([]string) (string, error) { return "", nil },
		})
		c.request("initialize", map[string]any{
			"rootUri": pathToURI(dir), "initializationOptions": map[string]any{"codeActions": true},
		})
		c.notify("initialized", map[string]any{})
		event := c.open(filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml"), eventSpec)
		// The registry mode comes from the first validation.
		c.waitFor("textDocument/publishDiagnostics")
		if got := actionTitles(t, codeActionsFor(c, event)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%scode actions = %v, want %v", tc.config, got, tc.want)
		}
	}
}

func TestRequireWorkspace(t *testing.T) {
	dir, ws := workspace(t)
	config := filepath.Join(dir, "event-spec.yaml")
	body, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	c := start(t, Config{Workspace: ws})
	c.request("initialize", map[string]any{
		"rootUri": pathToURI(dir), "initializationOptions": map[string]any{"requireWorkspace": true},
	})
	c.notify("initialized", map[string]any{})
	path := filepath.Join(dir, "sources", "web.yaml")
	uri := c.open(path, "name: web\nlanguage: cobol\n")
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []any{map[string]any{"text": "name: web\nlanguage: fortran\n"}},
	})
	time.Sleep(50 * time.Millisecond)
	if items := complete(c, uri, 1, len("language: "))["result"].(map[string]any)["items"].([]any); len(items) != 0 {
		t.Errorf("completion without a workspace = %v", items)
	}
	if resp := c.request("textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": map[string]any{"line": 1, "character": 1},
	}); resp["result"] != nil {
		t.Errorf("hover without a workspace = %v", resp["result"])
	}
	if c.sawNotification("textDocument/publishDiagnostics") {
		t.Error("diagnostics without a workspace")
	}

	// Once the folder has event-spec.yaml, saving a file wakes the server, which validates
	// the files it followed meanwhile.
	if err := os.WriteFile(config, body, 0o644); err != nil {
		t.Fatal(err)
	}
	c.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uri}})
	if diags := c.diagnostics(uri); len(diags) == 0 {
		t.Error("no diagnostics for the invalid language once the workspace exists")
	}
}

// A client that opens files the server asks it to, but doesn't say so in its capabilities,
// says so in initializationOptions.showDocument. Without either, the server doesn't ask.
func TestShowDocumentOption(t *testing.T) {
	for _, tc := range []struct {
		options map[string]any
		want    bool
	}{
		{map[string]any{"codeActions": true}, false},
		{map[string]any{"codeActions": true, "showDocument": true}, true},
	} {
		dir, ws := workspace(t)
		written := filepath.Join(dir, "specs", "shop", "cart_viewed", "1-0-0.yaml")
		c := start(t, Config{
			Workspace: ws,
			Scaffold:  func(string, map[string]string) (string, error) { return written, nil },
		})
		c.request("initialize", map[string]any{"rootUri": pathToURI(dir), "initializationOptions": tc.options})
		c.notify("initialized", map[string]any{})
		c.skipped = nil
		resp := c.request("workspace/executeCommand", map[string]any{
			"command": CommandNewEvent, "arguments": []any{map[string]any{"event": "shop/cart_viewed"}},
		})
		if resp["error"] != nil {
			t.Fatalf("new event: %v", resp["error"])
		}
		shown := false
		for _, m := range c.skipped {
			if m["method"] == "window/showDocument" {
				shown = m["params"].(map[string]any)["uri"] == pathToURI(written)
			}
		}
		if shown != tc.want {
			t.Errorf("options %v: showDocument sent = %v, want %v", tc.options, shown, tc.want)
		}
	}
}
