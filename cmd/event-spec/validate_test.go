package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validSpecYAML = `$schema: "https://event-spec.io/schemas/event/v1"
name: test_event
namespace: test
version: "1-0-0"
status: active
type: track
event_name: "Test Event"
properties:
  foo:
    type: string
    required: true
`

func writeSpec(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestValidateCmd_ExplicitDir — spec-dir passed as positional arg (no event-spec.yaml needed).
func TestValidateCmd_ExplicitDir(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, "test_event.yaml", validSpecYAML)

	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{dir})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout.String(), "validated 1 event spec(s): ok") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

// TestValidateCmd_FromWorkspace — no positional arg; specs_dir read from event-spec.yaml.
func TestValidateCmd_FromWorkspace(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	writeWorkspaceConfig(t, root, "specs")

	withWorkDir(t, root)

	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout.String(), "validated 1 event spec(s): ok") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

// TestValidateCmd_NoWorkspaceDefaultsToSpecsDir — no event-spec.yaml; falls back to ./specs.
func TestValidateCmd_NoWorkspaceDefaultsToSpecsDir(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)

	withWorkDir(t, root) // no event-spec.yaml present

	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout.String(), "validated 1 event spec(s): ok") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

// TestValidateCmd_Invalid — invalid spec reports error lines and exits non-zero.
func TestValidateCmd_Invalid(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, "bad.yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: bad_event
`)

	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{dir})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for invalid spec")
	}
	if !strings.Contains(stderr.String(), "error:") {
		t.Errorf("expected error lines in stderr, got: %s", stderr.String())
	}
}

// TestValidateCmd_ReportsAllViolations — errors from every spec file are reported before exiting.
func TestValidateCmd_ReportsAllViolations(t *testing.T) {
	dir := t.TempDir()
	writeSpec(t, dir, "a.yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: a
`)
	writeSpec(t, dir, "b.yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: b
`)

	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{dir})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(stderr.String(), "a.yaml") || !strings.Contains(stderr.String(), "b.yaml") {
		t.Errorf("expected errors from both files, got: %s", stderr.String())
	}
}

// TestValidateCmd_StrictAllowsRetiredSpecs — keeping deprecated and deleted
// versions in the plan is normal lifecycle, so --strict does not fail on them.
func TestValidateCmd_StrictAllowsRetiredSpecs(t *testing.T) {
	dir := t.TempDir()
	for _, status := range []string{"deprecated", "deleted"} {
		writeSpec(t, dir, status+".yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: `+status+`_event
namespace: test
version: "1-0-0"
status: `+status+`
type: track
event_name: "Old Event"
`)
	}

	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--strict", dir})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("strict mode should not fail on deprecated or deleted specs, got: %v", err)
	}
	if strings.Contains(stderr.String(), "warning:") {
		t.Errorf("expected no warnings, got: %s", stderr.String())
	}
}

// TestValidateCmd_EmptyDir — zero specs is a valid outcome, not an error.
func TestValidateCmd_EmptyDir(t *testing.T) {
	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{t.TempDir()})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("empty dir should succeed with 0 events, got: %v", err)
	}
	if !strings.Contains(stdout.String(), "validated 0 event spec(s): ok") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

// --- Registry mode tests ---

// TestValidateCmd_GitMode_CacheNotFound — git mode with no local cache should
// tell the user to run 'event-spec pull' first.
func TestValidateCmd_GitMode_CacheNotFound(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`version: 1
workspace: test-workspace
registry:
  mode: git
  remote: https://github.com/example/tracking-plan.git
  cache_dir: %s
  specs_dir: specs
sources_dir: sources
destinations_dir: destinations
`, filepath.Join(root, "nonexistent-cache"))
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)

	cmd := newValidateCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when git cache is absent")
	}
	if !strings.Contains(err.Error(), "pull") {
		t.Errorf("error should mention 'pull', got: %v", err)
	}
}

// A remote that pull refuses is reported before the missing cache, which would send the user
// to pull.
func TestValidateCmd_GitMode_BadRemoteBeforeCache(t *testing.T) {
	root := t.TempDir()
	content := fmt.Sprintf(`version: 1
workspace: test-workspace
registry:
  mode: git
  remote: "--upload-pack=touch pwned"
  cache_dir: %s
`, filepath.Join(root, "nonexistent-cache"))
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)

	var out bytes.Buffer
	cmd := newValidateCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected an error")
	}
	if text := out.String() + err.Error(); !strings.Contains(text, "registry.remote") || strings.Contains(text, "cache not found") {
		t.Errorf("want the error about registry.remote only, got:\n%s", text)
	}
}

// --- Workspace-mode validation (sources, destinations, workspace config) ---

// TestValidateCmd_WorkspaceMode_ValidatesAll — workspace with specs, sources, and
// destinations all valid; summary includes all counts.
func TestValidateCmd_WorkspaceMode_ValidatesAll(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	sourcesDir := filepath.Join(root, "sources")
	destinationsDir := filepath.Join(root, "destinations")
	for _, d := range []string{specsDir, sourcesDir, destinationsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	if err := os.WriteFile(filepath.Join(sourcesDir, "web-app.yaml"), []byte(`name: web-app
language: typescript
events:
  - "**"
output:
  path: ./src/analytics/generated
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destinationsDir, "amplitude.yaml"), []byte(`name: amplitude
provider: amplitude
config:
  api_key: "${AMPLITUDE_API_KEY}"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root)

	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "1 event spec(s)") {
		t.Errorf("expected spec count in output, got: %s", out)
	}
	if !strings.Contains(out, "1 source(s)") {
		t.Errorf("expected source count in output, got: %s", out)
	}
	if !strings.Contains(out, "1 destination(s)") {
		t.Errorf("expected destination count in output, got: %s", out)
	}
}

// TestValidateCmd_InvalidSource — invalid source YAML causes error in workspace mode.
func TestValidateCmd_InvalidSource(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	sourcesDir := filepath.Join(root, "sources")
	for _, d := range []string{specsDir, sourcesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	// Source missing required name and language fields.
	if err := os.WriteFile(filepath.Join(sourcesDir, "bad.yaml"), []byte(`output:
  path: ./out
`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root)

	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for invalid source")
	}
	if !strings.Contains(stderr.String(), "error:") {
		t.Errorf("expected error lines in stderr, got: %s", stderr.String())
	}
}

// TestValidateCmd_InvalidDestination — destination missing provider causes error.
func TestValidateCmd_InvalidDestination(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	destinationsDir := filepath.Join(root, "destinations")
	for _, d := range []string{specsDir, destinationsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	if err := os.WriteFile(filepath.Join(destinationsDir, "bad.yaml"), []byte(`name: bad-dest
`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root)

	cmd := newValidateCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for destination missing provider")
	}
}

// TestValidateCmd_InvalidWorkspaceConfig — missing workspace field causes error.
func TestValidateCmd_InvalidWorkspaceConfig(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	// Write a workspace config missing required fields.
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(`version: 0
specs_dir: specs
`), 0o644); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)

	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err == nil {
		t.Fatal("expected error for invalid workspace config")
	}
	if !strings.Contains(stderr.String(), "error:") {
		t.Errorf("expected error lines in stderr, got: %s", stderr.String())
	}
}

// TestValidateCmd_MissingSourcesDir — absent sources dir is silently skipped.
func TestValidateCmd_MissingSourcesDir(t *testing.T) {
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, specsDir, "test_event.yaml", validSpecYAML)
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root) // no sources/ or destinations/ dirs

	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("missing sources/destinations dirs should not cause error, got: %v", err)
	}
}

// TestValidateCmd_GitMode_ExplicitDirBypasses — explicit spec-dir arg bypasses
// registry mode; useful when the cache is unavailable but a local copy exists.
func TestValidateCmd_GitMode_ExplicitDirBypasses(t *testing.T) {
	root := t.TempDir()
	// Write git-mode workspace config (cache doesn't exist).
	content := fmt.Sprintf(`version: 1
workspace: test-workspace
registry:
  mode: git
  remote: https://github.com/example/tracking-plan.git
  cache_dir: %s
  specs_dir: specs
sources_dir: sources
destinations_dir: destinations
`, filepath.Join(root, "nonexistent-cache"))
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// Write a valid spec in a local directory.
	localDir := filepath.Join(root, "local-specs")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, localDir, "test_event.yaml", validSpecYAML)
	withWorkDir(t, root)

	// Passing the explicit dir should work even though git cache is absent.
	cmd := newValidateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{localDir})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("explicit dir should bypass registry mode: %v", err)
	}
	if !strings.Contains(stdout.String(), "validated 1 event spec(s): ok") {
		t.Errorf("unexpected output: %s", stdout.String())
	}
}

// --- version_pinning checks ---

// pinWorkspace writes a workspace with test/pinned at 1-0-0 (with the given
// status) and 1-1-0 (active), and a source pinning test/pinned to pin.
func pinWorkspace(t *testing.T, status, pin string) {
	t.Helper()
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	sourcesDir := filepath.Join(root, "sources")
	for _, d := range []string{specsDir, sourcesDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for version, st := range map[string]string{"1-0-0": status, "1-1-0": "active"} {
		writeSpec(t, specsDir, version+".yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: pinned
namespace: test
version: "`+version+`"
status: `+st+`
type: track
event_name: "Pinned"
`)
	}
	if err := os.WriteFile(filepath.Join(sourcesDir, "web-app.yaml"), []byte(`name: web-app
language: typescript
events:
  - "**"
version_pinning:
  test/pinned: "`+pin+`"
output:
  path: ./out
`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root)
}

func runValidate(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newValidateCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stderr.String(), err
}

// TestValidateCmd_PinToDeprecatedVersionNotes — staying on a deprecated
// version while migrating is normal: a note names the latest active version,
// and --strict still passes.
func TestValidateCmd_PinToDeprecatedVersionNotes(t *testing.T) {
	pinWorkspace(t, "deprecated", "1-0-0")

	stderr, err := runValidate(t, "--strict")
	if err != nil {
		t.Fatalf("strict mode should pass on a pin to a deprecated version, got: %v", err)
	}
	if !strings.Contains(stderr, "note: ") || !strings.Contains(stderr, "pins test/pinned 1-0-0, which is deprecated; the latest active version is 1-1-0") {
		t.Errorf("expected a note naming the latest active version, got: %s", stderr)
	}
	if strings.Contains(stderr, "warning:") {
		t.Errorf("expected no warning, got: %s", stderr)
	}
}

// TestValidateCmd_PinToDeletedVersionWarns — a source pinning a deleted
// version warns, and --strict fails.
func TestValidateCmd_PinToDeletedVersionWarns(t *testing.T) {
	pinWorkspace(t, "deleted", "1-0-0")

	stderr, err := runValidate(t)
	if err != nil {
		t.Fatalf("non-strict mode should pass, got: %v", err)
	}
	if !strings.Contains(stderr, "warning:") || !strings.Contains(stderr, "pins test/pinned 1-0-0, which is deleted; the latest active version is 1-1-0") {
		t.Errorf("expected a warning naming the latest active version, got: %s", stderr)
	}

	if _, err := runValidate(t, "--strict"); err == nil {
		t.Fatal("strict mode should fail on a pin to a deleted version")
	}
}

// TestValidateCmd_PinToActiveVersionPasses — pinning an active version is fine.
func TestValidateCmd_PinToActiveVersionPasses(t *testing.T) {
	pinWorkspace(t, "active", "1-0-0")

	stderr, err := runValidate(t, "--strict")
	if err != nil {
		t.Fatalf("unexpected error: %v (%s)", err, stderr)
	}
	if stderr != "" {
		t.Errorf("expected no output on stderr, got: %s", stderr)
	}
}

// TestValidateCmd_PinToMissingVersionFails — a pin to a version no spec
// defines is an error: generate would silently drop the event.
func TestValidateCmd_PinToMissingVersionFails(t *testing.T) {
	pinWorkspace(t, "active", "9-0-0")

	stderr, err := runValidate(t)
	if err == nil {
		t.Fatal("expected error for a pin to a missing version")
	}
	if !strings.Contains(stderr, "error:") || !strings.Contains(stderr, "pins test/pinned 9-0-0, which no spec defines") {
		t.Errorf("expected missing-pin error, got: %s", stderr)
	}
}

// destWorkspace writes a workspace with one event, one source and the given destination
// files (file name to destination name), with the source's and event's destinations.
func destWorkspace(t *testing.T, dests map[string]string, srcDests, evDests string) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"specs", "sources", "destinations"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSpec(t, filepath.Join(root, "specs"), "1-0-0.yaml", validSpecYAML+"destinations: "+evDests+"\n")
	writeSpec(t, filepath.Join(root, "sources"), "web-app.yaml", "name: web-app\nlanguage: typescript\nevents: [\"**\"]\ndestinations: "+srcDests+"\noutput:\n  path: ./out\n")
	for file, name := range dests {
		writeSpec(t, filepath.Join(root, "destinations"), file, "name: "+name+"\nprovider: noop\n")
	}
	writeWorkspaceConfig(t, root, "specs")
	withWorkDir(t, root)
}

func TestValidateCmd_DestinationReferences(t *testing.T) {
	both := map[string]string{"amplitude.yaml": "amplitude", "relay.yaml": "relay"}
	tests := []struct {
		name     string
		dests    map[string]string
		srcDests string
		evDests  string
		want     string // "" when validate passes
	}{
		{"every name resolves", both, "[amplitude, relay]", "[amplitude]", ""},
		{"a source destination names no destination", both, "[amplitude, amplitdue]", "[]",
			`destinations: no destination is named "amplitdue"`},
		{"an event destination its source doesn't list", both, "[amplitude]", "[relay]",
			`destinations: "relay" is not a destination of any source that sends this event (web-app)`},
		{"two destinations share a name", map[string]string{"amplitude.yaml": "amplitude", "amplitude-eu.yaml": "amplitude"},
			"[amplitude]", "[]", `name: destination "amplitude" is also defined in`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			destWorkspace(t, tt.dests, tt.srcDests, tt.evDests)
			stderr, err := runValidate(t, "--strict")
			if tt.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v (%s)", err, stderr)
				}
				return
			}
			if err == nil || !strings.Contains(stderr, "error: ") || !strings.Contains(stderr, tt.want) {
				t.Fatalf("want an error containing %q, got err=%v, stderr: %s", tt.want, err, stderr)
			}
		})
	}
}

func TestValidateCmd_DestinationFileNamedDifferentlyWarns(t *testing.T) {
	destWorkspace(t, map[string]string{"amp.yaml": "amplitude"}, "[amplitude]", "[]")
	stderr, err := runValidate(t)
	if err != nil {
		t.Fatalf("non-strict mode should pass, got: %v (%s)", err, stderr)
	}
	if !strings.Contains(stderr, `warning: `) || !strings.Contains(stderr, `name the file amplitude.yaml`) {
		t.Errorf("expected a warning naming the file to use, got: %s", stderr)
	}
	if _, err := runValidate(t, "--strict"); err == nil {
		t.Fatal("strict mode should fail on a destination file named differently")
	}
}
