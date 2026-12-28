package spec

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

func TestValidateEventDef_Names(t *testing.T) {
	for _, one := range []struct {
		change func(*EventDef)
		field  string // empty when it is fine
		value  string
	}{
		{func(d *EventDef) { d.Name = "../../esc" }, "name", `"../../esc"`},
		{func(d *EventDef) { d.Name = "a.b" }, "name", `"a.b"`},
		{func(d *EventDef) { d.Name = "3d_view" }, "name", `"3d_view"`},
		{func(d *EventDef) { d.Name = "a b" }, "name", `"a b"`},
		{func(d *EventDef) { d.Name = "_Kebab-case2" }, "", ""},
		{func(d *EventDef) { d.EventName = "a\nb" }, "event_name", `"a\nb"`},
		{func(d *EventDef) { d.EventName = `$pageview "24" é \ ${x}` }, "", ""},
		{func(d *EventDef) { d.Properties = map[string]PropertyDef{`a"b`: {Type: "string"}} }, `properties.a"b`, `"a\"b"`},
		{func(d *EventDef) { d.Properties = map[string]PropertyDef{"$id": {Type: "string"}} }, "properties.$id", `"$id"`},
		{func(d *EventDef) { d.Properties = map[string]PropertyDef{"Product ID": {Type: "string"}} }, "", ""},
		{func(d *EventDef) {
			d.Properties = map[string]PropertyDef{"a": {Type: "string", Enum: []string{"ok", "x\u2028y"}}}
		}, "properties.a.enum[1]", `"x\u2028y"`},
		{func(d *EventDef) {
			d.Properties = map[string]PropertyDef{"a": {Type: "string", Enum: []string{"N/A", `24"`, ""}}}
		}, "", ""},
		{func(d *EventDef) { d.Name, d.Status = "a.b", StatusDeleted }, "", ""},
		{func(d *EventDef) { d.Description = "two\nlines" }, "", ""},
	} {
		def := validProductViewedDef()
		one.change(def)
		errs := ValidateEventDef(def)
		if one.field == "" {
			if len(errs) > 0 {
				t.Errorf("%v", errs)
			}
			continue
		}
		if len(errs) != 1 || errs[0].Field != one.field || !strings.Contains(errs[0].Message, one.value) {
			t.Errorf("got %v, want one about %s with %s", errs, one.field, one.value)
		}
	}
}

// Editors check names with the JSON Schema.
func TestNamePatternsInJSONSchema(t *testing.T) {
	var schema struct {
		Properties struct {
			Name       struct{ Pattern string }
			Properties struct {
				PropertyNames struct{ Pattern string }
			}
		}
	}
	raw, ok := JSONSchema("event")
	if !ok {
		t.Fatal("no schema")
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties.Name.Pattern; got != eventNamePattern.String() {
		t.Errorf("name: %s", got)
	}
	if got := schema.Properties.Properties.PropertyNames.Pattern; got != propertyNamePattern.String() {
		t.Errorf("properties: %s", got)
	}
}

// Editors mark a name that isn't allowed where it is, also when it has dots.
func TestCheckEventDef_NamePositions(t *testing.T) {
	_, findings := CheckEventDef([]byte(`$schema: https://event-spec.io/schemas/event/v1
namespace: shop
name: page.viewed
version: 1-0-0
status: active
type: track
event_name: Page Viewed
properties:
  ok:
    type: string
  $id:
    type: string
  page.url.full:
    type: string
`))
	lines := map[string]int{}
	for _, f := range findings {
		lines[f.Field] = f.Line
	}
	want := map[string]int{"name": 3, "properties.$id": 11, "properties.page.url.full": 13}
	if !maps.Equal(lines, want) {
		t.Errorf("got %v, want %v", lines, want)
	}
}

// Only the names an event declares are restricted: a property_map key with dots is a path into an
// object, whose fields can have any name, and the provider can get any name.
func TestValidateEventDef_PathsIntoObjects(t *testing.T) {
	def := validProductViewedDef()
	def.Properties["price"] = PropertyDef{Type: PropertyTypeObject}
	def.ProviderOverrides = map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{
		"price.amount": "price_amount", "price.tax.$rate": "$tax", "price.net@eu": "price.net", "product_id": "item.id",
	}}}
	if errs := ValidateEventDef(def); len(errs) > 0 {
		t.Errorf("%v", errs)
	}
	if errs := CheckGenerated(def); len(errs) > 0 {
		t.Errorf("%v", errs)
	}
}
