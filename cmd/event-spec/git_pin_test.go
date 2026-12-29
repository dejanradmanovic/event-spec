package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/dejanradmanovic/event-spec/testutil"
)

// The remote has one event at the tag pullTestTag and two on main.
func TestGitCache_MustBeForThePin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	remote := pullTestBareRepo(t, map[string]string{
		"shop/first/1-0-0.yaml": pullEventYAML("shop", "first", "1-0-0", "active"),
	})
	work := filepath.Join(t.TempDir(), "work")
	testutil.RunGit(t, filepath.Dir(work), "clone", remote, work)
	second := filepath.Join(work, "specs", "shop", "second", "1-0-0.yaml")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte(pullEventYAML("shop", "second", "1-0-0", "active")), 0o644); err != nil {
		t.Fatal(err)
	}
	testutil.RunGit(t, work, "add", ".")
	testutil.RunGit(t, work, "commit", "-m", "second")
	testutil.RunGit(t, work, "push", "origin", "HEAD:main")

	run := func(cmd *cobra.Command, args ...string) (string, error) {
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	// Each test has a cache of its own, and pull and config change what it is for.
	setup := func(t *testing.T) (cache string, config func(ref string), pull func(works bool, args ...string)) {
		root := t.TempDir()
		cache = filepath.Join(t.TempDir(), "cache")
		withWorkDir(t, root)
		if err := os.Mkdir("sources", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("sources/web.yaml", []byte("name: web\nlanguage: go\nevents:\n  - \"**\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		config = func(ref string) { writePullWorkspaceConfig(t, root, remote, cache, ref) }
		pull = func(works bool, args ...string) {
			t.Helper()
			if out, err := run(newPullCmd(), args...); (err == nil) != works {
				t.Fatalf("pull %v: %v\n%s", args, err, out)
			}
		}
		return cache, config, pull
	}
	refused := func(t *testing.T, want string) {
		t.Helper()
		for name, cmd := range map[string]*cobra.Command{"validate": newValidateCmd(), "generate": newGenerateCmd()} {
			if out, err := run(cmd); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "event-spec pull") {
				t.Errorf("%s: want an error with %q, got %v\n%s", name, want, err, out)
			}
		}
	}
	reads := func(t *testing.T, want string) {
		t.Helper()
		if out, err := run(newValidateCmd()); err != nil || !strings.Contains(out, "validated "+want+" event spec(s)") {
			t.Errorf("validate: want %s event(s), got %v\n%s", want, err, out)
		}
		if out, err := run(newGenerateCmd(), "web", "--out", t.TempDir()); err != nil || !strings.Contains(out, "generated "+want+" event(s)") {
			t.Errorf("generate: want %s event(s), got %v\n%s", want, err, out)
		}
	}

	t.Run("refused pull into a new cache", func(t *testing.T) {
		_, config, pull := setup(t)
		config("typo")
		pull(false)
		refused(t, "isn't at registry.ref typo, because the last pull failed or is still running")
		config(pullTestTag)
		refused(t, "isn't at registry.ref "+pullTestTag)
		pull(true)
		reads(t, "1")
	})
	t.Run("changed config", func(t *testing.T) {
		_, config, pull := setup(t)
		config("")
		pull(true)
		reads(t, "2")
		config(pullTestTag)
		refused(t, "is for registry.branch main, but the config has registry.ref "+pullTestTag)
		pull(true)
		reads(t, "1")
	})
	t.Run("failed pull of the same pin", func(t *testing.T) {
		_, config, pull := setup(t)
		config(pullTestTag)
		pull(true)
		pull(false, "--ref", "typo")
		reads(t, "1")
	})
	t.Run("other version with --ref", func(t *testing.T) {
		_, config, pull := setup(t)
		config(pullTestTag)
		pull(true, "--ref", "main")
		reads(t, "2")
		pull(true)
		reads(t, "1")
	})
	t.Run("cache of an older event-spec", func(t *testing.T) {
		cache, config, pull := setup(t)
		config("")
		pull(true)
		config(pullTestTag)
		if err := os.Remove(filepath.Join(cache, ".git", "event-spec-pin")); err != nil {
			t.Fatal(err)
		}
		reads(t, "2")
	})
}
