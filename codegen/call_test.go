package codegen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/codegen"
	"github.com/dejanradmanovic/event-spec/codegen/audit"
	"github.com/dejanradmanovic/event-spec/spec"
)

// testEveryTypeEvent has a required and an optional property of every type.
func testEveryTypeEvent() *spec.EventDef {
	types := []spec.PropertyType{
		spec.PropertyTypeString, spec.PropertyTypeNumber, spec.PropertyTypeInteger,
		spec.PropertyTypeBoolean, spec.PropertyTypeObject, spec.PropertyTypeArray,
	}
	props := map[string]spec.PropertyDef{
		"rating":   {Type: spec.PropertyTypeNumber, Required: true, Minimum: ptrFloat(2.5), Maximum: ptrFloat(5)},
		"quantity": {Type: spec.PropertyTypeInteger, Required: true, Minimum: ptrFloat(9.5)},
		"discount": {Type: spec.PropertyTypeNumber, Required: true, Maximum: ptrFloat(-3)},
		"default":  {Type: spec.PropertyTypeString, Required: true, Enum: []string{"in", "a \"$b\""}},
	}
	for _, typ := range types {
		props["a_"+string(typ)] = spec.PropertyDef{Type: typ, Required: true}
		props["b_"+string(typ)] = spec.PropertyDef{Type: typ}
	}
	return &spec.EventDef{
		Name: "everything_sent", EventName: "Everything Sent", Version: "1-0-0", Namespace: "core",
		Status: spec.StatusActive, Type: spec.TypeTrack, Properties: props,
	}
}

func TestExampleCall(t *testing.T) {
	onlyOptional := &spec.EventDef{
		Name: "search_used", EventName: "Search Used", Version: "1-0-0", Status: spec.StatusActive, Type: spec.TypeTrack,
		Properties: map[string]spec.PropertyDef{"query": {Type: spec.PropertyTypeString}},
	}
	events := append(testEvents(), onlyOptional, testEveryTypeEvent())
	events = append(events, testTypeEvents()...)
	outDir := t.TempDir()
	for _, lang := range []string{"go", "typescript", "kotlin", "swift", "python"} {
		scanner, err := audit.NewScanner(lang)
		if err != nil {
			t.Fatal(err)
		}
		var calls []string
		for _, def := range events {
			call, err := codegen.ExampleCall(def, lang)
			if err != nil {
				t.Fatalf("%s in %s: %v", def.Name, lang, err)
			}
			calls = append(calls, call)
			if !auditFinds(t, scanner, def, lang, call) {
				t.Errorf("event-spec audit doesn't find the call in %s:\n%s", lang, call)
			}
		}
		if err := os.WriteFile(filepath.Join(outDir, lang+".txt"), []byte(strings.Join(calls, "\n\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	compareOrUpdate(t, outDir, filepath.Join("testdata", "calls"))
}

// auditFinds reports whether a scan of a file with call in it finds that def is used. An example
// that it misses would make the event look unused.
func auditFinds(t *testing.T, scanner *audit.Scanner, def *spec.EventDef, lang, call string) bool {
	t.Helper()
	lc, err := codegen.LookupLang(lang)
	if err != nil {
		t.Fatal(err)
	}
	if lang == "go" {
		call = "package app\n\nfunc use() {\n" + call + "\n}\n"
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app"+lc.FileExt), []byte(call), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := scanner.ScanDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(audit.BuildReport("app", lang, []*spec.EventDef{def}, result).Used) == 1
}

func TestExampleCall_Refused(t *testing.T) {
	unsafe := testSessionStartedEvent()
	unsafe.Name = "x(); evil"
	for name, tc := range map[string]struct {
		def  *spec.EventDef
		lang string
	}{
		"an unknown language": {testSessionStartedEvent(), "cobol"},
		"a deleted event":     {testDeletedEvent(), "go"},
		"an unsafe name":      {unsafe, "go"},
	} {
		if call, err := codegen.ExampleCall(tc.def, tc.lang); err == nil {
			t.Errorf("%s: got %q, want an error", name, call)
		}
	}
}
