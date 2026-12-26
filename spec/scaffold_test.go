package spec_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

// TestScaffoldEventDef_ValidAndDefaultsApplied verifies that the scaffold output
// passes ValidateEventDef and that default values are applied correctly.
func TestScaffoldEventDef_ValidAndDefaultsApplied(t *testing.T) {
	content, err := spec.ScaffoldEventDef("ecommerce", "checkout_started", spec.ScaffoldOpts{
		Owner: "checkout-team@example.com",
	})
	if err != nil {
		t.Fatalf("ScaffoldEventDef: %v", err)
	}

	def, err := spec.ParseEventDefBytes(content, "scaffold")
	if err != nil {
		t.Fatalf("parse scaffold output: %v", err)
	}

	if errs := spec.ValidateEventDef(def); len(errs) > 0 {
		for _, e := range errs {
			t.Errorf("validation error: %v", e)
		}
	}

	if def.Namespace != "ecommerce" {
		t.Errorf("namespace = %q, want %q", def.Namespace, "ecommerce")
	}
	if def.Name != "checkout_started" {
		t.Errorf("name = %q, want %q", def.Name, "checkout_started")
	}
	if def.Version != "1-0-0" {
		t.Errorf("version = %q, want %q", def.Version, "1-0-0")
	}
	if def.Status != spec.StatusDraft {
		t.Errorf("status = %q, want %q", def.Status, spec.StatusDraft)
	}
	if def.Type != spec.TypeTrack {
		t.Errorf("type = %q, want %q", def.Type, spec.TypeTrack)
	}
	if def.DisplayName != "Checkout Started" {
		t.Errorf("display_name = %q, want %q", def.DisplayName, "Checkout Started")
	}
	if def.EventName != "Checkout Started" {
		t.Errorf("event_name = %q, want %q", def.EventName, "Checkout Started")
	}
	if def.Owner != "checkout-team@example.com" {
		t.Errorf("owner = %q", def.Owner)
	}
	if !strings.Contains(string(content), "event-spec.io/schemas/event/v1") {
		t.Error("YAML missing $schema header")
	}
}

// TestScaffoldEventDef_OptsReflected checks that non-default ScaffoldOpts are
// preserved in the generated YAML and still pass ValidateEventDef.
func TestScaffoldEventDef_OptsReflected(t *testing.T) {
	content, err := spec.ScaffoldEventDef("auth", "user_signed_up", spec.ScaffoldOpts{
		Type:        spec.TypePage,
		Status:      spec.StatusActive,
		Owner:       "auth-team@example.com",
		Description: "Fired when a user signs up.",
		DisplayName: "User Signed Up",
	})
	if err != nil {
		t.Fatalf("ScaffoldEventDef: %v", err)
	}

	def, err := spec.ParseEventDefBytes(content, "scaffold")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	if errs := spec.ValidateEventDef(def); len(errs) > 0 {
		for _, e := range errs {
			t.Errorf("validation error: %v", e)
		}
	}

	if def.Type != spec.TypePage {
		t.Errorf("type = %q, want %q", def.Type, spec.TypePage)
	}
	if def.Status != spec.StatusActive {
		t.Errorf("status = %q, want %q", def.Status, spec.StatusActive)
	}
	if def.Description != "Fired when a user signs up." {
		t.Errorf("description = %q", def.Description)
	}
	if def.DisplayName != "User Signed Up" {
		t.Errorf("display_name = %q, want %q", def.DisplayName, "User Signed Up")
	}
}

// TestWriteScaffoldFile_ConflictDetected verifies that a second write to the same
// path returns an error without overwriting the existing file.
func TestWriteScaffoldFile_ConflictDetected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "1-0-0.yaml")

	content, err := spec.ScaffoldEventDef("ecommerce", "checkout_started", spec.ScaffoldOpts{})
	if err != nil {
		t.Fatalf("ScaffoldEventDef: %v", err)
	}

	if err := spec.WriteScaffoldFile(path, content); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file not created: %v", err)
	}

	if err := spec.WriteScaffoldFile(path, content); err == nil {
		t.Error("expected error on second write (conflict), got nil")
	}
}

// TestWriteScaffoldFile_CreatesDirectories verifies that intermediate directories
// are created automatically.
func TestWriteScaffoldFile_CreatesDirectories(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ecommerce", "checkout_started", "1-0-0.yaml")

	content, err := spec.ScaffoldEventDef("ecommerce", "checkout_started", spec.ScaffoldOpts{})
	if err != nil {
		t.Fatalf("ScaffoldEventDef: %v", err)
	}

	if err := spec.WriteScaffoldFile(path, content); err != nil {
		t.Fatalf("WriteScaffoldFile: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file not created at expected path: %v", err)
	}
}

func TestNextVersion(t *testing.T) {
	latest := []byte(`$schema: https://event-spec.io/schemas/event/v1
name: checkout_started
# why this event exists
version: 1-2-3
changelog: Added coupon
status: active
namespace: ecommerce
type: track
event_name: Checkout Started
properties:
  coupon:
    type: string # optional
`)
	for bump, want := range map[spec.VersionBump]string{
		spec.BumpMajor: "2-0-0", spec.BumpMinor: "1-3-0", spec.BumpPatch: "1-2-4", "": "1-3-0",
	} {
		next, out, err := spec.NextVersion(latest, bump, "")
		if err != nil {
			t.Fatalf("%q: %v", bump, err)
		}
		if next != want {
			t.Errorf("%q: next %s, want %s", bump, next, want)
		}
		def, err := spec.ParseEventDefBytes(out, "ecommerce/checkout_started/"+next+".yaml")
		if err != nil {
			t.Fatalf("%q: %v\n%s", bump, err, out)
		}
		if def.Version != want || def.Status != spec.StatusDraft || def.Changelog != "" || def.Properties["coupon"].Type != spec.PropertyTypeString {
			t.Errorf("%q: %+v", bump, def)
		}
		for _, kept := range []string{"# why this event exists", "# optional", "  coupon:\n"} {
			if !strings.Contains(string(out), kept) {
				t.Errorf("%q: %q was not kept:\n%s", bump, kept, out)
			}
		}
	}
	for _, status := range []spec.EventStatus{spec.StatusDeprecated, spec.StatusDeleted} {
		_, out, err := spec.NextVersion(latest, spec.BumpMajor, status)
		if err != nil {
			t.Fatal(err)
		}
		def, err := spec.ParseEventDefBytes(out, "ecommerce/checkout_started/2-0-0.yaml")
		if err != nil || def.Status != status {
			t.Errorf("%s: %+v, %v", status, def, err)
		}
	}
	if _, _, err := spec.NextVersion(latest, spec.BumpMinor, "gone"); err == nil {
		t.Error("an unknown status")
	}
	if _, _, err := spec.NextVersion(latest, "huge", ""); err == nil {
		t.Error("an unknown bump")
	}
	if _, _, err := spec.NextVersion([]byte("name: x\n"), spec.BumpMinor, ""); err == nil {
		t.Error("a file without a version")
	}
}

func TestScaffoldSourcesAndDestinationsValidate(t *testing.T) {
	dir := t.TempDir()
	for _, lang := range spec.SourceLanguages {
		content, err := spec.ScaffoldSource("app", lang)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "source-"+lang+".yaml")
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		src, err := spec.LoadSourceDef(path)
		if err != nil {
			t.Fatal(err)
		}
		if errs := spec.ValidateSourceDef(src); len(errs) != 0 {
			t.Errorf("%s: %v", lang, errs)
		}
	}
	for _, p := range spec.DestinationProviders {
		content, err := spec.ScaffoldDestination("dest", p)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "dest-"+p+".yaml")
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		dest, err := spec.LoadDestinationDef(path)
		if err != nil {
			t.Fatal(err)
		}
		if errs := spec.ValidateDestinationDef(dest); len(errs) != 0 {
			t.Errorf("%s: %v", p, errs)
		}
		if strings.Contains(string(content), "config:") && !strings.Contains(string(content), "${") {
			t.Errorf("%s: config without ${VAR} references:\n%s", p, content)
		}
	}
	if _, err := spec.ScaffoldWorkspace("shop", spec.WorkspaceScaffoldOpts{Mode: "ftp"}); err == nil {
		t.Error("an unknown registry mode")
	}
}
