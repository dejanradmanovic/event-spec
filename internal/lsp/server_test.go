package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/form"
	"github.com/dejanradmanovic/event-spec/spec"
)

func isSecretKey(kind string, path []any) bool { return form.IsSecret(kind, path) }

const eventSpec = `$schema: "https://event-spec.io/schemas/event/v1"
name: order_placed
version: 1-0-0
status: active
namespace: shop
type: track
event_name: Order Placed
properties:
  total:
    type: number
    required: true
`

// workspace writes a workspace whose one source has an invalid language, and returns its
// directory and a Workspace func for it.
func workspace(t *testing.T) (string, func(spec.Overlay) (spec.WorkspaceOptions, error)) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"event-spec.yaml":                       "version: 1\nworkspace: shop\n",
		"specs/shop/order_placed/1-0-0.yaml":    eventSpec,
		"sources/web.yaml":                      "name: web\nlanguage: cobol\n",
		"destinations/ga4.yaml":                 "name: ga4\nprovider: ga4\nconfig:\n  api_key: secret\n  measurement_id: G-1\n",
		".github/workflows/ci.yml":              "name: ci\non: push\n",
		"specs/shop/order_placed/notes.unknown": "",
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, func(overlay spec.Overlay) (spec.WorkspaceOptions, error) {
		cfgPath := filepath.Join(dir, "event-spec.yaml")
		cfg, err := overlay.LoadWorkspaceConfig(cfgPath)
		opts := spec.WorkspaceOptions{
			SpecsDir:        filepath.Join(dir, "specs"),
			SourcesDir:      filepath.Join(dir, "sources"),
			DestinationsDir: filepath.Join(dir, "destinations"),
		}
		if err != nil {
			return opts, err
		}
		opts.Config, opts.ConfigPath = cfg, cfgPath
		return opts, nil
	}
}

type client struct {
	t      *testing.T
	w      *writer
	msgs   chan map[string]any
	nextID int
	done   chan error
	closed bool
	// skipped holds the notifications request skipped, oldest first.
	skipped []map[string]any
}

func start(t *testing.T, cfg Config) *client {
	t.Helper()
	if cfg.Debounce == 0 {
		cfg.Debounce = 5 * time.Millisecond
	}
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	c := &client{t: t, w: &writer{w: clientW}, msgs: make(chan map[string]any, 100), done: make(chan error, 1)}
	go func() {
		err := Serve(serverR, serverW, cfg)
		_ = serverW.Close()
		c.done <- err
	}()
	go func() {
		br := bufio.NewReader(clientR)
		for {
			body, err := readMessage(br)
			if err != nil {
				close(c.msgs)
				return
			}
			var m map[string]any
			if json.Unmarshal(body, &m) == nil {
				c.msgs <- m
			}
		}
	}()
	t.Cleanup(func() {
		if !c.closed {
			c.request("shutdown", nil)
			c.notify("exit", nil)
		}
		select {
		case err := <-c.done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("the server didn't stop")
		}
		_ = clientW.Close()
	})
	return c
}

func (c *client) notify(method string, params any) {
	c.t.Helper()
	if err := c.w.write(map[string]any{"jsonrpc": "2.0", "method": method, "params": params}); err != nil {
		c.t.Fatal(err)
	}
}

// request sends a request and returns its response, skipping the notifications before it.
func (c *client) request(method string, params any) map[string]any {
	c.t.Helper()
	c.nextID++
	id := float64(c.nextID)
	if err := c.w.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		c.t.Fatal(err)
	}
	for {
		m := c.next()
		if m["id"] == id {
			return m
		}
		c.skipped = append(c.skipped, m)
	}
}

// sawNotification reports whether a request skipped a method notification since the last
// call, and forgets the notifications skipped.
func (c *client) sawNotification(method string) bool {
	seen := slices.ContainsFunc(c.skipped, func(m map[string]any) bool { return m["method"] == method })
	c.skipped = nil
	return seen
}

// waitFor waits for the next method notification.
func (c *client) waitFor(method string) map[string]any {
	c.t.Helper()
	for {
		if m := c.next(); m["method"] == method {
			return m
		}
	}
}

func (c *client) next() map[string]any {
	c.t.Helper()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			c.t.Fatal("the server closed the stream")
		}
		return m
	case <-time.After(5 * time.Second):
		c.t.Fatal("no message from the server")
	}
	return nil
}

// diagnostics waits for the next diagnostics published for uri.
func (c *client) diagnostics(uri string) []any {
	c.t.Helper()
	for {
		m := c.next()
		if m["method"] != "textDocument/publishDiagnostics" {
			continue
		}
		p := m["params"].(map[string]any)
		if p["uri"] == uri {
			return p["diagnostics"].([]any)
		}
	}
}

func (c *client) initialize(root string) {
	c.t.Helper()
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(root)})
	if resp["error"] != nil {
		c.t.Fatalf("initialize: %v", resp["error"])
	}
	c.notify("initialized", map[string]any{})
}

func (c *client) open(path, text string) string {
	uri := pathToURI(path)
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uri, "languageId": "yaml", "version": 1, "text": text,
	}})
	return uri
}

func TestDiagnostics(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)

	web := filepath.Join(dir, "sources", "web.yaml")
	diags := c.diagnostics(pathToURI(web))
	if len(diags) != 1 {
		t.Fatalf("want one diagnostic for web.yaml, got %v", diags)
	}
	d := diags[0].(map[string]any)
	rng := d["range"].(map[string]any)["start"].(map[string]any)
	if !strings.Contains(d["message"].(string), "language") || d["severity"] != float64(severityError) ||
		rng["line"] != float64(1) || rng["character"] != float64(0) {
		t.Errorf("diagnostic = %v", d)
	}

	// Unsaved text is what is checked: fixing it in the editor clears the diagnostic.
	uri := c.open(web, "name: web\nlanguage: go\n")
	if got := c.diagnostics(uri); len(got) != 0 {
		t.Errorf("after the fix, diagnostics = %v", got)
	}

	// A change that breaks the YAML is reported at its line.
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []any{map[string]any{"text": "name: web\nlanguage: [go\n"}},
	})
	got := c.diagnostics(uri)
	if len(got) != 1 {
		t.Fatalf("after breaking the YAML, diagnostics = %v", got)
	}
}

func TestDiagnosticsForTheWorkspaceConfig(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	c.diagnostics(pathToURI(filepath.Join(dir, "sources", "web.yaml")))

	uri := c.open(filepath.Join(dir, "event-spec.yaml"), "version: 1\nworkspace: shop\nvalidate:\n  format: xml\n")
	got := c.diagnostics(uri)
	if len(got) != 1 || !strings.Contains(got[0].(map[string]any)["message"].(string), "validate.format") {
		t.Errorf("diagnostics = %v", got)
	}

	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []any{map[string]any{"text": "version: [1\n"}},
	})
	got = c.diagnostics(uri)
	if len(got) != 1 || got[0].(map[string]any)["range"].(map[string]any)["start"].(map[string]any)["line"] != float64(0) {
		t.Errorf("a config that doesn't parse: diagnostics = %v", got)
	}
}

func labels(t *testing.T, resp map[string]any) []string {
	t.Helper()
	result, ok := resp["result"].(map[string]any)
	if !ok {
		t.Fatalf("completion: %v", resp)
	}
	var out []string
	for _, item := range result["items"].([]any) {
		out = append(out, item.(map[string]any)["label"].(string))
	}
	sort.Strings(out)
	return out
}

func complete(c *client, uri string, line, char int) map[string]any {
	return c.request("textDocument/completion", map[string]any{
		"textDocument": map[string]any{"uri": uri},
		"position":     map[string]any{"line": line, "character": char},
	})
}

func contains(list []string, want ...string) bool {
	set := map[string]bool{}
	for _, v := range list {
		set[v] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

func TestCompletion(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)

	src := c.open(filepath.Join(dir, "sources", "new.yaml"), "name: web\n\nlanguage: \nevents:\n  - \n")
	keys := labels(t, complete(c, src, 1, 0))
	if !contains(keys, "output", "destinations", "$schema") || contains(keys, "name") || contains(keys, "language") || contains(keys, "events") {
		t.Errorf("source keys = %v", keys)
	}
	if got := labels(t, complete(c, src, 2, 10)); !contains(got, "go", "typescript", "python") {
		t.Errorf("language values = %v", got)
	}

	// A destination's config completes its provider's keys, less those already set.
	dest := c.open(filepath.Join(dir, "destinations", "ga4.yaml"),
		"name: ga4\nprovider: ga4\nconfig:\n  api_key: secret\n  \n")
	got := labels(t, complete(c, dest, 4, 2))
	if !contains(got, "measurement_id", "firebase_app_id", "debug") || contains(got, "api_key") || contains(got, "name") {
		t.Errorf("ga4 config keys = %v", got)
	}
	if got := labels(t, complete(c, dest, 1, 10)); !contains(got, "ga4", "amplitude", "generic-http") {
		t.Errorf("provider values = %v", got)
	}

	ev := c.open(filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml"),
		eventSpec+"  coupon:\n    type: \n    \nhooks:\n  sampling:\n    strategy: \n")
	lines := strings.Split(eventSpec, "\n")
	n := len(lines) - 1 // the line "  coupon:" is on
	if got := labels(t, complete(c, ev, n+1, 10)); !contains(got, "string", "number", "boolean") {
		t.Errorf("property type values = %v", got)
	}
	if got := labels(t, complete(c, ev, n+2, 4)); !contains(got, "enum", "required", "pattern") || contains(got, "type") {
		t.Errorf("property keys = %v", got)
	}
	if got := labels(t, complete(c, ev, n+5, 14)); !reflect.DeepEqual(got, []string{"none", "random", "user_id_hash"}) {
		t.Errorf("sampling strategies = %v", got)
	}

	// A YAML file that isn't a workspace file gets nothing.
	ci := c.open(filepath.Join(dir, ".github", "workflows", "ci.yml"), "name: ci\n\n")
	if got := labels(t, complete(c, ci, 1, 0)); len(got) != 0 {
		t.Errorf("ci.yml completions = %v", got)
	}
}

func TestHover(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)

	uri := c.open(filepath.Join(dir, "sources", "web.yaml"), "name: web\nlanguage: go\noutput:\n  path: ./gen\n")
	hoverAt := func(line, char int) string {
		t.Helper()
		resp := c.request("textDocument/hover", map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     map[string]any{"line": line, "character": char},
		})
		result, _ := resp["result"].(map[string]any)
		if result == nil {
			return ""
		}
		return result["contents"].(map[string]any)["value"].(string)
	}
	if got := hoverAt(1, 3); !strings.Contains(got, "**language**") || !strings.Contains(got, "`typescript`") {
		t.Errorf("hover on language = %q", got)
	}
	if got := hoverAt(3, 4); !strings.Contains(got, "**path**") || !strings.Contains(got, "output directory") {
		t.Errorf("hover on output.path = %q", got)
	}
}

func TestExecuteCommand(t *testing.T) {
	dir, ws := workspace(t)
	var generated []string
	c := start(t, Config{Workspace: ws, Generate: func(sources []string) (string, error) {
		generated = sources
		if len(sources) == 1 && sources[0] == "broken" {
			return "", errors.New("no source named broken")
		}
		return "web: generated 1 event(s)\n", nil
	}})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	cmds := resp["result"].(map[string]any)["capabilities"].(map[string]any)["executeCommandProvider"].(map[string]any)["commands"]
	if !reflect.DeepEqual(cmds, []any{CommandValidate, CommandGenerate}) {
		t.Errorf("commands = %v", cmds)
	}
	c.notify("initialized", map[string]any{})

	exec := func(command string, args ...any) map[string]any {
		return c.request("workspace/executeCommand", map[string]any{"command": command, "arguments": args})
	}
	result := exec(CommandValidate)["result"].(map[string]any)
	if result["ok"] != false || result["errors"] != float64(1) {
		t.Errorf("validate = %v", result)
	}
	result = exec(CommandGenerate, "web")["result"].(map[string]any)
	if result["output"] != "web: generated 1 event(s)" || !reflect.DeepEqual(generated, []string{"web"}) {
		t.Errorf("generate = %v, sources %v", result, generated)
	}
	if resp := exec(CommandGenerate, "broken"); resp["error"] == nil {
		t.Errorf("a failed generate = %v", resp)
	}
	if resp := exec("event-spec.nope"); resp["error"] == nil {
		t.Errorf("an unknown command = %v", resp)
	}
}

func TestLifecycle(t *testing.T) {
	c := start(t, Config{})
	resp := c.request("textDocument/hover", map[string]any{})
	if e, _ := resp["error"].(map[string]any); e == nil || e["code"] != float64(codeNotInitialized) {
		t.Errorf("a request before initialize = %v", resp)
	}
	c.initialize(t.TempDir())
	if resp := c.request("nope/nope", nil); resp["error"].(map[string]any)["code"] != float64(codeMethodNotFound) {
		t.Errorf("an unknown method = %v", resp)
	}
	c.request("shutdown", nil)
	c.notify("exit", nil)
	c.closed = true
}

func TestExitWithoutShutdown(t *testing.T) {
	serverR, clientW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(serverR, io.Discard, Config{}) }()
	w := &writer{w: clientW}
	_ = w.write(map[string]any{"jsonrpc": "2.0", "method": "exit"})
	if err := <-done; err == nil {
		t.Error("exit before shutdown: want an error")
	}
}

func TestCursorAt(t *testing.T) {
	for _, tc := range []struct {
		text       string
		line, char int
		want       cursor
	}{
		{"name: web\n", 0, 9, cursor{key: "name", inValue: true, prefix: "web"}},
		{"output:\n  pa\n", 1, 4, cursor{path: []string{"output"}, keyIndent: 2, prefix: "pa"}},
		{"events:\n  - shop/*\n  - \n", 2, 4, cursor{path: []string{"events", "[]"}, inValue: true, keyIndent: 4}},
		{"events:\n- a\n- \n", 2, 2, cursor{path: []string{"events", "[]"}, inValue: true, keyIndent: 2}},
		{"properties:\n  total:\n    type: number\n\n    req\n", 4, 7,
			cursor{path: []string{"properties", "total"}, keyIndent: 4, prefix: "req"}},
		{"items:\n  - name: a\n    ki\n", 2, 6, cursor{path: []string{"items", "[]"}, keyIndent: 4, prefix: "ki"}},
	} {
		lines := strings.Split(tc.text, "\n")
		got := cursorAt(lines, tc.line, tc.char)
		got.siblings = nil
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q at %d:%d = %+v, want %+v", tc.text, tc.line, tc.char, got, tc.want)
		}
	}
}

func TestApplyChange(t *testing.T) {
	text := "name: web\nlanguage: go\n"
	got := applyChange(text, &lspRange{Start: position{Line: 1, Character: 10}, End: position{Line: 1, Character: 12}}, "python")
	if got != "name: web\nlanguage: python\n" {
		t.Errorf("applyChange = %q", got)
	}
	if got := applyChange(text, nil, "x"); got != "x" {
		t.Errorf("full change = %q", got)
	}
}

func TestURIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b", "c.yaml")
	back, ok := uriToPath(pathToURI(path))
	if !ok || back != cleanPath(path) {
		t.Errorf("round trip of %s = %s", path, back)
	}
	if _, ok := uriToPath("untitled:Untitled-1"); ok {
		t.Error("an untitled: URI is a file")
	}
}

func TestScaffoldCommands(t *testing.T) {
	dir, ws := workspace(t)
	var gotCommand string
	var gotArgs map[string]string
	written := filepath.Join(dir, "sources", "web.yaml")
	c := start(t, Config{Workspace: ws, Scaffold: func(command string, args map[string]string) (string, error) {
		gotCommand, gotArgs = command, args
		if args["name"] == "taken" {
			return "", errors.New("file already exists")
		}
		return written, nil
	}})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	cmds := resp["result"].(map[string]any)["capabilities"].(map[string]any)["executeCommandProvider"].(map[string]any)["commands"]
	want := []any{CommandValidate}
	for _, s := range ScaffoldCommands {
		want = append(want, s)
	}
	if !reflect.DeepEqual(cmds, want) {
		t.Errorf("commands = %v", cmds)
	}
	c.notify("initialized", map[string]any{})

	exec := func(command string, args ...any) map[string]any {
		return c.request("workspace/executeCommand", map[string]any{"command": command, "arguments": args})
	}
	result := exec(CommandNewSource, map[string]any{"name": "web", "language": "go"})["result"].(map[string]any)
	if result["path"] != written || result["uri"] != pathToURI(written) {
		t.Errorf("new source = %v", result)
	}
	if gotCommand != CommandNewSource || !reflect.DeepEqual(gotArgs, map[string]string{"name": "web", "language": "go"}) {
		t.Errorf("Scaffold got %s %v", gotCommand, gotArgs)
	}

	file := filepath.Join(dir, "specs", "a", "b", "1-0-0.yaml")
	exec(CommandNewVersion, map[string]any{"file": pathToURI(file)})
	if gotArgs["file"] != file {
		t.Errorf("a file URI reaches Scaffold as %q, want %q", gotArgs["file"], file)
	}

	for _, bad := range [][]any{
		{map[string]any{"name": "taken", "language": "go"}},
		{"web"},
		{map[string]any{"name": 1}},
		{map[string]any{}, map[string]any{}},
	} {
		if resp := exec(CommandNewSource, bad...); resp["error"] == nil {
			t.Errorf("new source %v = %v, want an error", bad, resp)
		}
	}
}

func TestCatalog(t *testing.T) {
	dir, ws := workspace(t)
	specFile := filepath.Join(dir, "specs", "shop", "viewed", "1-0-0.yaml")
	want := Catalog{
		Registry: CatalogRegistry{Mode: "git", Remote: "git@example.com:plan.git", Ref: "main", Commit: "abc123"},
		Events: []CatalogEvent{{Namespace: "shop", Name: "viewed", EventName: "Viewed", Versions: []CatalogVersion{
			{Version: "1-0-0", Status: "active", URI: "event-spec:/git/shop/viewed/1-0-0.yaml", ReadOnly: true},
		}}},
		Sources:      []CatalogSource{{Name: "web", Language: "go", Events: []string{"**"}, URI: pathToURI(filepath.Join(dir, "sources", "web.yaml"))}},
		Destinations: []CatalogDestination{},
	}
	var pulls, published []string
	c := start(t, Config{
		Workspace: ws,
		Catalog:   func() (Catalog, error) { return want, nil },
		Document: func(uri string) (string, error) {
			if uri == want.Events[0].Versions[0].URI {
				return "name: viewed\n", nil
			}
			return "", errors.New("no such document: " + uri)
		},
		Pull: func() (string, error) { pulls = append(pulls, "pull"); return "✓ Indexed 1 event(s).", nil },
		Publish: func(files []string) (string, error) {
			published = files
			if len(files) == 2 {
				return "", errors.New("event-spec publish requires registry.mode: server in event-spec.yaml")
			}
			return "published shop/viewed@1-0-0", nil
		},
		Scaffold: func(string, map[string]string) (string, error) { return specFile, nil },
	})
	resp := c.request("initialize", map[string]any{"rootUri": pathToURI(dir)})
	caps := resp["result"].(map[string]any)["capabilities"].(map[string]any)
	if caps["experimental"].(map[string]any)["eventSpec"].(map[string]any)["catalog"] != true {
		t.Errorf("capabilities don't announce the catalog: %v", caps["experimental"])
	}
	cmds := caps["executeCommandProvider"].(map[string]any)["commands"].([]any)
	if !slices.Contains(cmds, any(CommandPull)) || !slices.Contains(cmds, any(CommandPublish)) {
		t.Errorf("commands = %v", cmds)
	}
	c.notify("initialized", map[string]any{})

	resp = c.request(MethodCatalog, nil)
	raw, _ := json.Marshal(resp["result"])
	var got Catalog
	if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("catalog = %s, %v", raw, err)
	}

	resp = c.request(MethodDocument, map[string]any{"uri": want.Events[0].Versions[0].URI})
	if resp["result"].(map[string]any)["text"] != "name: viewed\n" {
		t.Errorf("document = %v", resp)
	}
	for _, uri := range []string{"event-spec:/git/nope.yaml", pathToURI(specFile)} {
		if resp := c.request(MethodDocument, map[string]any{"uri": uri}); resp["error"] == nil {
			t.Errorf("document %s = %v, want an error", uri, resp)
		}
	}

	exec := func(command string, args ...any) map[string]any {
		return c.request("workspace/executeCommand", map[string]any{"command": command, "arguments": args})
	}
	c.skipped = nil
	if resp := exec(CommandPull); resp["result"].(map[string]any)["output"] != "✓ Indexed 1 event(s)." || len(pulls) != 1 {
		t.Errorf("pull = %v", resp)
	}
	if !c.sawNotification(MethodCatalogChanged) {
		t.Error("no catalogChanged after a pull")
	}
	if resp := exec(CommandPublish, pathToURI(specFile)); resp["error"] != nil || !reflect.DeepEqual(published, []string{specFile}) {
		t.Errorf("publish = %v, files %v", resp, published)
	}
	if !c.sawNotification(MethodCatalogChanged) {
		t.Error("no catalogChanged after a publish")
	}
	resp = exec(CommandPublish, specFile, specFile)
	if e, _ := resp["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "requires registry.mode: server") {
		t.Errorf("a refused publish = %v, want the CLI's message", resp)
	}
	if resp := exec(CommandPublish); resp["error"] == nil {
		t.Errorf("publish with no files = %v, want an error", resp)
	}
	exec(CommandNewEvent, map[string]any{"event": "shop/viewed"})
	if !c.sawNotification(MethodCatalogChanged) {
		t.Error("no catalogChanged after a scaffold")
	}

	c.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": pathToURI(specFile)}})
	c.waitFor(MethodCatalogChanged)
	c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": pathToURI(specFile), "type": 3}}})
	c.waitFor(MethodCatalogChanged)
}

func TestNoCatalog(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	for _, method := range []string{MethodCatalog, MethodDocument} {
		resp := c.request(method, map[string]any{"uri": "event-spec:/git/a.yaml"})
		if e, _ := resp["error"].(map[string]any); e == nil || e["code"] != float64(codeMethodNotFound) {
			t.Errorf("%s without a catalog = %v", method, resp)
		}
	}
}

// formFields indexes a form's fields by dotted path.
func formFields(t *testing.T, form map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	var walk func(list any)
	walk = func(list any) {
		items, _ := list.([]any)
		for _, it := range items {
			f := it.(map[string]any)
			var parts []string
			for _, p := range f["path"].([]any) {
				parts = append(parts, fmt.Sprint(p))
			}
			out[strings.Join(parts, ".")] = f
			walk(f["fields"])
			walk(f["items"])
			walk(f["entries"])
		}
	}
	walk(form["fields"])
	return out
}

func formOf(t *testing.T, c *client, uri string) map[string]any {
	t.Helper()
	resp := c.request(MethodForm, map[string]any{"uri": uri})
	if resp["error"] != nil {
		t.Fatalf("form %s: %v", uri, resp["error"])
	}
	return resp["result"].(map[string]any)
}

func TestForm(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws, Scaffold: func(string, map[string]string) (string, error) { return "", nil }})
	c.initialize(dir)

	// An event spec: the schema's order, a map of properties, read-only identity.
	event := formOf(t, c, pathToURI(filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml")))
	if event["kind"] != "event" || event["readOnly"] != false {
		t.Errorf("event form = %v", event)
	}
	var order []string
	for _, f := range event["fields"].([]any) {
		order = append(order, f.(map[string]any)["key"].(string))
	}
	if strings.Join(order[:5], " ") != "$schema name display_name description version" {
		t.Errorf("field order = %v", order)
	}
	fields := formFields(t, event)
	if f := fields["version"]; f["readOnly"] != true || f["value"] != "1-0-0" || f["required"] != true {
		t.Errorf("version = %v", f)
	}
	// $schema changes, between the schema's versions; an event spec requires it.
	if f := fields["$schema"]; f["readOnly"] == true || f["type"] != "enum" || f["required"] != true ||
		!slices.Contains(f["enum"].([]any), any(spec.SchemaURL("event"))) {
		t.Errorf("$schema = %v", f)
	}
	if f := fields["status"]; f["type"] != "enum" || f["value"] != "active" || !slices.Contains(f["enum"].([]any), any("deprecated")) {
		t.Errorf("status = %v", f)
	}
	if f := fields["properties"]; f["type"] != "map" || f["template"] == nil {
		t.Errorf("properties = %v", f)
	}
	if f := fields["properties.total.type"]; f["type"] != "enum" || f["value"] != "number" {
		t.Errorf("properties.total.type = %v", f)
	}
	if f := fields["properties.total.required"]; f["type"] != "boolean" || f["value"] != true {
		t.Errorf("properties.total.required = %v", f)
	}
	actions := event["actions"].([]any)
	if len(actions) != 1 || actions[0].(map[string]any)["command"] != CommandNewVersion {
		t.Errorf("actions = %v", actions)
	}

	// A source: its finding is on the field it's about, as validate reports it.
	source := formOf(t, c, pathToURI(filepath.Join(dir, "sources", "web.yaml")))
	lang := formFields(t, source)["language"]
	findings, _ := lang["findings"].([]any)
	if source["kind"] != "source" || lang["type"] != "enum" || len(findings) == 0 {
		t.Errorf("language = %v, form findings %v", lang, source["findings"])
	}
	report := spec.ValidateWorkspace(func() spec.WorkspaceOptions { o, _ := ws(nil); return o }())
	var want, got []string
	for _, f := range report.Findings {
		if strings.HasSuffix(f.Path, "sources/web.yaml") {
			want = append(want, f.Message)
		}
	}
	for _, f := range formFields(t, source) {
		for _, fd := range anyList(f["findings"]) {
			got = append(got, fd.(map[string]any)["message"].(string))
		}
	}
	for _, fd := range anyList(source["findings"]) {
		got = append(got, fd.(map[string]any)["message"].(string))
	}
	sort.Strings(want)
	sort.Strings(got)
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("form findings %v, validate's %v", got, want)
	}

	// A destination: provider config, labels, and booleans that take a ${VAR} too.
	dest := formFields(t, formOf(t, c, pathToURI(filepath.Join(dir, "destinations", "ga4.yaml"))))
	if f := dest["config.api_key"]; f["label"] != "API key" || f["secret"] != true || f["value"] != "secret" || f["required"] != true {
		t.Errorf("config.api_key = %v", f)
	}
	if f := dest["config.debug"]; f["type"] != "boolean" || f["reference"] != true || f["set"] != false {
		t.Errorf("config.debug = %v", f)
	}

	// event-spec.yaml.
	wsForm := formOf(t, c, pathToURI(filepath.Join(dir, "event-spec.yaml")))
	if f := formFields(t, wsForm)["registry"]; wsForm["kind"] != "workspace" || f["type"] != "object" {
		t.Errorf("workspace form = %v", wsForm)
	}
	if f := formFields(t, wsForm)["registry.mode"]; f["type"] != "enum" {
		t.Errorf("registry.mode = %v", f)
	}
}

func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}

// TestFormDestinationConfigFollowsProvider: every built-in provider's config is described,
// including each key a scaffolded destination for it has.
func TestFormDestinationConfigFollowsProvider(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	for _, provider := range spec.DestinationProviders {
		content, err := spec.ScaffoldDestination("d-"+provider, provider)
		if err != nil {
			t.Fatal(err)
		}
		uri := c.open(filepath.Join(dir, "destinations", "d-"+provider+".yaml"), string(content))
		form := formOf(t, c, uri)
		fields := formFields(t, form)
		// event-spec and noop are set up in code: their config is free-form.
		wantConfig := "object"
		if provider == "event-spec" || provider == "noop" {
			wantConfig = "map"
		}
		if form["kind"] != "destination" || fields["provider"]["value"] != provider || fields["config"]["type"] != wantConfig {
			t.Errorf("%s: form = %v", provider, form)
			continue
		}
		var scaffolded struct {
			Config map[string]any `yaml:"config"`
		}
		if err := yaml.Unmarshal(content, &scaffolded); err != nil {
			t.Fatal(err)
		}
		for key := range scaffolded.Config {
			f := fields["config."+key]
			if f == nil || f["set"] != true {
				t.Errorf("%s: config.%s = %v", provider, key, f)
			}
			if isSecretKey("destination", []any{"config", key}) && f["secret"] != true {
				t.Errorf("%s: config.%s isn't secret", provider, key)
			}
		}
		if f, _ := fields["config"]["fields"].([]any); len(f) == 0 && wantConfig == "object" {
			t.Errorf("%s: config has no fields", provider)
		}
	}
}

func TestFormEdit(t *testing.T) {
	dir, ws := workspace(t)
	published := false
	c := start(t, Config{Workspace: ws, Published: func(string, []byte) (bool, error) { return published, nil }})
	c.initialize(dir)
	eventPath := filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml")
	edit := func(uri string, changes ...map[string]any) map[string]any {
		return c.request(MethodFormEdit, map[string]any{"uri": uri, "changes": changes})
	}
	apply := func(text string, resp map[string]any, uri string) string {
		t.Helper()
		if resp["error"] != nil {
			t.Fatalf("formEdit: %v", resp["error"])
		}
		for _, e := range resp["result"].(map[string]any)["changes"].(map[string]any)[uri].([]any) {
			em := e.(map[string]any)
			raw, _ := json.Marshal(em["range"])
			var r lspRange
			_ = json.Unmarshal(raw, &r)
			text = applyChange(text, &r, em["newText"].(string))
		}
		return text
	}

	uri := c.open(eventPath, eventSpec)
	got := apply(eventSpec, edit(uri,
		map[string]any{"path": []any{"status"}, "value": "deprecated"},
		map[string]any{"path": []any{"properties", "total", "required"}, "value": false},
	), uri)
	want := strings.Replace(strings.Replace(eventSpec, "status: active", "status: deprecated", 1), "    required: true", "    required: false", 1)
	if got != want {
		t.Errorf("edited:\n%s\nwant:\n%s", got, want)
	}

	for _, tc := range []struct {
		path  []any
		value any
		want  string
	}{
		{[]any{"version"}, "2-0-0", "can't be changed"},
		{[]any{}, "x", "needs a path"},
		{[]any{"tags", -1}, "x", "isn't a list index"},
	} {
		resp := edit(uri, map[string]any{"path": tc.path, "value": tc.value})
		if e, _ := resp["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), tc.want) {
			t.Errorf("%v = %v: %v, want %q", tc.path, tc.value, resp, tc.want)
		}
	}

	// A secret takes a ${VAR} reference only.
	destURI := pathToURI(filepath.Join(dir, "destinations", "ga4.yaml"))
	resp := edit(destURI, map[string]any{"path": []any{"config", "api_key"}, "value": "plain-secret"})
	if e, _ := resp["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "is a secret") {
		t.Errorf("a literal secret: %v", resp)
	}
	destText := "name: ga4\nprovider: ga4\nconfig:\n  api_key: secret\n  measurement_id: G-1\n"
	if got := apply(destText, edit(destURI, map[string]any{"path": []any{"config", "api_key"}, "value": "${GA4_API_KEY}"}), destURI); got != strings.Replace(destText, "api_key: secret", "api_key: ${GA4_API_KEY}", 1) {
		t.Errorf("a reference: %q", got)
	}

	// $schema changes, as to move a file to another version of its schema.
	if got := apply(destText, edit(destURI, map[string]any{"path": []any{"$schema"}, "value": spec.SchemaURL("destination")}), destURI); got != "$schema: "+spec.SchemaURL("destination")+"\n"+destText {
		t.Errorf("$schema: %q", got)
	}

	// A published version is read-only, and offers the next version instead.
	published = true
	form := formOf(t, c, uri)
	if form["readOnly"] != true || !strings.Contains(form["readOnlyReason"].(string), "1-0-0 is published") {
		t.Errorf("published form = %v", form)
	}
	resp = edit(uri, map[string]any{"path": []any{"status"}, "value": "deprecated"})
	if e, _ := resp["error"].(map[string]any); e == nil || !strings.Contains(e["message"].(string), "new version") {
		t.Errorf("editing a published version: %v", resp)
	}
}

func TestChoices(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	resp := c.request(MethodChoices, nil)
	got, _ := json.Marshal(resp["result"])
	var ch Choices
	if err := json.Unmarshal(got, &ch); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ch.Providers, spec.DestinationProviders) {
		t.Errorf("providers = %v, want what new destination takes, %v", ch.Providers, spec.DestinationProviders)
	}
	if !slices.Contains(ch.Languages, "kotlin") || !slices.Contains(ch.EventTypes, "track") ||
		!slices.Contains(ch.Statuses, "draft") || !reflect.DeepEqual(ch.RegistryModes, []string{"local", "git", "server"}) {
		t.Errorf("choices = %+v", ch)
	}
}

// TestFormChoices: a source's events, version pins and destinations offer what the workspace
// has, and still take any value; the index is read once until a file changes.
func TestFormChoices(t *testing.T) {
	dir, ws := workspace(t)
	src := filepath.Join(dir, "sources", "app.yaml")
	if err := os.WriteFile(src, []byte("name: app\nlanguage: go\nevents: [shop/**]\ndestinations: [ga4]\nversion_pinning:\n  shop/order_placed: 1-0-0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	index := Catalog{
		Events: []CatalogEvent{
			{Namespace: "shop", Name: "order_placed", Versions: []CatalogVersion{{Version: "1-0-0"}, {Version: "1-1-0"}}},
			{Namespace: "auth", Name: "signed_in", Versions: []CatalogVersion{{Version: "1-0-0"}}},
		},
		Destinations: []CatalogDestination{{Name: "ga4"}, {Name: "amp"}},
	}
	c := start(t, Config{Workspace: ws, Index: func() (Catalog, error) { calls++; return index, nil }})
	c.initialize(dir)

	form := formOf(t, c, pathToURI(src))
	fields := formFields(t, form)
	enum := func(f map[string]any) []string {
		var out []string
		for _, v := range f["enum"].([]any) {
			out = append(out, v.(string))
		}
		return out
	}
	if f := fields["events.0"]; f["type"] != "enum" || f["allowOther"] != true ||
		strings.Join(enum(f), " ") != "** shop/** auth/** shop/order_placed auth/signed_in" {
		t.Errorf("events.0 = %v", f)
	}
	if tmpl := fields["events"]["template"].(map[string]any); tmpl["type"] != "enum" {
		t.Errorf("events template = %v", tmpl)
	}
	if f := fields["destinations.0"]; strings.Join(enum(f), " ") != "ga4 amp" || f["allowOther"] != true {
		t.Errorf("destinations.0 = %v", f)
	}
	if f := fields["version_pinning"]; fmt.Sprint(f["keys"]) != "[shop/order_placed auth/signed_in]" {
		t.Errorf("version_pinning = %v", f)
	}
	if f := fields["version_pinning.shop/order_placed"]; strings.Join(enum(f), " ") != "1-0-0 1-1-0" {
		t.Errorf("version pin = %v", f)
	}
	// The language, from the schema, is unchanged.
	if f := fields["language"]; f["allowOther"] == true {
		t.Errorf("language = %v", f)
	}

	formOf(t, c, pathToURI(src))
	if calls != 1 {
		t.Errorf("index read %d times, want once", calls)
	}
	c.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": pathToURI(src), "type": 2}}})
	formOf(t, c, pathToURI(src))
	if calls != 2 {
		t.Errorf("index read %d times after a change, want twice", calls)
	}
}

// testIndex is the workspace's events and destinations for the completion and choice tests.
var testIndex = Catalog{
	Events: []CatalogEvent{
		{Namespace: "shop", Name: "order_placed", Versions: []CatalogVersion{{Version: "1-0-0"}, {Version: "1-1-0"}}},
		{Namespace: "auth", Name: "signed_in", Versions: []CatalogVersion{{Version: "1-0-0"}}},
	},
	Destinations: []CatalogDestination{{Name: "ga4-eu", Provider: "ga4"}, {Name: "amp", Provider: "amplitude"}},
}

// TestWorkspaceCompletion: in a source or an event spec, completion offers what the form's
// choices offer, where the file names an event, a version, a destination or a property.
func TestWorkspaceCompletion(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws, Index: func() (Catalog, error) { return testIndex, nil }})
	c.initialize(dir)

	src := c.open(filepath.Join(dir, "sources", "app.yaml"),
		"name: app\nlanguage: go\nevents:\n  - \ndestinations:\n  - \nversion_pinning:\n  shop/order_placed: \n  \n")
	if got := labels(t, complete(c, src, 3, 4)); !reflect.DeepEqual(got,
		[]string{"**", "auth/**", "auth/signed_in", "shop/**", "shop/order_placed"}) {
		t.Errorf("events item = %v", got)
	}
	if got := labels(t, complete(c, src, 5, 4)); !reflect.DeepEqual(got, []string{"amp", "ga4-eu"}) {
		t.Errorf("destinations item = %v", got)
	}
	if got := labels(t, complete(c, src, 7, 21)); !reflect.DeepEqual(got, []string{"1-0-0", "1-1-0"}) {
		t.Errorf("version pin = %v", got)
	}
	// A pin's key: the events not pinned yet, followed by ": ".
	list := complete(c, src, 8, 2)
	if got := labels(t, list); !reflect.DeepEqual(got, []string{"auth/signed_in"}) {
		t.Errorf("version_pinning keys = %v", got)
	}
	if insert := list["result"].(map[string]any)["items"].([]any)[0].(map[string]any)["insertText"]; insert != "auth/signed_in: " {
		t.Errorf("insertText = %v", insert)
	}

	ev := c.open(filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml"),
		eventSpec+"  coupon:\n    type: string\ndestinations:\n  - \nprovider_overrides:\n  amp:\n    event_name: x\n  \n  ga4:\n    property_map:\n      total: value\n      \n")
	n := len(strings.Split(eventSpec, "\n")) - 1 // the line "  coupon:" is on
	if got := labels(t, complete(c, ev, n+3, 4)); !reflect.DeepEqual(got, []string{"amp", "ga4-eu"}) {
		t.Errorf("event destinations item = %v", got)
	}
	// An override's key: destination names, then the provider types, less those set.
	if got := labels(t, complete(c, ev, n+7, 2)); !reflect.DeepEqual(got, []string{"amplitude", "ga4-eu"}) {
		t.Errorf("provider_overrides keys = %v", got)
	}
	// A property map's key: the event's properties not mapped yet.
	if got := labels(t, complete(c, ev, n+11, 6)); !reflect.DeepEqual(got, []string{"coupon"}) {
		t.Errorf("property_map keys = %v", got)
	}
	// Elsewhere, completion is the schema's, as before.
	if got := labels(t, complete(c, ev, n+1, 10)); !contains(got, "string", "number") {
		t.Errorf("property type values = %v", got)
	}
}

// TestFormChoicesOverrides: an event's form offers its provider overrides' keys, and in each
// property map, the event's properties.
func TestFormChoicesOverrides(t *testing.T) {
	dir, ws := workspace(t)
	ev := filepath.Join(dir, "specs", "shop", "order_placed", "1-0-0.yaml")
	if err := os.WriteFile(ev, []byte(eventSpec+"  coupon:\n    type: string\nprovider_overrides:\n  ga4:\n    property_map:\n      total: value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := start(t, Config{Workspace: ws, Index: func() (Catalog, error) { return testIndex, nil }})
	c.initialize(dir)

	fields := formFields(t, formOf(t, c, pathToURI(ev)))
	if f := fields["provider_overrides"]; fmt.Sprint(f["keys"]) != "[ga4-eu amp ga4 amplitude]" {
		t.Errorf("provider_overrides keys = %v", f["keys"])
	}
	if f := fields["provider_overrides.ga4.property_map"]; fmt.Sprint(f["keys"]) != "[total coupon]" {
		t.Errorf("property_map keys = %v", f["keys"])
	}
}

// TestFormChoicesRegistry: with a server registry, reading the catalog reads the index again,
// and a read while the registry can't be reached isn't kept.
func TestFormChoicesRegistry(t *testing.T) {
	dir, ws := workspace(t)
	src := filepath.Join(dir, "sources", "app.yaml")
	if err := os.WriteFile(src, []byte("name: app\nlanguage: go\nevents: [shop/**]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls, down := 0, true
	index := func() (Catalog, error) {
		calls++
		c := Catalog{Registry: CatalogRegistry{Mode: "server"}, Events: []CatalogEvent{{Namespace: "shop", Name: "order_placed"}}}
		if down {
			c.Registry.Error = "connection refused"
		}
		return c, nil
	}
	c := start(t, Config{Workspace: ws, Index: index, Catalog: func() (Catalog, error) { return Catalog{}, nil }})
	c.initialize(dir)

	formOf(t, c, pathToURI(src))
	formOf(t, c, pathToURI(src))
	if calls != 2 {
		t.Errorf("index read %d times while the registry is down, want every time", calls)
	}
	down = false
	formOf(t, c, pathToURI(src))
	formOf(t, c, pathToURI(src))
	if calls != 3 {
		t.Errorf("index read %d times, want 3", calls)
	}
	c.request(MethodCatalog, nil)
	formOf(t, c, pathToURI(src))
	if calls != 4 {
		t.Errorf("index read %d times after Refresh, want 4", calls)
	}
}

// TestFormPublishesNothing: describing a form publishes no diagnostics. A client asks for the
// form again when diagnostics change, so publishing would make it ask forever.
func TestFormPublishesNothing(t *testing.T) {
	dir, ws := workspace(t)
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	web := filepath.Join(dir, "sources", "web.yaml")
	if len(c.diagnostics(pathToURI(web))) == 0 {
		t.Fatal("web.yaml has a finding")
	}
	c.sawNotification("") // forget what came before
	for range 3 {
		form := formOf(t, c, pathToURI(web))
		if findings, _ := formFields(t, form)["language"]["findings"].([]any); len(findings) == 0 {
			t.Fatal("the form lost its findings")
		}
	}
	if c.sawNotification("textDocument/publishDiagnostics") {
		t.Error("describing a form published diagnostics")
	}
}

// TestValidateSource: validating a source reports what concerns it alone: its own file, the
// event specs it includes and the destinations it sends to.
func TestValidateSource(t *testing.T) {
	dir, ws := workspace(t)
	for name, body := range map[string]string{
		// Sends shop events to ga4: the broken event spec below concerns it.
		"sources/app.yaml": "name: app\nlanguage: go\nevents: [shop/**]\ndestinations: [ga4]\n",
		// Sends only auth events: neither web's language nor the shop event concerns it.
		"sources/api.yaml":                  "name: api\nlanguage: go\nevents: [auth/**]\n",
		"specs/shop/cart_viewed/1-0-0.yaml": strings.Replace(eventSpec, "name: order_placed", "name: cart_viewed", 1) + "bogus: 1\n",
		"specs/auth/signed_in/1-0-0.yaml":   strings.NewReplacer("name: order_placed", "name: signed_in", "namespace: shop", "namespace: auth").Replace(eventSpec),
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := start(t, Config{Workspace: ws})
	c.initialize(dir)
	exec := func(args ...any) map[string]any {
		return c.request("workspace/executeCommand", map[string]any{"command": CommandValidate, "arguments": args})
	}
	whole := exec()["result"].(map[string]any)
	app := exec("app")["result"].(map[string]any)
	api := exec("api")["result"].(map[string]any)
	web := exec("web")["result"].(map[string]any)
	if whole["errors"].(float64) < 2 {
		t.Fatalf("the workspace = %v", whole)
	}
	if app["errors"] != float64(1) || api["errors"] != float64(0) || api["ok"] != true || web["errors"].(float64) < 2 {
		t.Errorf("app = %v, api = %v, web = %v (workspace %v)", app, api, web, whole)
	}
	if resp := exec("nope"); resp["error"] == nil {
		t.Errorf("an unknown source = %v", resp)
	}
}

// A client can name the folder to work on in initializationOptions, over its workspace folders.
func TestInitializeRootOption(t *testing.T) {
	want, other := t.TempDir(), t.TempDir()
	tests := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"option", map[string]any{
			"workspaceFolders":      []any{map[string]any{"uri": pathToURI(other)}},
			"initializationOptions": map[string]any{"root": pathToURI(want)},
		}, want},
		{"folders", map[string]any{
			"workspaceFolders": []any{map[string]any{"uri": pathToURI(want)}},
			"rootUri":          pathToURI(other),
		}, want},
		{"rootUri", map[string]any{"rootUri": pathToURI(want)}, want},
		{"option path", map[string]any{
			"rootUri": pathToURI(other), "initializationOptions": map[string]any{"root": want},
		}, want},
		{"option relative to the folder", map[string]any{
			"workspaceFolders":      []any{map[string]any{"uri": pathToURI(other)}},
			"initializationOptions": map[string]any{"root": "tracking/plan"},
		}, filepath.Join(other, "tracking", "plan")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			c := start(t, Config{Open: func(root string) error { got = root; return nil }})
			if resp := c.request("initialize", tt.params); resp["error"] != nil {
				t.Fatalf("initialize: %v", resp["error"])
			}
			if got != cleanPath(tt.want) {
				t.Errorf("root = %q, want %q", got, tt.want)
			}
		})
	}
}
