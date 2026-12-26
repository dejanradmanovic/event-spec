package audit_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dejanradmanovic/event-spec/codegen/audit"
	_ "github.com/dejanradmanovic/event-spec/codegen/python"
	"github.com/dejanradmanovic/event-spec/spec"
)

// ─── Matcher tests ────────────────────────────────────────────────────────────

func TestGoMatcher_FindUsages(t *testing.T) {
	src := []byte(`package main

import (
	"context"
	analytics "github.com/example/analytics"
)

func main() {
	es.ProductViewed(ctx, analytics.ProductViewedProperties{})
	es.CheckoutStarted(ctx, analytics.CheckoutStartedProperties{})
	client.Track(ctx, analytics.Event{Name: "legacy_event"})
}
`)
	m := audit.NewGoMatcher()
	methods, rawTracks, err := m.FindUsages("main.go", src)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := methods["ProductViewed"]; !ok {
		t.Error("expected ProductViewed in methods")
	}
	if _, ok := methods["CheckoutStarted"]; !ok {
		t.Error("expected CheckoutStarted in methods")
	}
	if _, ok := rawTracks["legacy_event"]; !ok {
		t.Error("expected legacy_event in rawTracks")
	}
}

func TestTypeScriptMatcher_FindUsages(t *testing.T) {
	src := []byte(`
import { EventSpec } from './generated';

const es = new EventSpec(client);
es.productViewed({ productId: '123' });
es.checkoutStarted({ cartValue: 99 });
client.track({ name: 'rogueEvent', properties: {} });
// es.commented();
`)
	m := audit.NewTypeScriptMatcher()
	methods, rawTracks, err := m.FindUsages("app.ts", src)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := methods["productViewed"]; !ok {
		t.Error("expected productViewed in methods")
	}
	if _, ok := methods["checkoutStarted"]; !ok {
		t.Error("expected checkoutStarted in methods")
	}
	if _, ok := rawTracks["rogueEvent"]; !ok {
		t.Error("expected rogueEvent in rawTracks")
	}
	if _, ok := methods["commented"]; ok {
		t.Error("should not find commented-out calls")
	}
}

func TestSwiftMatcher_FindUsages(t *testing.T) {
	src := []byte(`
import EventSpec

let es = EventSpec(client: client)
es.productViewed(ProductViewedProperties(productId: "123"))
es.checkoutStarted(CheckoutStartedProperties())
client.track(event: "rawEvent")
`)
	m := audit.NewSwiftMatcher()
	methods, rawTracks, err := m.FindUsages("App.swift", src)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, ok := methods["productViewed"]; !ok {
		t.Error("expected productViewed in methods")
	}
	if _, ok := methods["checkoutStarted"]; !ok {
		t.Error("expected checkoutStarted in methods")
	}
	if _, ok := rawTracks["rawEvent"]; !ok {
		t.Error("expected rawEvent in rawTracks")
	}
}

// ─── Scanner tests ────────────────────────────────────────────────────────────

func TestNewScanner_UnsupportedLanguage(t *testing.T) {
	_, err := audit.NewScanner("cobol")
	if err == nil {
		t.Fatal("expected error for unsupported language")
	}
}

func TestScanner_ScanDir_Go(t *testing.T) {
	dir := t.TempDir()

	content := `package analytics

func use(es EventSpec) {
	es.ProductViewed(nil)
	es.OrderCompleted(nil)
}
`
	if err := os.WriteFile(filepath.Join(dir, "app.go"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}

	scanner, err := audit.NewScanner("go")
	if err != nil {
		t.Fatal(err)
	}
	result, err := scanner.ScanDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if result.ScannedFiles != 1 {
		t.Errorf("expected 1 scanned file, got %d", result.ScannedFiles)
	}
	if _, ok := result.MethodCalls["ProductViewed"]; !ok {
		t.Error("expected ProductViewed in MethodCalls")
	}
	if _, ok := result.MethodCalls["OrderCompleted"]; !ok {
		t.Error("expected OrderCompleted in MethodCalls")
	}
}

func TestScanner_SkipsVendorDir(t *testing.T) {
	dir := t.TempDir()

	// Create a vendor directory with a Go file.
	vendorDir := filepath.Join(dir, "vendor", "pkg")
	if err := os.MkdirAll(vendorDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vendorDir, "file.go"), []byte(`package pkg
func f(es ES) { es.ShouldNotBeSeen(nil) }
`), 0600); err != nil {
		t.Fatal(err)
	}

	// Create a file in the root.
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(`package main
func main() { es.ProductViewed(nil) }
`), 0600); err != nil {
		t.Fatal(err)
	}

	scanner, _ := audit.NewScanner("go")
	result, err := scanner.ScanDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := result.MethodCalls["ShouldNotBeSeen"]; ok {
		t.Error("vendor directory should be skipped")
	}
	if _, ok := result.MethodCalls["ProductViewed"]; !ok {
		t.Error("root file should be scanned")
	}
}

// ─── Coverage / Report tests ─────────────────────────────────────────────────

func TestBuildReport_UsedUnusedRogue(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "product_viewed", Namespace: "ecommerce", Version: "1-0-0", SourcePath: "specs/ecommerce/product_viewed/1-0-0.yaml"},
		{Name: "order_completed", Namespace: "ecommerce", Version: "1-0-0", SourcePath: "specs/ecommerce/order_completed/1-0-0.yaml", Required: true},
	}

	result := &audit.ScanResult{
		ScannedFiles: 5,
		MethodCalls: map[string][]audit.Location{
			"ProductViewed": {{File: "app.go", Line: 10}},
			"RogueMethod":   {{File: "app.go", Line: 20}},
		},
		RawTrackCalls: map[string][]audit.Location{
			// A spec event's name, sent raw, bypasses its wrapper: still rogue.
			"Product Viewed": {{File: "app.go", Line: 30}},
			"Legacy Event":   {{File: "app.go", Line: 40}},
		},
	}

	report := audit.BuildReport("test-source", "go", defs, result)

	if len(report.Used) != 1 || report.Used[0].EventKey != "ecommerce/product_viewed" {
		t.Errorf("expected 1 used event, got %+v", report.Used)
	}
	if len(report.Unused) != 1 || report.Unused[0].EventKey != "ecommerce/order_completed" {
		t.Errorf("expected 1 unused event, got %+v", report.Unused)
	}
	if !report.Unused[0].Required {
		t.Error("order_completed should be marked required")
	}
	// RogueMethod is any method the app calls, such as fmt.Println: not an event.
	if len(report.Rogue) != 2 || report.Rogue[0].EventName != "Legacy Event" || report.Rogue[1].EventName != "Product Viewed" {
		t.Errorf("rogue = %+v, want the two raw track calls", report.Rogue)
	}

	expected := 50.0
	if report.CoveragePct != expected {
		t.Errorf("expected %.1f%% coverage, got %.1f%%", expected, report.CoveragePct)
	}
}

func TestBuildReport_CoverageFullyUsed(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "page_viewed", Namespace: "app", Version: "1-0-0"},
	}
	result := &audit.ScanResult{
		ScannedFiles:  3,
		MethodCalls:   map[string][]audit.Location{"PageViewed": {{File: "x.go", Line: 1}}},
		RawTrackCalls: map[string][]audit.Location{},
	}
	report := audit.BuildReport("src", "go", defs, result)

	if report.CoveragePct != 100.0 {
		t.Errorf("expected 100%% coverage, got %.1f%%", report.CoveragePct)
	}
	if len(report.Unused) != 0 {
		t.Errorf("expected no unused events")
	}
}

func TestReport_WriteText(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "product_viewed", Namespace: "ecommerce", Version: "1-0-0"},
	}
	result := &audit.ScanResult{
		ScannedFiles:  2,
		MethodCalls:   map[string][]audit.Location{"ProductViewed": {{File: "app.go", Line: 5}}},
		RawTrackCalls: map[string][]audit.Location{},
	}
	report := audit.BuildReport("my-app", "go", defs, result)

	var buf bytes.Buffer
	report.WriteText(&buf)
	out := buf.String()

	if !strings.Contains(out, "my-app") {
		t.Error("text report should contain source name")
	}
	if !strings.Contains(out, "ecommerce/product_viewed") {
		t.Error("text report should contain event key")
	}
	if !strings.Contains(out, "100.0%") {
		t.Error("text report should show 100% coverage")
	}
}

func TestReport_WriteJSON(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "product_viewed", Namespace: "ecommerce", Version: "1-0-0"},
	}
	result := &audit.ScanResult{
		ScannedFiles:  1,
		MethodCalls:   map[string][]audit.Location{},
		RawTrackCalls: map[string][]audit.Location{},
	}
	report := audit.BuildReport("my-app", "go", defs, result)

	var buf bytes.Buffer
	if err := report.WriteJSON(&buf); err != nil {
		t.Fatalf("WriteJSON error: %v", err)
	}
	out := buf.String()

	if !strings.Contains(out, `"source"`) {
		t.Error("JSON report should have source field")
	}
	if !strings.Contains(out, `"coverage_pct"`) {
		t.Error("JSON report should have coverage_pct field")
	}
}

func TestReport_WriteHTML(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "product_viewed", Namespace: "ecommerce", Version: "1-0-0"},
	}
	result := &audit.ScanResult{
		ScannedFiles:  1,
		MethodCalls:   map[string][]audit.Location{"ProductViewed": {{File: "app.go", Line: 1}}},
		RawTrackCalls: map[string][]audit.Location{},
	}
	report := audit.BuildReport("my-app", "go", defs, result)

	var buf bytes.Buffer
	report.WriteHTML(&buf)
	out := buf.String()

	if !strings.Contains(out, "<!DOCTYPE html>") {
		t.Error("HTML report should be a valid HTML document")
	}
	if !strings.Contains(out, "my-app") {
		t.Error("HTML report should contain source name")
	}
}

// methodLines and rawLines give each name found with its lines, for compact assertions.
func methodLines(m map[string][]audit.Location) map[string][]int {
	out := map[string][]int{}
	for name, locs := range m {
		for _, l := range locs {
			out[name] = append(out[name], l.Line)
		}
	}
	return out
}

func TestTypeScriptMatcher_SkipsCommentsAndStrings(t *testing.T) {
	src := []byte(`const a = 1; // es.trailingComment()
/* es.blockComment()
   es.blockComment() */
const s = "es.inString()";
const t = ` + "`es.inTemplate() ${es.interpolated()}`" + `;
es
  .acrossLines(
    {});
es?.optionalChain();
client.track('Product Viewed', { productId: '1' });
client.track({
  context: { name: 'not this one' },
  name: 'Checkout Started',
});
`)
	methods, rawTracks, err := audit.NewTypeScriptMatcher().FindUsages("app.ts", src)
	if err != nil {
		t.Fatal(err)
	}
	got := methodLines(methods)
	want := map[string][]int{"interpolated": {5}, "acrossLines": {7}, "optionalChain": {9}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("methods = %v, want %v", got, want)
	}
	if got := methodLines(rawTracks); !reflect.DeepEqual(got, map[string][]int{"Product Viewed": {10}, "Checkout Started": {11}}) {
		t.Errorf("raw tracks = %v", got)
	}
}

func TestTypeScriptMatcher_LongLine(t *testing.T) {
	// A minified bundle: one line far past bufio.Scanner's 64 KB limit.
	src := []byte(strings.Repeat("var x=1;", 20000) + "es.productViewed({});")
	methods, _, err := audit.NewTypeScriptMatcher().FindUsages("bundle.js", src)
	if err != nil || len(methods["productViewed"]) != 1 {
		t.Errorf("methods = %v, %v", methods, err)
	}
}

func TestSwiftMatcher_SkipsCommentsAndStrings(t *testing.T) {
	src := []byte(`// es.lineComment()
/* outer /* es.nested() */ es.stillComment() */
let s = "es.inString() \(es.interpolated())"
let r = #"es.inRawString()"#
let m = """
es.inMultiline()
"""
try await es
    .acrossLines(Props())
try await client.track(Event(
    name: "Product Viewed",
    properties: ["a": 1]
))
try await client.track(Event("Checkout Started"))
client.track(event: "Legacy Event")
`)
	methods, rawTracks, err := audit.NewSwiftMatcher().FindUsages("App.swift", src)
	if err != nil {
		t.Fatal(err)
	}
	if got := methodLines(methods); !reflect.DeepEqual(got, map[string][]int{"interpolated": {3}, "acrossLines": {9}}) {
		t.Errorf("methods = %v", got)
	}
	want := map[string][]int{"Product Viewed": {10}, "Checkout Started": {14}, "Legacy Event": {15}}
	if got := methodLines(rawTracks); !reflect.DeepEqual(got, want) {
		t.Errorf("raw tracks = %v, want %v", got, want)
	}
}

func TestKotlinMatcher_FindUsages(t *testing.T) {
	src := []byte(`package app

// eventSpec.lineComment()
/* outer /* eventSpec.nested() */ eventSpec.stillComment() */
suspend fun EventSpec.definedHere(opts: TrackOptions? = null) {}

suspend fun checkout(eventSpec: EventSpec, client: Client) {
    eventSpec.productViewed(ProductViewedProperties(productId = "1"))
    val s = "eventSpec.inString() ${eventSpec.interpolated()} $name"
    val m = """
        eventSpec.inMultiline()
    """
    eventSpec
        .acrossLines()
    client.track(Event(name = "Checkout Started"))
    client.track(Event("Order Completed", mapOf("total" to 1)))
    client.track(
        Event(
            name = "Multi Line",
        ),
    )
}
`)
	methods, rawTracks, err := audit.NewKotlinMatcher().FindUsages("App.kt", src)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]int{"productViewed": {8}, "interpolated": {9}, "acrossLines": {14}}
	// ProductViewedProperties(, mapOf( and Event( aren't after a dot, and definedHere is a
	// definition.
	if got := methodLines(methods); !reflect.DeepEqual(got, want) {
		t.Errorf("methods = %v, want %v", got, want)
	}
	wantRaw := map[string][]int{"Checkout Started": {15}, "Order Completed": {16}, "Multi Line": {17}}
	if got := methodLines(rawTracks); !reflect.DeepEqual(got, wantRaw) {
		t.Errorf("raw tracks = %v, want %v", got, wantRaw)
	}
	if _, err := audit.NewScanner("kotlin"); err != nil {
		t.Errorf("NewScanner(kotlin): %v", err)
	}
}

// TestScanner_SkipsGeneratedFiles scans the golden output of every language audit scans: the
// wrappers call track themselves, and none of it may count as the app's code.
func TestScanner_SkipsGeneratedFiles(t *testing.T) {
	golden := filepath.Join("..", "testdata", "golden")
	for _, lang := range []string{"go", "typescript", "swift", "kotlin", "python"} {
		s, err := audit.NewScanner(lang)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.ScanDir(filepath.Join(golden, lang))
		if err != nil {
			t.Fatal(err)
		}
		if res.ScannedFiles != 0 || len(res.RawTrackCalls) != 0 || len(res.MethodCalls) != 0 {
			t.Errorf("%s: scanned %d generated file(s): methods %v, raw tracks %v", lang, res.ScannedFiles, res.MethodCalls, res.RawTrackCalls)
		}
	}

	// Only the header marks a file generated: a mention further down doesn't.
	dir := t.TempDir()
	body := "import { es } from './es';\n\n\n// Code generated by event-spec. DO NOT EDIT.\nes.productViewed({});\n"
	if err := os.WriteFile(filepath.Join(dir, "app.ts"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := audit.NewScanner("typescript")
	res, err := s.ScanDir(dir)
	if err != nil || res.ScannedFiles != 1 || len(res.MethodCalls["productViewed"]) != 1 {
		t.Errorf("a file mentioning the header later: %+v, %v", res, err)
	}
}

// TestGoldenFilesCarryTheGeneratedHeader keeps every engine writing the header the scanner
// skips generated files by, including engines added later.
func TestGoldenFilesCarryTheGeneratedHeader(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "testdata", "golden"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(path, "__pycache__") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if lines := strings.SplitN(string(data), "\n", 4); !strings.Contains(strings.Join(lines[:min(len(lines), 3)], "\n"), "Code generated by event-spec. DO NOT EDIT.") {
			t.Errorf("%s has no generated-code header in its first lines", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPythonMatcher_FindUsages(t *testing.T) {
	src := []byte(`from app import events
from app.events import product_viewed

# product_viewed(client)
def checkout_started(client):
    """checkout_started(client) in a docstring."""
    product_viewed(client, {"product_id": "1"})
    events.order_completed(
        client,
    )
    s = f"{events.interpolated(client)} and order_completed(client)"
    client.track(Event("Promo Clicked", {"a": 1}))
    client.track(
        Event(name="Multi Line"),
    )

class product_viewed_test:
    pass
`)
	methods, rawTracks, err := audit.NewPythonMatcher().FindUsages("app.py", src)
	if err != nil {
		t.Fatal(err)
	}
	got := methodLines(methods)
	for name, lines := range map[string][]int{"product_viewed": {7}, "order_completed": {8}, "interpolated": {11}} {
		if !reflect.DeepEqual(got[name], lines) {
			t.Errorf("%s at %v, want %v", name, got[name], lines)
		}
	}
	for _, name := range []string{"checkout_started", "product_viewed_test", "track"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s counted as a call: %v", name, got[name])
		}
	}
	if got := methodLines(rawTracks); !reflect.DeepEqual(got, map[string][]int{"Promo Clicked": {12}, "Multi Line": {13}}) {
		t.Errorf("raw tracks = %v", got)
	}
}

// TestBuildReport_PythonNames: Python wrappers are snake_case functions, keyword-escaped as
// the Python engine escapes them.
func TestBuildReport_PythonNames(t *testing.T) {
	defs := []*spec.EventDef{
		{Name: "product_viewed", Namespace: "shop", Version: "1-0-0"},
		{Name: "return", Namespace: "shop", Version: "1-0-0"},
	}
	result := &audit.ScanResult{MethodCalls: map[string][]audit.Location{
		"product_viewed": {{File: "app.py", Line: 1}},
		"return_":        {{File: "app.py", Line: 2}},
	}}
	if r := audit.BuildReport("api", "python", defs, result); len(r.Used) != 2 || len(r.Unused) != 0 {
		t.Errorf("used %+v, unused %+v", r.Used, r.Unused)
	}
}
