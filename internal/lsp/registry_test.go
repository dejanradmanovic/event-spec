package lsp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

// TestServerRegistryDiagnostics: a source can pin what only a server registry has. While that
// can't be read, the user is told, and a pin that may be right isn't an error.
func TestServerRegistryDiagnostics(t *testing.T) {
	dir, ws := workspace(t)
	down := true
	c := start(t, Config{Workspace: ws, Registry: func(*spec.WorkspaceConfig) (*spec.Published, error) {
		if down {
			return nil, errors.New("connection refused")
		}
		return &spec.Published{Events: []spec.EventDef{{Namespace: "shop", Name: "item_viewed", Version: "1-0-0", Status: spec.StatusActive}}}, nil
	}})
	c.initialize(dir)
	if m := c.waitFor("window/showMessage"); !strings.Contains(m["params"].(map[string]any)["message"].(string), "connection refused") {
		t.Errorf("%v", m)
	}
	check := func() string {
		resp := c.request("workspace/executeCommand", map[string]any{"command": CommandValidate, "arguments": []any{"tv"}})
		result, ok := resp["result"].(map[string]any)
		if !ok {
			t.Fatal(resp)
		}
		if result["errors"] == float64(0) {
			return ""
		}
		return "errors"
	}
	tv := filepath.Join(dir, "sources", "tv.yaml")
	pins := func(event string) {
		if err := os.WriteFile(tv, []byte("name: tv\nlanguage: kotlin\nversion_pinning:\n  shop/"+event+": 1-0-0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pins("item_sold")
	if got := check(); got != "" {
		t.Error("an error about what may be in the registry")
	}
	down = false
	if got := check(); got == "" {
		t.Error("no error for an event that is nowhere")
	}
	pins("item_viewed")
	if got := check(); got != "" {
		t.Error("an error about an event in the registry")
	}
}
