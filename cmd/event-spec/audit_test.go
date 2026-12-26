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

// TestAudit_OrdinaryMethodCallsAreNotRogue: an app calls far more methods than event wrappers,
// and none of them is an event sent outside the spec.
func TestAudit_OrdinaryMethodCallsAreNotRogue(t *testing.T) {
	dir := t.TempDir()
	withWorkDir(t, dir)
	for _, args := range [][]string{{"init", "shop"}, {"new", "shop/viewed"}} {
		if out, err := runRoot(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	main := "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n\tes.Viewed(nil)\n\tclient.Track(ctx, analytics.Event{Name: \"Legacy Event\"})\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(main), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runRoot(t, "audit", "--report", "json")
	if err != nil {
		t.Fatalf("audit: %v\n%s", err, out)
	}
	var report struct {
		Rogue []struct {
			Event string `json:"event_name"`
		} `json:"rogue"`
		Coverage struct {
			UsedEvents int `json:"used_events"`
		} `json:"coverage"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(report.Rogue) != 1 || report.Rogue[0].Event != "Legacy Event" || report.Coverage.UsedEvents != 1 {
		t.Errorf("report = %s", out)
	}
}
