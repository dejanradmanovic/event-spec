package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dejanradmanovic/event-spec/spec"
)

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
