package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewCmd_GitModeNote(t *testing.T) {
	for remote, want := range map[string]string{
		"https://user:SENTINEL@example.com/specs.git": "push to https://***@example.com/specs.git to publish",
		"https://example.com/specs.git":               "push to https://example.com/specs.git to publish",
	} {
		root := t.TempDir()
		config := "version: 1\nworkspace: test-workspace\nregistry:\n  mode: git\n  remote: " + remote + "\n  cache_dir: '" + filepath.Join(root, "cache") + "'\n"
		if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(config), 0o644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		cmd := newNewCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"shop/item_viewed", "--type", "track", "--status", "draft", "--workspace", root})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if text := out.String(); strings.Contains(text, "SENTINEL") || !strings.Contains(text, want) {
			t.Errorf("want %q and no credentials:\n%s", want, text)
		}
	}
}
