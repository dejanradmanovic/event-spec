package spec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestFieldSegments(t *testing.T) {
	for field, want := range map[string][]string{
		"version":                 {"version"},
		"properties.foo.type":     {"properties", "foo", "type"},
		"properties.tags.enum[2]": {"properties", "tags", "enum", "[2]"},
		"items[0][1].name":        {"items", "[0]", "[1]", "name"},
	} {
		if got := fieldSegments(field); !reflect.DeepEqual(got, want) {
			t.Errorf("fieldSegments(%q) = %q, want %q", field, got, want)
		}
	}
}

func TestFindingPositions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.yaml")
	data := "name: a\nproperties:\n  foo:\n    type: string\n    enum:\n      - x\n      - y\nregistry:\n  mode: git\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	c := collector{lines: map[string]*yaml.Node{}}
	for field, want := range map[string][2]int{
		"name":                    {1, 1},
		"properties.foo.type":     {4, 5},
		"properties.foo.enum[1]":  {7, 9},
		"registry.remote":         {8, 1}, // missing: the closest setting above it
		"version":                 {0, 0}, // missing at the top: no position
		"properties.foo.enum[10]": {5, 5},
	} {
		line, col := c.position(path, field)
		if [2]int{line, col} != want {
			t.Errorf("position(%q) = %d:%d, want %d:%d", field, line, col, want[0], want[1])
		}
	}
	if line, col := c.position(filepath.Join(t.TempDir(), "missing.yaml"), "name"); line != 0 || col != 0 {
		t.Errorf("a file that can't be read has no positions, got %d:%d", line, col)
	}
}

func TestFileError(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte("name: a\nversion: [x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadSourceDef(bad)
	var fe *FileError
	if !errors.As(err, &fe) || fe.Op != "parse" || fe.Path != bad || fe.Line() == 0 {
		t.Fatalf("LoadSourceDef(bad) = %#v", err)
	}
	if !strings.HasPrefix(err.Error(), "parse "+bad+": yaml: ") {
		t.Errorf("message = %q, want the parse <path>: <cause> form", err.Error())
	}

	_, err = LoadEventDef(filepath.Join(dir, "missing.yaml"))
	if !errors.As(err, &fe) || fe.Op != "read" || fe.Line() != 0 || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("LoadEventDef(missing) = %#v, want a read FileError wrapping fs.ErrNotExist", err)
	}
}

func TestValidateWorkspaceChecksOnlyWhatItIsGiven(t *testing.T) {
	r := ValidateWorkspace(WorkspaceOptions{})
	if len(r.Findings) != 0 || r.EventSpecs != 0 || r.Sources != 0 || r.Destinations != 0 {
		t.Errorf("empty options = %+v, want nothing checked", r)
	}
}

func TestValidateWorkspaceConfigValidateFormat(t *testing.T) {
	for format, wantErr := range map[string]bool{"": false, "text": false, "json": false, "yaml": true} {
		cfg := &WorkspaceConfig{Version: 1, Workspace: "w", Validate: ValidateConfig{Format: format}}
		var got bool
		for _, e := range ValidateWorkspaceConfig(cfg, "event-spec.yaml") {
			if e.Field == "validate.format" {
				got = true
			}
		}
		if got != wantErr {
			t.Errorf("validate.format %q: error = %v, want %v", format, got, wantErr)
		}
	}
}

func TestCheckEventDef(t *testing.T) {
	text := "$schema: https://event-spec.io/schemas/event/v1\nnamespace: shop\nname: viewed\nversion: 1-0-0\n" +
		"status: active\ntype: track\nevent_name: Viewed\nproperties:\n  id:\n    type: string\n"
	if def, got := CheckEventDef([]byte(text)); len(got) != 0 || def == nil || def.Name != "viewed" {
		t.Fatalf("%+v %+v", def, got)
	}
	_, got := CheckEventDef([]byte(strings.Replace(text, "type: string", "type: text", 1)))
	if len(got) != 1 || got[0].Line != 10 || got[0].Field != "properties.id.type" || got[0].Path != "" {
		t.Fatalf("%+v", got)
	}
	def, got := CheckEventDef([]byte("name: x\n  bad: ["))
	if def != nil || len(got) != 1 || got[0].Line == 0 {
		t.Fatalf("%+v %+v", def, got)
	}
}
