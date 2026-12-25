package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type lspClient struct {
	t    *testing.T
	w    io.Writer
	msgs chan map[string]any
	id   int
}

func (c *lspClient) send(msg map[string]any) {
	c.t.Helper()
	msg["jsonrpc"] = "2.0"
	body, _ := json.Marshal(msg)
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		c.t.Fatal(err)
	}
}

func (c *lspClient) next() map[string]any {
	c.t.Helper()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			c.t.Fatal("the server closed the stream")
		}
		return m
	case <-time.After(10 * time.Second):
		c.t.Fatal("no message from the server")
	}
	return nil
}

func (c *lspClient) request(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	c.send(map[string]any{"id": c.id, "method": method, "params": params})
	for {
		if m := c.next(); m["id"] == float64(c.id) {
			return m
		}
	}
}

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// TestLSPCommand runs event-spec lsp the way an editor does: opened on a folder inside the
// workspace, it finds the workspace, reports an invalid source, and generates code.
func TestLSPCommand(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir) // restores the directory the server changes to
	for name, body := range map[string]string{
		"event-spec.yaml":                    "version: 1\nworkspace: shop\n",
		"specs/shop/order_placed/1-0-0.yaml": "$schema: \"https://event-spec.io/schemas/event/v1\"\nname: order_placed\nversion: 1-0-0\nstatus: active\nnamespace: shop\ntype: track\nevent_name: Order Placed\nproperties:\n  total:\n    type: number\n    required: true\n",
		"sources/api.yaml":                   "name: api\nlanguage: go\noutput:\n  path: ./gen\n  package: events\n",
		"sources/bad.yaml":                   "name: bad\nlanguage: cobol\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	root := newRootCmd()
	root.SetArgs([]string{"lsp", "--stdio"})
	root.SetIn(inR)
	root.SetOut(outW)
	done := make(chan error, 1)
	go func() {
		done <- root.Execute()
		_ = outW.Close()
	}()
	c := &lspClient{t: t, w: inW, msgs: make(chan map[string]any, 100)}
	go func() {
		br := bufio.NewReader(outR)
		for {
			h, err := textproto.NewReader(br).ReadMIMEHeader()
			if err != nil {
				close(c.msgs)
				return
			}
			n, _ := strconv.Atoi(h.Get("Content-Length"))
			body := make([]byte, n)
			if _, err := io.ReadFull(br, body); err != nil {
				close(c.msgs)
				return
			}
			var m map[string]any
			_ = json.Unmarshal(body, &m)
			c.msgs <- m
		}
	}()

	resp := c.request("initialize", map[string]any{"rootUri": fileURI(filepath.Join(dir, "sources"))})
	if resp["error"] != nil {
		t.Fatalf("initialize: %v", resp["error"])
	}
	c.send(map[string]any{"method": "initialized", "params": map[string]any{}})

	bad := filepath.Join(dir, "sources", "bad.yaml")
	for {
		m := c.next()
		if m["method"] != "textDocument/publishDiagnostics" {
			continue
		}
		p := m["params"].(map[string]any)
		if uri, _ := url.Parse(p["uri"].(string)); uri == nil || !strings.EqualFold(filepath.Base(uri.Path), "bad.yaml") {
			t.Fatalf("diagnostics for %v, want only %s", p["uri"], bad)
		}
		if d := p["diagnostics"].([]any); len(d) != 1 || !strings.Contains(d[0].(map[string]any)["message"].(string), "cobol") {
			t.Fatalf("diagnostics = %v", d)
		}
		break
	}

	resp = c.request("workspace/executeCommand", map[string]any{"command": "event-spec.generate", "arguments": []any{"api"}})
	if resp["error"] != nil {
		t.Fatalf("generate: %v", resp["error"])
	}
	if out, _ := resp["result"].(map[string]any)["output"].(string); !strings.Contains(out, "api: generated 1 event(s)") {
		t.Errorf("generate output = %q", out)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "gen")); err != nil || len(entries) == 0 {
		t.Errorf("nothing generated in gen: %v", err)
	}

	c.request("shutdown", nil)
	c.send(map[string]any{"method": "exit"})
	if err := <-done; err != nil {
		t.Errorf("event-spec lsp: %v", err)
	}
	_ = inW.Close()
}
