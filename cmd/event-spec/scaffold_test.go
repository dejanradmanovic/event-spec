package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/internal/lsp"
	"github.com/dejanradmanovic/event-spec/spec"
)

// runRoot runs the CLI with args, as main does, and returns what it printed.
func runRoot(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestScaffoldedWorkspaceValidatesAndGenerates(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)

	steps := [][]string{
		{"init", "shop"},
		{"new", "ecommerce/checkout_started", "--status", "active"},
		{"new", "version", "ecommerce/checkout_started"},
		{"new", "version", "ecommerce/checkout_started", "--major"},
	}
	for _, lang := range spec.SourceLanguages {
		steps = append(steps, []string{"new", "source", "app-" + lang, "--language", lang})
	}
	for _, p := range spec.DestinationProviders {
		steps = append(steps, []string{"new", "destination", "dest-" + p, "--provider", p})
	}
	for _, args := range steps {
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	for _, v := range []string{"1-0-0", "1-1-0", "2-0-0"} {
		if _, err := os.Stat(filepath.Join(dir, "specs", "ecommerce", "checkout_started", v+".yaml")); err != nil {
			t.Errorf("version %s: %v", v, err)
		}
	}
	if out, err := runRoot(t, "validate", "--strict"); err != nil {
		t.Fatalf("validate --strict: %v\n%s", err, out)
	}
	for _, lang := range spec.SourceLanguages {
		if out, err := runRoot(t, "generate", "app-"+lang); err != nil {
			t.Errorf("generate app-%s: %v\n%s", lang, err, out)
		}
	}
}

func TestScaffoldingRefusesWhatItCantWrite(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	if _, err := runRoot(t, "init"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"init"}, "already exists"},
		{[]string{"init", "x", "--registry", "git"}, "clone URL"},
		{[]string{"new", "source", "web", "--language", "cobol"}, "unknown language"},
		{[]string{"new", "source", "../web", "--language", "go"}, "invalid source name"},
		{[]string{"new", "destination", "d", "--provider", "nope"}, "unknown provider"},
		{[]string{"new", "version", "ecommerce/missing"}, "no event"},
		{[]string{"new", "version", "a/b", "--major", "--patch"}, "pick one"},
	} {
		out, err := runRoot(t, tc.args...)
		if err == nil || !strings.Contains(err.Error()+out, tc.want) {
			t.Errorf("%v: err %v, want %q", tc.args, err, tc.want)
		}
	}
	if _, err := runRoot(t, "new", "source", "web", "--language", "go"); err != nil {
		t.Fatal(err)
	}
	if _, err := runRoot(t, "new", "source", "web", "--language", "go"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a second source of the same name: %v", err)
	}
}

func TestInitRegistryModes(t *testing.T) {
	for _, args := range [][]string{
		{"init", "shop", "--registry", "git", "--remote", "https://example.com/plan.git"},
		{"init", "shop", "--registry", "server", "--url", "https://registry.example.com"},
	} {
		dir := t.TempDir()
		withWorkDir(t, dir)
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		cfg, err := spec.LoadWorkspaceConfig(filepath.Join(dir, "event-spec.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if errs := spec.ValidateWorkspaceConfig(cfg, "event-spec.yaml"); len(errs) != 0 {
			t.Errorf("%v: %v", args, errs)
		}
		if cfg.Registry.Mode != args[3] {
			t.Errorf("%v: mode %q", args, cfg.Registry.Mode)
		}
	}
}

func TestLSPScaffold(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	for _, c := range []struct {
		command string
		args    map[string]string
		want    string
	}{
		{lsp.CommandInit, map[string]string{"name": "shop"}, "event-spec.yaml"},
		{lsp.CommandNewEvent, map[string]string{"event": "auth/user_signed_up"}, filepath.Join("specs", "auth", "user_signed_up", "1-0-0.yaml")},
		{lsp.CommandNewSource, map[string]string{"name": "web", "language": "typescript"}, filepath.Join("sources", "web.yaml")},
		{lsp.CommandNewDestination, map[string]string{"name": "amp", "provider": "amplitude"}, filepath.Join("destinations", "amp.yaml")},
		{lsp.CommandNewVersion, map[string]string{"event": "auth/user_signed_up", "bump": "patch"}, filepath.Join("specs", "auth", "user_signed_up", "1-0-1.yaml")},
		{lsp.CommandNewVersion, map[string]string{"file": filepath.Join(dir, "specs", "auth", "user_signed_up", "1-0-1.yaml"), "bump": "major"}, filepath.Join("specs", "auth", "user_signed_up", "2-0-0.yaml")},
	} {
		path, err := lspScaffold(c.command, c.args)
		if err != nil {
			t.Fatalf("%s %v: %v", c.command, c.args, err)
		}
		if want := filepath.Join(dir, c.want); !sameFile(t, path, want) {
			t.Errorf("%s wrote %s, want %s", c.command, path, want)
		}
	}
	if _, err := lspScaffold(lsp.CommandNewVersion, map[string]string{"file": filepath.Join(dir, "sources", "web.yaml")}); err == nil {
		t.Error("new version of a file that isn't an event spec version")
	}
}

func sameFile(t *testing.T, a, b string) bool {
	t.Helper()
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// TestNewVersionStatus: deprecating and deleting an event are new versions with that status.
func TestNewVersionStatus(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	for _, args := range [][]string{
		{"init", "shop"},
		{"new", "ecommerce/checkout_started", "--status", "active"},
		{"new", "version", "ecommerce/checkout_started", "--status", "deprecated"},
		{"new", "version", "ecommerce/checkout_started", "--major", "--status", "deleted"},
	} {
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	for v, status := range map[string]spec.EventStatus{"1-1-0": spec.StatusDeprecated, "2-0-0": spec.StatusDeleted} {
		def, err := spec.LoadEventDef(filepath.Join(dir, "specs", "ecommerce", "checkout_started", v+".yaml"))
		if err != nil || def.Status != status {
			t.Errorf("%s: %+v, %v", v, def, err)
		}
	}
	if out, err := runRoot(t, "validate"); err != nil {
		t.Fatalf("validate: %v\n%s", err, out)
	}

	if out, err := runRoot(t, "new", "version", "ecommerce/checkout_started", "--status", "gone"); err == nil {
		t.Errorf("an unknown status: %s", out)
	}
}

func TestNewSourceAndDestinationAsk(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	if _, err := runRoot(t, "init"); err != nil {
		t.Fatal(err)
	}
	ask := func(input string, args ...string) (string, error) {
		root := newRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetIn(strings.NewReader(input))
		root.SetArgs(args)
		err := root.Execute()
		return out.String(), err
	}
	out, err := ask("web\ngo\n", "new", "source")
	if err != nil || !strings.Contains(out, "Source name: Language [go|") || !strings.Contains(out, "Created sources/web.yaml") {
		t.Errorf("new source asking = %v\n%s", err, out)
	}
	// A flag that is set isn't asked for.
	out, err = ask("ga\n", "new", "destination", "--provider", "ga4")
	if err != nil || strings.Contains(out, "Provider") || !strings.Contains(out, "Created destinations/ga.yaml") {
		t.Errorf("new destination asking = %v\n%s", err, out)
	}
	for _, tc := range []struct {
		input string
		args  []string
		want  string
	}{
		{"", []string{"new", "source", "app"}, `required flag(s) "language" not set`},
		{"", []string{"new", "destination", "amp"}, `required flag(s) "provider" not set`},
		{"\n", []string{"new", "source"}, "a name is required"},
		{"amp\n\n", []string{"new", "destination"}, "a provider is required"},
	} {
		if _, err := ask(tc.input, tc.args...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v with %q = %v, want %q", tc.args, tc.input, err, tc.want)
		}
	}
}
