package form_test

import (
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/form"
	"github.com/dejanradmanovic/event-spec/spec"
)

const event = `$schema: https://event-spec.io/schemas/event/v1
namespace: shop
name: viewed
version: 1-0-0
status: active
type: track
event_name: Viewed
properties:
  size:
    type: text
`

func find(fields []form.Field, path string) *form.Field {
	for i := range fields {
		f := &fields[i]
		if form.Dotted(f.Path) == path {
			return f
		}
		for _, below := range [][]form.Field{f.Fields, f.Items, f.Entries} {
			if found := find(below, path); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestDescribe(t *testing.T) {
	fields, err := form.Describe("event", event)
	if err != nil {
		t.Fatal(err)
	}
	_, findings := spec.CheckEventDef([]byte(event))
	if rest := form.Attach(fields, append(findings, spec.Finding{Message: "about nothing"})); len(rest) != 1 {
		t.Errorf("%+v", rest)
	}
	size := find(fields, "properties.size.type")
	if size == nil || size.Type != "enum" || size.Value != "text" || size.Line != 10 || len(size.Findings) != 1 {
		t.Errorf("%+v", size)
	}
	if owner := find(fields, "owner"); owner == nil || owner.Set {
		t.Errorf("%+v", owner)
	}
	if last := fields[len(fields)-1]; last.Key != "property_priority" {
		t.Errorf("the last field is %s", last.Key)
	}
	for _, text := range []string{"- a", "a", "a: ["} {
		if _, err := form.Describe("event", text); err == nil {
			t.Errorf("%q is no event", text)
		}
	}
	if fields, err := form.Describe("event", ""); err != nil || len(fields) == 0 {
		t.Error(fields, err)
	}
}

func TestApply(t *testing.T) {
	got, err := form.Apply("event", event, []form.Change{
		{Path: []any{"properties", "size", "type"}, Value: "string"},
		{Path: []any{"properties", "size", "enum"}, Value: []any{"S"}},
		{Path: []any{"properties", "size", "enum", float64(1)}, Value: "M"},
	})
	if err != nil || !strings.HasSuffix(got, "    type: string\n    enum:\n      - S\n      - M\n") {
		t.Error(got, err)
	}
	for _, change := range []form.Change{
		{Path: nil, Value: 1},
		{Path: []any{"properties", 0.5}, Value: 1},
		{Path: []any{"destinations", float64(3)}, Value: "x"},
	} {
		if got, err := form.Apply("event", event, []form.Change{change}); err == nil {
			t.Errorf("%v: %s", change, got)
		}
	}
	key := []any{"config", "api_key"}
	if _, err := form.Apply("destination", "", []form.Change{{Path: key, Value: "abc"}}); err == nil {
		t.Error("took a secret itself")
	}
	if _, err := form.Apply("destination", "", []form.Change{{Path: key, Value: "${KEY}"}}); err != nil {
		t.Error(err)
	}
}
