package analytics_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/dejanradmanovic/event-spec/analytics"
	"github.com/dejanradmanovic/event-spec/testutil"
)

func TestWithProviderOverrides_renamesPerDestination(t *testing.T) {
	ga4 := testutil.NewCaptureProvider("ga4")
	ga4EU := testutil.NewCaptureProvider("ga4")
	amp := testutil.NewCaptureProvider("amplitude")
	hook := &propsSeenByHook{}
	client := analytics.NewClient(
		analytics.WithProviders(ga4, amp),
		analytics.WithNamedProvider("ga4-eu", ga4EU),
		analytics.WithHooks(hook),
	)
	overrides := map[string]analytics.ProviderOverride{
		"ga4":    {EventName: "view_item", PropertyMap: map[string]string{"product_id": "item_id"}},
		"ga4-eu": {EventName: "view_item_eu", PropertyMap: map[string]string{"product_id": "item"}},
	}
	props := map[string]any{"product_id": "p1", "price": 9.5}
	if err := client.Track(context.Background(), analytics.Event{Name: "Product Viewed", Properties: props},
		analytics.WithProviderOverrides(overrides)); err != nil {
		t.Fatal(err)
	}

	check := func(name string, c *testutil.CaptureProvider, event string, want map[string]any) {
		t.Helper()
		if len(c.Tracks) != 1 {
			t.Fatalf("%s: %d tracks, want 1", name, len(c.Tracks))
		}
		if got := c.Tracks[0]; got.EventName != event || !reflect.DeepEqual(got.Properties, want) {
			t.Errorf("%s got %q %v, want %q %v", name, got.EventName, got.Properties, event, want)
		}
	}
	// By type name; by destination name, which wins over the type name; no override.
	check("ga4", ga4, "view_item", map[string]any{"item_id": "p1", "price": 9.5})
	check("ga4-eu", ga4EU, "view_item_eu", map[string]any{"item": "p1", "price": 9.5})
	check("amplitude", amp, "Product Viewed", props)

	if !reflect.DeepEqual(hook.seen, []map[string]any{props}) {
		t.Errorf("hooks saw %v, want the spec's names", hook.seen)
	}
	if _, ok := props["item_id"]; ok {
		t.Error("the caller's properties were changed")
	}
}

func TestWithProviderOverrides_typeNameAppliesToNamedProvider(t *testing.T) {
	eu := testutil.NewCaptureProvider("ga4")
	client := analytics.NewClient(analytics.WithNamedProvider("ga4-eu", eu))
	err := client.Track(context.Background(), analytics.Event{Name: "A", Properties: map[string]any{"a": 1}},
		analytics.WithProviderOverrides(map[string]analytics.ProviderOverride{"ga4": {EventName: "b", PropertyMap: map[string]string{"a": "x"}}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := eu.Tracks[0]; got.EventName != "b" || !reflect.DeepEqual(got.Properties, map[string]any{"x": 1}) {
		t.Errorf("got %q %v", got.EventName, got.Properties)
	}
}

func TestWithProviderOverrides_swapAndReplace(t *testing.T) {
	c := testutil.NewCaptureProvider("ga4")
	client := analytics.NewClient(analytics.WithProviders(c))
	props := map[string]any{"a": 1, "b": 2, "c": 3}
	err := client.Track(context.Background(), analytics.Event{Name: "E", Properties: props},
		analytics.WithProviderOverrides(map[string]analytics.ProviderOverride{"ga4": {PropertyMap: map[string]string{"a": "b", "b": "a", "missing": "m"}}}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := c.Tracks[0].Properties, map[string]any{"a": 2, "b": 1, "c": 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// A renamed property replaces one the call sends under the new name.
	c.Reset()
	err = client.Track(context.Background(), analytics.Event{Name: "E", Properties: props},
		analytics.WithProviderOverrides(map[string]analytics.ProviderOverride{"ga4": {PropertyMap: map[string]string{"a": "c"}}}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := c.Tracks[0].Properties, map[string]any{"b": 2, "c": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestWithProviderOverrides_otherOperations(t *testing.T) {
	c := testutil.NewCaptureProvider("ga4")
	client := analytics.NewClient(analytics.WithProviders(c))
	ctx := context.Background()
	opt := analytics.WithProviderOverrides(map[string]analytics.ProviderOverride{
		"ga4": {EventName: "ignored", PropertyMap: map[string]string{"plan": "tier"}},
	})
	if err := client.Identify(ctx, "u1", map[string]any{"plan": "pro"}, opt); err != nil {
		t.Fatal(err)
	}
	if err := client.Group(ctx, "g1", map[string]any{"plan": "pro"}, opt); err != nil {
		t.Fatal(err)
	}
	if err := client.Page(ctx, "Home", map[string]any{"plan": "pro"}, opt); err != nil {
		t.Fatal(err)
	}
	if got := c.Identifies[0].Traits; !reflect.DeepEqual(got, map[string]any{"tier": "pro"}) {
		t.Errorf("identify traits %v", got)
	}
	if got := c.Groups[0]; got.GroupID != "g1" || !reflect.DeepEqual(got.Traits, map[string]any{"tier": "pro", "group_id": "g1"}) {
		t.Errorf("group %q %v", got.GroupID, got.Traits)
	}
	if got := c.Pages[0]; got.Name != "Home" || got.Properties["tier"] != "pro" || got.Properties["plan"] != nil {
		t.Errorf("page %q %v", got.Name, got.Properties)
	}
}

func TestWithProviderOverrides_emptyClears(t *testing.T) {
	c := testutil.NewCaptureProvider("ga4")
	client := analytics.NewClient(analytics.WithProviders(c))
	err := client.Track(context.Background(), analytics.Event{Name: "E"},
		analytics.WithProviderOverrides(map[string]analytics.ProviderOverride{"ga4": {EventName: "x"}}),
		analytics.WithProviderOverrides(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Tracks[0].EventName != "E" {
		t.Errorf("event name %q, want E", c.Tracks[0].EventName)
	}
}
