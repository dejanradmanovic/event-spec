package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeAuditWorkspace writes a workspace with one spec, an empty ./app to scan, a
// workspace audit block and a source "web" with the given audit block.
func writeAuditWorkspace(t *testing.T, workspaceAudit, sourceAudit string) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"specs", "sources", "app", "other"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSpec(t, filepath.Join(root, "specs"), "test_event.yaml", validSpecYAML)
	cfg := "version: 1\nworkspace: w\nregistry:\n  mode: local\nspecs_dir: specs\nsources_dir: sources\n" + workspaceAudit
	if err := os.WriteFile(filepath.Join(root, "event-spec.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	src := "name: web\nlanguage: go\nevents:\n  - \"**\"\n" + sourceAudit
	if err := os.WriteFile(filepath.Join(root, "sources", "web.yaml"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	withWorkDir(t, root)
	return root
}

func runAudit(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newAuditCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// A source's audit settings win over the workspace file's, and a flag over both.
func TestAuditCmd_SourceSettingsOverWorkspace(t *testing.T) {
	writeAuditWorkspace(t,
		"audit:\n  path: ./other\n  coverage_min: 10\n  report: text\n",
		"audit:\n  path: ./app\n  coverage_min: 50\n  report: json\n")

	stdout, stderr, err := runAudit(t, "web")
	if err == nil {
		t.Fatal("want a coverage failure: nothing in ./app tracks the event")
	}
	if !strings.Contains(stderr, "minimum of 50.0%") {
		t.Errorf("the source's coverage_min should apply, got: %s", stderr)
	}
	var report map[string]any
	// Decode only the report: on a failure cobra prints the usage after it.
	if jerr := json.NewDecoder(strings.NewReader(stdout)).Decode(&report); jerr != nil {
		t.Errorf("the source's report: json should apply, got: %s", stdout)
	}

	_, stderr, _ = runAudit(t, "web", "--coverage-min", "20")
	if !strings.Contains(stderr, "minimum of 20.0%") {
		t.Errorf("--coverage-min should win over the source, got: %s", stderr)
	}
}

// The scan path comes from the source: one that doesn't exist is the error.
func TestAuditCmd_SourcePath(t *testing.T) {
	writeAuditWorkspace(t, "audit:\n  path: ./other\n", "audit:\n  path: ./missing\n")
	if _, _, err := runAudit(t, "web"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("want a scan error for the source's ./missing, got: %v", err)
	}
	if _, _, err := runAudit(t, "web", "--path", "./app"); err != nil && strings.Contains(err.Error(), "missing") {
		t.Errorf("--path should win over the source's path, got: %v", err)
	}
}

// A source without an audit block uses the workspace file's.
func TestAuditCmd_WorkspaceSettingsWithoutSourceBlock(t *testing.T) {
	writeAuditWorkspace(t, "audit:\n  path: ./app\n  coverage_min: 10\n", "")
	_, stderr, err := runAudit(t, "web")
	if err == nil || !strings.Contains(stderr, "minimum of 10.0%") {
		t.Errorf("want the workspace coverage_min of 10, got err=%v stderr=%s", err, stderr)
	}
}
