package spec

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUnknownFields_NestedPathsAndLines(t *testing.T) {
	data := []byte(`$schema: "https://event-spec.io/schemas/event/v1"
name: product_viewed
hooks:
  sampling:
    rte: 0.5
  validation:
    mode: warn
properties:
  price:
    type: number
    nullable: true
sampling:
  strategy: random
provider_overrides:
  ga4:
    event_name: view_item
    propery_map: {}
`)
	got := unknownFields(data, reflect.TypeOf(EventDef{}))
	want := []UnknownField{
		{Path: "hooks.sampling.rte", Line: 5},
		{Path: "properties.price.nullable", Line: 11},
		{Path: "sampling", Line: 12},
		{Path: "provider_overrides.ga4.propery_map", Line: 17},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unknownFields =\n  %+v\nwant\n  %+v", got, want)
	}
}

func TestUnknownFields_MapKeysAndFreeFormConfigAreAllowed(t *testing.T) {
	// Property names, pin keys and a destination's config keys are data, not fields.
	if got := unknownFields([]byte(`name: amplitude
provider: amplitude
config:
  api_key: k
  anything: goes
`), reflect.TypeOf(DestinationDef{})); len(got) != 0 {
		t.Errorf("destination: unexpected unknown fields %+v", got)
	}
	if got := unknownFields([]byte(`name: web
language: typescript
events: ["**"]
version_pinning:
  ecommerce/product_viewed: "1-0-0"
output:
  path: ./out
`), reflect.TypeOf(SourceDef{})); len(got) != 0 {
		t.Errorf("source: unexpected unknown fields %+v", got)
	}
}

func TestValidate_ReportsUnknownFields(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	ev, err := LoadEventDef(write("event.yaml", `$schema: "https://event-spec.io/schemas/event/v1"
name: e
namespace: n
version: "1-0-0"
status: active
type: track
event_name: E
sampling:
  strategy: random
`))
	if err != nil {
		t.Fatal(err)
	}
	src, err := LoadSourceDef(write("source.yaml", "name: s\nlanguage: go\noutput:\n  path: ./out\naudit:\n  coverage_minimum: 80\n"))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := LoadDestinationDef(write("dest.yaml", "name: d\ntype: amplitude\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := write("event-spec.yaml", "version: 1\nworkspace: w\nregistry:\n  mode: local\n  remte: x\n")
	cfg, err := LoadWorkspaceConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		errs []ValidationError
		want string
	}{
		{"event", ValidateEventDef(ev), "sampling: unknown field (line 8); sampling goes under hooks: hooks.sampling"},
		{"source", ValidateSourceDef(src), "audit.coverage_minimum: unknown field (line 6)"},
		{"destination", ValidateDestinationDef(dst), "type: unknown field (line 2); name the provider with provider:"},
		{"workspace", ValidateWorkspaceConfig(cfg, cfgPath), "registry.remte: unknown field (line 5)"},
	}
	for _, c := range cases {
		var found bool
		for _, e := range c.errs {
			if strings.HasSuffix(e.Error(), c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: want an error ending %q, got %v", c.name, c.want, c.errs)
		}
	}
}

func TestResolveSecret_UnsetTypeExpandsReference(t *testing.T) {
	t.Setenv("EVENT_SPEC_TEST_KEY", "from-env")

	if got, err := ResolveSecret("${EVENT_SPEC_TEST_KEY}", ""); err != nil || got != "from-env" {
		t.Errorf(`ResolveSecret("${EVENT_SPEC_TEST_KEY}", "") = %q, %v; want "from-env"`, got, err)
	}
	if got, err := ResolveSecret("plain-key", ""); err != nil || got != "plain-key" {
		t.Errorf(`ResolveSecret("plain-key", "") = %q, %v; want "plain-key"`, got, err)
	}
	if got, err := ResolveSecret("${EVENT_SPEC_TEST_KEY}", "inline"); err != nil || got != "${EVENT_SPEC_TEST_KEY}" {
		t.Errorf(`ResolveSecret(ref, "inline") = %q, %v; want the reference unchanged`, got, err)
	}
	if _, err := ResolveSecret("${EVENT_SPEC_TEST_UNSET}", ""); err == nil {
		t.Error("want an error for an unset variable")
	}
}

// client_validation, mode and runtime_endpoint were removed from sources: a source that
// still sets them is told so.
func TestUnknownFields_RemovedSourceKeys(t *testing.T) {
	data := []byte("name: s\nlanguage: go\nclient_validation: true\nmode: server_proxied\nruntime_endpoint: https://x\n")
	got := unknownFields(data, reflect.TypeOf(SourceDef{}))
	want := []UnknownField{{Path: "client_validation", Line: 3}, {Path: "mode", Line: 4}, {Path: "runtime_endpoint", Line: 5}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unknownFields = %+v, want %+v", got, want)
	}
}
