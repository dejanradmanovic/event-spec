package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runValidateOut runs validate and returns its stdout and stderr.
func runValidateOut(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newValidateCmd()
	cmd.SilenceUsage = true // as the root command does
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// findingsWorkspace writes a workspace with one error (a property of an unknown type) and one
// warning (a destination file named differently from its destination), and extra settings in
// event-spec.yaml.
func findingsWorkspace(t *testing.T, extraConfig string) {
	t.Helper()
	destWorkspace(t, map[string]string{"amp.yaml": "amplitude"}, "[amplitude]", "[]")
	bad := strings.Replace(validSpecYAML, "type: string", "type: strin", 1)
	writeSpec(t, "specs", "1-0-0.yaml", bad+"destinations: []\n")
	if extraConfig != "" {
		f, err := os.OpenFile("event-spec.yaml", os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(extraConfig)
		_ = f.Close()
	}
}

func TestValidateCmd_TextFormatGolden(t *testing.T) {
	findingsWorkspace(t, "")
	want := "error: " + filepath.Join("specs", "1-0-0.yaml") + `: properties.foo.type: invalid value "strin"; must be one of: string, number, integer, boolean, object, array
warning: ` + filepath.Join("destinations", "amp.yaml") + `: name: destination "amplitude" is in amp.yaml; name the file amplitude.yaml
`
	for _, args := range [][]string{nil, {"--format", "text"}} {
		stdout, stderr, err := runValidateOut(t, args...)
		if err == nil || err.Error() != "1 error(s)" {
			t.Fatalf("%v: err = %v, want 1 error(s)", args, err)
		}
		if got := strings.TrimSuffix(stderr, "Error: 1 error(s)\n"); got != want {
			t.Errorf("%v: stderr =\n%s\nwant\n%s", args, got, want)
		}
		if stdout != "" {
			t.Errorf("%v: stdout = %q, want nothing", args, stdout)
		}
	}
}

func TestValidateCmd_JSONFormatGolden(t *testing.T) {
	findingsWorkspace(t, "")
	stdout, stderr, err := runValidateOut(t, "--format", "json")
	if err == nil {
		t.Fatal("want a failure for the error")
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	want := `{
  "ok": false,
  "errors": 1,
  "warnings": 1,
  "findings": [
    {
      "severity": "error",
      "path": "specs/1-0-0.yaml",
      "line": 10,
      "column": 5,
      "field": "properties.foo.type",
      "message": "invalid value \"strin\"; must be one of: string, number, integer, boolean, object, array"
    },
    {
      "severity": "warning",
      "path": "destinations/amp.yaml",
      "line": 1,
      "column": 1,
      "field": "name",
      "message": "destination \"amplitude\" is in amp.yaml; name the file amplitude.yaml"
    }
  ]
}
`
	if stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", stdout, want)
	}
}

type jsonResult struct {
	OK       bool `json:"ok"`
	Errors   int  `json:"errors"`
	Warnings int  `json:"warnings"`
	Findings []struct {
		Severity string `json:"severity"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Field    string `json:"field"`
		Message  string `json:"message"`
	} `json:"findings"`
}

func decodeResult(t *testing.T, stdout string) jsonResult {
	t.Helper()
	var r jsonResult
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, stdout)
	}
	return r
}

func TestValidateCmd_JSONPassesWithEmptyFindings(t *testing.T) {
	destWorkspace(t, map[string]string{"amplitude.yaml": "amplitude"}, "[amplitude]", "[]")
	stdout, stderr, err := runValidateOut(t, "--format", "json", "--strict")
	if err != nil || stderr != "" {
		t.Fatalf("err = %v, stderr = %q", err, stderr)
	}
	if !strings.Contains(stdout, `"findings": []`) || !decodeResult(t, stdout).OK {
		t.Errorf("want ok with an empty findings list, got %s", stdout)
	}
}

func TestValidateCmd_JSONCoversEveryKindOfFinding(t *testing.T) {
	pinWorkspace(t, "deleted", "1-0-0")
	if err := os.WriteFile("event-spec.yaml", []byte("version: 1\nworkspace: w\nspecs_dir: specs\nbogus: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, "specs", "9-0-0.yaml", "name: [broken\n")
	if err := os.MkdirAll("destinations", 0o755); err != nil {
		t.Fatal(err)
	}
	writeSpec(t, "destinations", "x.yaml", "provider: noop\n")

	stdout, stderr, err := runValidateOut(t, "--format", "json")
	if err == nil || stderr != "" {
		t.Fatalf("err = %v, stderr = %q", err, stderr)
	}
	r := decodeResult(t, stdout)
	has := func(sev, path, message string) bool {
		for _, f := range r.Findings {
			if f.Severity == sev && f.Path == path && strings.Contains(f.Message, message) {
				return true
			}
		}
		return false
	}
	for _, want := range []struct{ sev, path, message string }{
		{"error", "event-spec.yaml", "unknown field"},           // workspace config
		{"error", "specs/9-0-0.yaml", "did not find expected"},  // an event spec that doesn't parse
		{"warning", "sources/web-app.yaml", "which is deleted"}, // a source's pin
		{"error", "destinations/x.yaml", "required"},            // a destination
	} {
		if !has(want.sev, want.path, want.message) {
			t.Errorf("no %s in %s containing %q in %s", want.sev, want.path, want.message, stdout)
		}
	}
	if r.OK || r.Errors != 3 || r.Warnings != 1 {
		t.Errorf("ok/errors/warnings = %v/%d/%d, want false/3/1", r.OK, r.Errors, r.Warnings)
	}
}

func TestValidateCmd_RejectsAnUnknownFormat(t *testing.T) {
	destWorkspace(t, map[string]string{"amplitude.yaml": "amplitude"}, "[amplitude]", "[]")
	if _, _, err := runValidateOut(t, "--format", "xml"); err == nil || err.Error() != "--format must be one of: text, json" {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateCmd_WorkspaceDefaults(t *testing.T) {
	// A warning only: the config's strict decides whether it fails.
	setup := func(t *testing.T, config string) {
		destWorkspace(t, map[string]string{"amp.yaml": "amplitude"}, "[amplitude]", "[]")
		f, err := os.OpenFile("event-spec.yaml", os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(config)
		_ = f.Close()
	}

	t.Run("format and strict from the config", func(t *testing.T) {
		setup(t, "validate:\n  format: json\n  strict: true\n")
		stdout, stderr, err := runValidateOut(t)
		if err == nil || stderr != "" {
			t.Fatalf("want a silent strict failure, got err = %v, stderr = %q", err, stderr)
		}
		if r := decodeResult(t, stdout); r.OK || r.Warnings != 1 {
			t.Errorf("want ok false with the warning, got %s", stdout)
		}
	})
	t.Run("flags override the config", func(t *testing.T) {
		setup(t, "validate:\n  format: json\n  strict: true\n")
		stdout, stderr, err := runValidateOut(t, "--format", "text", "--strict=false")
		if err != nil {
			t.Fatalf("--strict=false should pass on a warning, got %v", err)
		}
		if !strings.HasPrefix(stderr, "warning: ") || !strings.HasSuffix(stdout, ": ok\n") {
			t.Errorf("want text output, got stdout %q, stderr %q", stdout, stderr)
		}
	})
	t.Run("the config applies to an explicit spec-dir", func(t *testing.T) {
		setup(t, "validate:\n  format: json\n")
		stdout, stderr, err := runValidateOut(t, "specs")
		if err != nil || stderr != "" {
			t.Fatalf("err = %v, stderr = %q", err, stderr)
		}
		if !decodeResult(t, stdout).OK {
			t.Errorf("want ok, got %s", stdout)
		}
	})
	t.Run("an invalid format in the config is reported as text", func(t *testing.T) {
		setup(t, "validate:\n  format: yaml\n")
		_, stderr, err := runValidateOut(t)
		if err == nil {
			t.Fatal("want the invalid format to fail validation")
		}
		if !strings.Contains(stderr, `error: event-spec.yaml: validate.format: invalid value "yaml"; must be one of: text, json`) {
			t.Errorf("want the finding in text, got %s", stderr)
		}
	})
}
