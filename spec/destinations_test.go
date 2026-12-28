package spec

import "testing"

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
		{"**/**", "anything", "goes", true},
		{"**/**", "nested/deeper", "goes", true},
		{"*/*", "anything", "goes", true},
		{"*/**", "anything", "goes", true},
		{"*/**", "nested/deeper", "goes", true},
		// a glob in the namespace
		{"shop*/**", "shop_eu", "order_placed", true},
		{"shop*/**", "shop_eu/web", "order_placed", true},
		{"shop*/**", "auth", "order_placed", false},
		{"[/**", "auth", "order_placed", false},
		// nested namespaces
		{"ecommerce/**", "ecommerce/cart", "opened", true},
		{"ecommerce/cart/**", "ecommerce", "opened", false},
		// namespace wildcard
		{"ecommerce/**", "ecommerce", "product_viewed", true},
		{"ecommerce/**", "ecommerce", "order_completed", true},
		{"ecommerce/**", "auth", "user_signed_up", false},
		// single-star wildcard within namespace
		{"ecommerce/*", "ecommerce", "product_viewed", true},
		{"ecommerce/*", "auth", "product_viewed", false},
		// no false positive on partial prefix
		{"eco/**", "ecommerce", "product_viewed", false},
		// a glob within the name
		{"ecommerce/checkout_*", "ecommerce", "checkout_started", true},
		{"ecommerce/checkout_*", "ecommerce", "product_viewed", false},
	}

	for _, tc := range cases {
		got := MatchesEventPattern(tc.pattern, tc.namespace, tc.name)
		if got != tc.want {
			t.Errorf("MatchesEventPattern(%q, %q, %q) = %v, want %v",
				tc.pattern, tc.namespace, tc.name, got, tc.want)
		}
	}
}

func messages(verrs []ValidationError) []string {
	out := make([]string, len(verrs))
	for i, e := range verrs {
		out[i] = e.Error()
	}
	return out
}

func TestCheckDestinationNames(t *testing.T) {
	errs, warns := CheckDestinationNames([]*DestinationDef{
		{Name: "amplitude", SourcePath: "destinations/amplitude.yaml"},
		{Name: "amplitude", SourcePath: "destinations/amplitude-eu.yaml"},
		{Name: "relay", SourcePath: "destinations/relay.yaml"},
	})
	if got := messages(errs); len(got) != 1 || got[0] != `destinations/amplitude-eu.yaml: name: destination "amplitude" is also defined in destinations/amplitude.yaml` {
		t.Errorf("errs = %q", got)
	}
	if got := messages(warns); len(got) != 1 || got[0] != `destinations/amplitude-eu.yaml: name: destination "amplitude" is in amplitude-eu.yaml; name the file amplitude.yaml` {
		t.Errorf("warns = %q", got)
	}
}

func TestCheckSourceDestinations(t *testing.T) {
	src := &SourceDef{Name: "web", SourcePath: "sources/web.yaml", Destinations: []string{"amplitude", "amplitdue"}}
	got := messages(CheckSourceDestinations(src, map[string]bool{"amplitude": true}))
	if len(got) != 1 || got[0] != `sources/web.yaml: destinations: no destination is named "amplitdue"` {
		t.Errorf("errs = %q", got)
	}
}

func TestCheckEventDestinations(t *testing.T) {
	names := map[string]bool{"amplitude": true, "relay": true, "warehouse": true}
	web := &SourceDef{Name: "web", Events: []string{"ecommerce/checkout_*"}, Destinations: []string{"amplitude"}}
	api := &SourceDef{Name: "api", Events: []string{"ecommerce/**"}, Destinations: []string{"relay"}}
	bare := &SourceDef{Name: "bare", Events: []string{"**"}}
	ev := func(name string, dests ...string) *EventDef {
		return &EventDef{Namespace: "ecommerce", Name: name, SourcePath: "specs/" + name + ".yaml", Destinations: dests}
	}
	tests := []struct {
		name    string
		ev      *EventDef
		sources []*SourceDef
		names   map[string]bool
		want    []string
	}{
		{"listed by one of its sources", ev("checkout_started", "amplitude", "relay"), []*SourceDef{web, api, bare}, names, nil},
		{"listed by no source that sends it", ev("product_viewed", "amplitude"), []*SourceDef{web, api, bare}, names,
			[]string{`specs/product_viewed.yaml: destinations: "amplitude" is not a destination of any source that sends this event (api)`}},
		{"no source lists destinations: any destination", ev("product_viewed", "warehouse", "nope"), []*SourceDef{bare}, names,
			[]string{`specs/product_viewed.yaml: destinations: no destination is named "nope"`}},
		{"nothing to check against", ev("product_viewed", "anything"), []*SourceDef{bare}, map[string]bool{}, nil},
		{"no destinations", ev("product_viewed"), []*SourceDef{web}, names, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := messages(CheckEventDestinations(tt.ev, tt.sources, tt.names))
			if len(got) != len(tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("got %q, want %q", got[i], tt.want[i])
				}
			}
		})
	}
}
