package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/spec"
)

// --- matchesEventPattern ---

func TestMatchesEventPattern(t *testing.T) {
	cases := []struct {
		pattern   string
		namespace string
		name      string
		want      bool
	}{
		// exact match
		{"auth/user_signed_up", "auth", "user_signed_up", true},
		{"auth/user_signed_up", "auth", "user_login", false},
		// double-star catches all
		{"**", "anything", "goes", true},
		// namespace wildcard
		{"ecommerce/**", "ecommerce", "product_viewed", true},
		{"ecommerce/**", "ecommerce", "order_completed", true},
		{"ecommerce/**", "auth", "user_signed_up", false},
		// single-star wildcard within namespace
		{"ecommerce/*", "ecommerce", "product_viewed", true},
		{"ecommerce/*", "auth", "product_viewed", false},
		// no false positive on partial prefix
		{"eco/**", "ecommerce", "product_viewed", false},
	}

	for _, tc := range cases {
		got := matchesEventPattern(tc.pattern, tc.namespace, tc.name)
		if got != tc.want {
			t.Errorf("matchesEventPattern(%q, %q, %q) = %v, want %v",
				tc.pattern, tc.namespace, tc.name, got, tc.want)
		}
	}
}

// --- selectVersions ---

func makeEvent(ns, name, version string, status spec.EventStatus) *spec.EventDef {
	return &spec.EventDef{
		Namespace: ns,
		Name:      name,
		Version:   version,
		Status:    status,
		EventName: name,
	}
}

func TestSelectVersions_LatestActive(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("ec", "pv", "1-2-0", spec.StatusActive),
		makeEvent("ec", "pv", "2-0-0", spec.StatusDeprecated),
	}
	got := selectVersions(defs, nil)
	if len(got) != 1 {
		t.Fatalf("expected 1 event, got %d", len(got))
	}
	if got[0].Version != "1-2-0" {
		t.Errorf("expected latest active 1-2-0, got %s", got[0].Version)
	}
}

func TestSelectVersions_PinnedVersion(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("ec", "pv", "1-2-0", spec.StatusActive),
	}
	pinning := map[string]string{"ec/pv": "1-0-0"}
	got := selectVersions(defs, pinning)
	if len(got) != 1 {
		t.Fatalf("expected 1 event, got %d", len(got))
	}
	if got[0].Version != "1-0-0" {
		t.Errorf("expected pinned 1-0-0, got %s", got[0].Version)
	}
}

func TestSelectVersions_SkipsIfPinnedVersionMissing(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
	}
	// Pinned to a version that doesn't exist in the registry.
	pinning := map[string]string{"ec/pv": "9-9-9"}
	got := selectVersions(defs, pinning)
	if len(got) != 0 {
		t.Errorf("expected 0 events when pinned version is missing, got %d", len(got))
	}
}

// Without a pin, the version is picked by status, active over deprecated over draft,
// then by the highest SchemaVer; deleted versions are never picked.
func TestSelectVersions_ByStatusThenVersion(t *testing.T) {
	cases := []struct {
		name string
		defs []*spec.EventDef
		want string // "" when the event is left out
	}{
		{"draft only", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusDraft),
			makeEvent("ec", "pv", "1-1-0", spec.StatusDraft),
		}, "1-1-0"},
		{"deprecated only", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusDeprecated),
		}, "1-0-0"},
		{"deprecated over draft", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusDeprecated),
			makeEvent("ec", "pv", "2-0-0", spec.StatusDraft),
		}, "1-0-0"},
		{"active over a newer draft", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
			makeEvent("ec", "pv", "2-0-0", spec.StatusDraft),
		}, "1-0-0"},
		{"deleted only", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusDeleted),
		}, ""},
		{"deleted newer than draft", []*spec.EventDef{
			makeEvent("ec", "pv", "1-0-0", spec.StatusDraft),
			makeEvent("ec", "pv", "2-0-0", spec.StatusDeleted),
		}, "1-0-0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := selectVersions(tc.defs, nil)
			switch {
			case tc.want == "" && len(got) != 0:
				t.Errorf("want the event left out, got %s", got[0].Version)
			case tc.want != "" && (len(got) != 1 || got[0].Version != tc.want):
				t.Errorf("want %s, got %v", tc.want, got)
			}
		})
	}
}

func TestSelectVersions_PinnedDeletedIsLeftOut(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusDeleted),
		makeEvent("ec", "pv", "1-1-0", spec.StatusActive),
	}
	src := &spec.SourceDef{Name: "web", VersionPinning: map[string]string{"ec/pv": "1-0-0"}}
	if got := selectVersions(defs, src.VersionPinning); len(got) != 0 {
		t.Errorf("a pinned deleted version should be left out, got %s", got[0].Version)
	}
	warns := deletedPins(defs, src)
	if len(warns) != 1 || !strings.Contains(warns[0], "pins ec/pv 1-0-0, which is deleted") {
		t.Errorf("deletedPins: got %v", warns)
	}
}

// The catalog picks as codegen does, but keeps an event whose versions are all deleted.
func TestCatalogVersions(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "gone", "1-0-0", spec.StatusDeleted),
		makeEvent("ec", "gone", "2-0-0", spec.StatusDeleted),
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("ec", "pv", "2-0-0", spec.StatusDeleted),
		makeEvent("ec", "beta", "1-0-0", spec.StatusDraft),
	}
	got := map[string]string{}
	for _, def := range catalogVersions(defs) {
		got[def.Name] = def.Version + " " + string(def.Status)
	}
	want := map[string]string{"gone": "2-0-0 deleted", "pv": "1-0-0 active", "beta": "1-0-0 draft"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: want %s, got %q", k, v, got[k])
		}
	}
}

func TestSelectVersions_MultipleEvents(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("ec", "pv", "1-2-0", spec.StatusActive),
		makeEvent("auth", "signup", "1-0-0", spec.StatusActive),
	}
	got := selectVersions(defs, nil)
	if len(got) != 2 {
		t.Fatalf("expected 2 distinct events, got %d", len(got))
	}
}

// --- applySourceConfig ---

func TestApplySourceConfig_NilSrc_DeduplicatesVersions(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("ec", "pv", "1-2-0", spec.StatusActive),
	}
	got := applySourceConfig(defs, nil)
	if len(got) != 1 || got[0].Version != "1-2-0" {
		t.Errorf("expected single latest-active event, got %v", got)
	}
}

func TestApplySourceConfig_FiltersAndPins(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ecommerce", "product_viewed", "1-0-0", spec.StatusActive),
		makeEvent("ecommerce", "product_viewed", "1-2-0", spec.StatusActive),
		makeEvent("auth", "user_signed_up", "1-0-0", spec.StatusActive),
		makeEvent("internal", "debug_event", "1-0-0", spec.StatusActive),
	}
	src := &spec.SourceDef{
		Events: []string{"ecommerce/**", "auth/user_signed_up"},
		VersionPinning: map[string]string{
			"ecommerce/product_viewed": "1-0-0",
		},
	}
	got := applySourceConfig(defs, src)

	// Expect: product_viewed@1-0-0 (pinned) + user_signed_up@1-0-0; internal excluded.
	if len(got) != 2 {
		t.Fatalf("expected 2 events, got %d", len(got))
	}
	byKey := map[string]string{}
	for _, d := range got {
		byKey[d.Namespace+"/"+d.Name] = d.Version
	}
	if byKey["ecommerce/product_viewed"] != "1-0-0" {
		t.Errorf("expected pinned 1-0-0 for product_viewed, got %s", byKey["ecommerce/product_viewed"])
	}
	if byKey["auth/user_signed_up"] != "1-0-0" {
		t.Errorf("expected 1-0-0 for user_signed_up, got %s", byKey["auth/user_signed_up"])
	}
	if _, found := byKey["internal/debug_event"]; found {
		t.Error("internal/debug_event should be excluded by source event patterns")
	}
}

func TestApplySourceConfig_EmptyPatterns_IncludesAll(t *testing.T) {
	defs := []*spec.EventDef{
		makeEvent("ec", "pv", "1-0-0", spec.StatusActive),
		makeEvent("auth", "signup", "1-0-0", spec.StatusActive),
	}
	src := &spec.SourceDef{Events: []string{}} // no filter
	got := applySourceConfig(defs, src)
	if len(got) != 2 {
		t.Errorf("empty events list should include all events, got %d", len(got))
	}
}

// writeStatusWorkspace writes one event per status into specsDir, plus an active 1-0-0 and a
// draft 2-0-0 of next_event, and a source that pins pinned_event to its deleted 1-0-0.
func writeStatusWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	specsDir := filepath.Join(root, "specs")
	if err := os.MkdirAll(specsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeVersion := func(file, name, ver, status string) {
		writeSpec(t, specsDir, file, fmt.Sprintf(`$schema: "https://event-spec.io/schemas/event/v1"
name: %s
display_name: %s
namespace: test
version: "%s"
status: %s
type: track
event_name: "%s"
`, name, name, ver, status, name))
	}
	writeVersion("draft.yaml", "draft_event", "1-0-0", "draft")
	writeVersion("active.yaml", "active_event", "1-0-0", "active")
	writeVersion("deprecated.yaml", "deprecated_event", "1-0-0", "deprecated")
	writeVersion("deleted.yaml", "deleted_event", "1-0-0", "deleted")
	writeVersion("next1.yaml", "next_event", "1-0-0", "active")
	writeVersion("next2.yaml", "next_event", "2-0-0", "draft")
	writeVersion("pinned1.yaml", "pinned_event", "1-0-0", "deleted")
	writeVersion("pinned2.yaml", "pinned_event", "1-1-0", "active")
	writeWorkspaceConfig(t, root, "specs")
	sources := filepath.Join(root, "sources")
	if err := os.MkdirAll(sources, 0o755); err != nil {
		t.Fatal(err)
	}
	src := "name: web-app\nlanguage: go\nevents:\n  - \"**\"\nversion_pinning:\n  test/pinned_event: \"1-0-0\"\noutput:\n  path: ./out\n"
	if err := os.WriteFile(filepath.Join(sources, "web-app.yaml"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// generate <source> includes draft, active and deprecated events and leaves deleted
// ones out, a pinned deleted version included, with a warning for the pin.
func TestGenerateCmd_Source_EventStatuses(t *testing.T) {
	root := writeStatusWorkspace(t)
	withWorkDir(t, root)

	cmd := newGenerateCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"web-app"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("generate: %v", err)
	}

	out := filepath.Join(root, "out")
	for _, name := range []string{"draft_event", "active_event", "deprecated_event", "next_event"} {
		if _, err := os.Stat(filepath.Join(out, name+".go")); err != nil {
			t.Errorf("%s should be generated: %v", name, err)
		}
	}
	for _, name := range []string{"deleted_event", "pinned_event"} {
		if _, err := os.Stat(filepath.Join(out, name+".go")); !os.IsNotExist(err) {
			t.Errorf("%s should not be generated", name)
		}
	}
	next, _ := os.ReadFile(filepath.Join(out, "next_event.go"))
	if !strings.Contains(string(next), "v1-0-0") {
		t.Errorf("next_event should stay on its active 1-0-0, not the draft 2-0-0:\n%s", next)
	}
	draft, _ := os.ReadFile(filepath.Join(out, "draft_event.go"))
	if !strings.Contains(string(draft), "core.EventStatusDraft") {
		t.Errorf("draft_event should be generated with draft handling:\n%s", draft)
	}
	dep, _ := os.ReadFile(filepath.Join(out, "deprecated_event.go"))
	if !strings.Contains(string(dep), "// Deprecated:") {
		t.Errorf("deprecated_event should be marked deprecated:\n%s", dep)
	}
	if !strings.Contains(stderr.String(), "pins test/pinned_event 1-0-0, which is deleted") {
		t.Errorf("expected a warning for the deleted pin, got: %s", stderr.String())
	}
}

// docs lists every event once, with its status, deleted events included.
func TestDocsCmd_EventStatuses(t *testing.T) {
	root := writeStatusWorkspace(t)
	withWorkDir(t, root)
	outDir := filepath.Join(root, "catalog")

	cmd := newDocsCmd()
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"--format", "markdown", "--out", outDir})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("docs: %v", err)
	}
	index, err := os.ReadFile(filepath.Join(outDir, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{
		"draft_event": "draft", "active_event": "active", "deprecated_event": "deprecated",
		"deleted_event": "deleted", "next_event": "active", "pinned_event": "active",
	}
	for name, status := range rows {
		if n := strings.Count(string(index), "["+name+"]"); n != 1 {
			t.Errorf("%s: want one index row, got %d", name, n)
		}
		if _, err := os.Stat(filepath.Join(outDir, "test", name+".md")); err != nil {
			t.Errorf("%s: no page: %v", name, err)
		}
		page, _ := os.ReadFile(filepath.Join(outDir, "test", name+".md"))
		if !strings.Contains(string(page), "| Status | "+status+" |") {
			t.Errorf("%s: page should show status %s", name, status)
		}
	}
}
