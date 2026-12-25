package spec

import (
	"strings"
	"testing"
)

func TestValidateEventDef_providerOverrides(t *testing.T) {
	cases := []struct {
		name     string
		typ      EventType
		props    map[string]PropertyDef
		override map[string]ProviderOverride
		field    string // "" means valid
		message  string
	}{
		{
			name:     "valid rename and event name",
			override: map[string]ProviderOverride{"ga4": {EventName: "view_item", PropertyMap: map[string]string{"product_id": "item_id", "product_name": "item_name"}}},
		},
		{
			name:     "swap two names",
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id": "product_name", "product_name": "product_id"}}},
		},
		{
			name:     "unknown property",
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"sku": "item_id"}}},
			field:    "provider_overrides.ga4.property_map.sku",
			message:  "is not a property of this event",
		},
		{
			name:     "empty target",
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id": " "}}},
			field:    "provider_overrides.ga4.property_map.product_id",
			message:  "must name the property",
		},
		{
			name:     "two properties to one name",
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id": "item", "product_name": "item"}}},
			field:    "provider_overrides.ga4.property_map",
			message:  `properties "product_id" and "product_name" would both be sent as "item"`,
		},
		{
			name:     "rename onto a kept property",
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id": "price"}}},
			field:    "provider_overrides.ga4.property_map",
			message:  "would both be sent as \"price\"",
		},
		{
			name:     "event name on identify",
			typ:      TypeIdentify,
			override: map[string]ProviderOverride{"ga4": {EventName: "login"}},
			field:    "provider_overrides.ga4.event_name",
			message:  "only a track event",
		},
		{
			name:     "property map on alias",
			typ:      TypeAlias,
			props:    map[string]PropertyDef{},
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id": "item_id"}}},
			field:    "provider_overrides.ga4.property_map",
			message:  "an alias event has no properties",
		},
		{
			name:     "dotted path into an object",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"address.city": "ship_city", "address.geo.lat": "ship_lat", "address": "addr"}}},
		},
		{
			name:     "dotted path into a string",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"product_id.x": "x"}}},
			field:    "provider_overrides.ga4.property_map.product_id.x",
			message:  `"product_id" is a string`,
		},
		{
			name:     "dotted path into an unknown property",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"shipping.city": "x"}}},
			field:    "provider_overrides.ga4.property_map.shipping.city",
			message:  `"shipping" is not a property`,
		},
		{
			name:     "empty segment",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"address..city": "x"}}},
			field:    "provider_overrides.ga4.property_map.address..city",
			message:  "a name between each pair of dots",
		},
		{
			name:     "path onto a property",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"address.city": "price"}}},
			field:    "provider_overrides.ga4.property_map",
			message:  `"price" and "address.city" would both be sent as "price"`,
		},
		{
			name:     "two paths onto one name",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"address.city": "c", "address.country": "c"}}},
			field:    "provider_overrides.ga4.property_map",
			message:  `"address.city" and "address.country" would both be sent as "c"`,
		},
		{
			name:     "path with an empty target",
			props:    withAddress(),
			override: map[string]ProviderOverride{"ga4": {PropertyMap: map[string]string{"address.city": ""}}},
			field:    "provider_overrides.ga4.property_map.address.city",
			message:  "must name the property",
		},
		{
			name:     "blank key",
			override: map[string]ProviderOverride{" ": {EventName: "x"}},
			field:    "provider_overrides",
			message:  "a key must name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := validProductViewedDef()
			if tc.typ != "" {
				def.Type = tc.typ
			}
			if tc.props != nil {
				def.Properties = tc.props
			}
			def.ProviderOverrides = tc.override
			errs := ValidateEventDef(def)
			if tc.field == "" {
				if len(errs) != 0 {
					t.Fatalf("expected no errors, got %v", errs)
				}
				return
			}
			for _, e := range errs {
				if e.Field == tc.field && strings.Contains(e.Message, tc.message) {
					return
				}
			}
			t.Fatalf("expected %s: %s, got %v", tc.field, tc.message, errs)
		})
	}
}

func withAddress() map[string]PropertyDef {
	props := validProductViewedDef().Properties
	props["address"] = PropertyDef{Type: PropertyTypeObject}
	return props
}
