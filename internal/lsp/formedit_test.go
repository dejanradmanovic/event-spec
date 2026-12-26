package lsp

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const formDoc = `# The checkout funnel's first step.
$schema: "https://event-spec.io/schemas/event/v1"
namespace: shop
name: checkout_started
version: 1-0-0
status: draft
owner: growth # the team that owns it
description: 'When a cart''s checkout starts'
tags: [funnel, checkout]
destinations:
  - amplitude
  - posthog # only in EU
properties:
  cart_value:
    type: number
    required: true
  # The currency, as ISO 4217.
  currency:
    type: string
changelog:
`

func TestApplyFormChange(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  []any
		value any
		// want is formDoc with these lines replaced: old → new, applied in order.
		want [][2]string
	}{
		{"a plain scalar keeps its comment", []any{"owner"}, "payments",
			[][2]string{{"owner: growth # the team", "owner: payments # the team"}}},
		{"a single-quoted scalar stays single-quoted", []any{"description"}, "It's started",
			[][2]string{{"description: 'When a cart''s checkout starts'", "description: 'It''s started'"}}},
		{"an enum", []any{"status"}, "active",
			[][2]string{{"status: draft", "status: active"}}},
		{"a nested scalar", []any{"properties", "cart_value", "required"}, false,
			[][2]string{{"    required: true", "    required: false"}}},
		{"an empty value", []any{"changelog"}, "First version.",
			[][2]string{{"changelog:\n", "changelog: First version.\n"}}},
		{"a flow list stays one", []any{"tags"}, []any{"funnel"},
			[][2]string{{"tags: [funnel, checkout]", "tags: [funnel]"}}},
		{"a list item keeps the others' comments", []any{"destinations", 0}, "mixpanel",
			[][2]string{{"  - amplitude", "  - mixpanel"}}},
		{"an item appended", []any{"destinations", 2}, "segment",
			[][2]string{{"  - posthog # only in EU\n", "  - posthog # only in EU\n  - segment\n"}}},
		{"an item removed", []any{"destinations", 0}, nil,
			[][2]string{{"  - amplitude\n", ""}}},
		{"a key removed with its block", []any{"properties", "cart_value"}, nil,
			[][2]string{{"  cart_value:\n    type: number\n    required: true\n", ""}}},
		{"a key added to a mapping", []any{"properties", "currency", "enum"}, []any{"EUR", "USD"},
			[][2]string{{"    type: string\n", "    type: string\n    enum:\n      - EUR\n      - USD\n"}}},
		{"a new top-level key", []any{"required"}, true,
			[][2]string{{"changelog:\n", "changelog:\nrequired: true\n"}}},
		{"a new nested mapping", []any{"hooks", "sampling", "rate"}, 0.5,
			[][2]string{{"changelog:\n", "changelog:\nhooks:\n  sampling:\n    rate: 0.5\n"}}},
		{"a whole property", []any{"properties", "items"}, map[string]any{"type": "integer"},
			[][2]string{{"    type: string\n", "    type: string\n  items:\n    type: integer\n"}}},
	} {
		got, err := applyFormChange(formDoc, tc.path, tc.value)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		want := formDoc
		for _, r := range tc.want {
			if !strings.Contains(want, r[0]) {
				t.Fatalf("%s: the fixture has no %q", tc.name, r[0])
			}
			want = strings.Replace(want, r[0], r[1], 1)
		}
		if got != want {
			t.Errorf("%s:\n--- got\n%s\n--- want\n%s", tc.name, got, want)
		}
		checkValue(t, tc.name, got, tc.path, tc.value)
	}
}

// checkValue checks that text, decoded, has value at path, or nothing there for nil.
func checkValue(t *testing.T, name, text string, path []any, value any) {
	t.Helper()
	var doc any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Errorf("%s: the result doesn't parse: %v", name, err)
		return
	}
	v := doc
	for i, seg := range path {
		switch c := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = c[seg.(string)]; !ok {
				v = nil
			}
		case []any:
			idx := seg.(int)
			if idx >= len(c) {
				v = nil
				break
			}
			if value == nil && i == len(path)-1 {
				return // the item after it moved up
			}
			v = c[idx]
		default:
			v = nil
		}
	}
	want := value
	raw, _ := yaml.Marshal(value)
	_ = yaml.Unmarshal(raw, &want)
	if !reflect.DeepEqual(v, want) {
		t.Errorf("%s: %v = %#v, want %#v", name, path, v, want)
	}
}

// TestApplyFormChangeNested: lists of mappings, and a value replaced by another kind.
func TestApplyFormChangeNested(t *testing.T) {
	doc := `name: web
language: typescript
events:
  - "shop/**" # every shop event
audit:
  path: ./src
context:
  - name: app_version
    type: string
  - name: locale # the UI's
    type: string
`
	for _, tc := range []struct {
		path  []any
		value any
	}{
		{[]any{"context", 1, "type"}, "enum"},
		{[]any{"context", 0}, map[string]any{"name": "build", "type": "integer"}},
		{[]any{"context", 2}, map[string]any{"name": "theme", "type": "string"}},
		{[]any{"context", 2, "name"}, "theme"},
		{[]any{"audit"}, map[string]any{"path": "./app", "exclude": []any{"dist"}}},
		{[]any{"audit", "path"}, nil},
		{[]any{"events"}, []any{"shop/**", "checkout/*"}},
		{[]any{"events", 0}, "shop/*"},
		{[]any{"language"}, map[string]any{"odd": true}},
		{[]any{"output", "path"}, "./generated"},
		{[]any{"audit", "exclude"}, []any{}},
		{[]any{"context", 0, "name"}, nil},
		{[]any{"context", 1, "name"}, map[string]any{"first": "a"}},
		{[]any{"context", 0, "type"}, nil},
	} {
		got, err := applyFormChange(doc, tc.path, tc.value)
		if err != nil {
			t.Errorf("%v: %v", tc.path, err)
			continue
		}
		checkValue(t, fmt.Sprint(tc.path), got, tc.path, tc.value)
		if tc.path[0] == "context" && tc.path[1] == 0 && !strings.Contains(got, "- name: locale # the UI's\n    type: string\n") {
			t.Errorf("%v changed another item:\n%s", tc.path, got)
		}
		if strings.Contains(doc, "# every shop event") && tc.path[0] != "events" && !strings.Contains(got, "# every shop event") {
			t.Errorf("%v dropped a comment:\n%s", tc.path, got)
		}
		if tc.path[0] != "context" && !strings.Contains(got, "# the UI's") {
			t.Errorf("%v dropped a comment:\n%s", tc.path, got)
		}
	}
}

// TestApplyFormChangeFillsAnEmptyEntry: a form adds {} and then sets its keys, which become a
// block mapping.
func TestApplyFormChangeFillsAnEmptyEntry(t *testing.T) {
	doc := "properties:\n  total:\n    type: number\n"
	steps := []struct {
		path  []any
		value any
	}{
		{[]any{"properties", "currency"}, map[string]any{}},
		{[]any{"properties", "currency", "type"}, "string"},
		{[]any{"properties", "currency", "required"}, true},
		{[]any{"context"}, []any{}},
		{[]any{"context", 0}, map[string]any{}},
		{[]any{"context", 0, "name"}, "locale"},
	}
	for _, s := range steps {
		var err error
		if doc, err = applyFormChange(doc, s.path, s.value); err != nil {
			t.Fatalf("%v: %v", s.path, err)
		}
	}
	want := "properties:\n  total:\n    type: number\n  currency:\n    type: string\n    required: true\ncontext:\n  - name: locale\n"
	if doc != want {
		t.Errorf("got:\n%s\nwant:\n%s", doc, want)
	}
}

func TestApplyFormChangeKeepsCRLF(t *testing.T) {
	doc := strings.ReplaceAll(formDoc, "\n", "\r\n")
	got, err := applyFormChange(doc, []any{"hooks", "sampling", "rate"}, 0.5)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") || !strings.HasSuffix(got, "hooks:\r\n  sampling:\r\n    rate: 0.5\r\n") {
		t.Errorf("got %q", got)
	}
}

func TestApplyFormChangeToAnEmptyDocument(t *testing.T) {
	got, err := applyFormChange("", []any{"config", "api_key"}, "${AMPLITUDE_API_KEY}")
	if err != nil || got != "config:\n  api_key: ${AMPLITUDE_API_KEY}\n" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestMinimalEdit(t *testing.T) {
	e := minimalEdit("a: 1\nb: héllo\n", "a: 1\nb: hallo\n")
	if e.Range.Start != (position{Line: 1, Character: 4}) || e.Range.End != (position{Line: 1, Character: 5}) || e.NewText != "a" {
		t.Errorf("edit = %+v", e)
	}
}
