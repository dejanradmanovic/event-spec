package spec

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

var updateSchemas = flag.Bool("update", false, "write docs/static/schemas from spec/schemas instead of comparing")

var schemaTypes = map[string]reflect.Type{
	"event":       reflect.TypeOf(EventDef{}),
	"source":      reflect.TypeOf(SourceDef{}),
	"destination": reflect.TypeOf(DestinationDef{}),
	"workspace":   reflect.TypeOf(WorkspaceConfig{}),
}

func loadSchemaDoc(t *testing.T, kind string) map[string]any {
	t.Helper()
	data, ok := JSONSchema(kind)
	if !ok {
		t.Fatalf("no schema for %s", kind)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%s schema is not JSON: %v", kind, err)
	}
	return doc
}

func compileKindSchema(t *testing.T, kind string) *jsonschema.Schema {
	t.Helper()
	data, _ := JSONSchema(kind)
	c := jsonschema.NewCompiler()
	if err := c.AddResource(SchemaURL(kind), bytes.NewReader(data)); err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	s, err := c.Compile(SchemaURL(kind))
	if err != nil {
		t.Fatalf("%s schema doesn't compile: %v", kind, err)
	}
	return s
}

func TestJSONSchemasCompile(t *testing.T) {
	for _, kind := range SchemaKinds {
		doc := loadSchemaDoc(t, kind)
		if doc["$id"] != SchemaURL(kind) {
			t.Errorf("%s: $id = %v, want %s", kind, doc["$id"], SchemaURL(kind))
		}
		compileKindSchema(t, kind)
	}
	if _, ok := JSONSchema("nope"); ok {
		t.Error("JSONSchema(nope) found a schema")
	}
}

// TestJSONSchemasMatchTheGoTypes keeps each schema's keys the YAML keys the loader reads, in
// both directions, at every level the loader checks for unknown keys.
func TestJSONSchemasMatchTheGoTypes(t *testing.T) {
	for _, kind := range SchemaKinds {
		matchType(t, kind, schemaTypes[kind], loadSchemaDoc(t, kind))
	}
}

func matchType(t *testing.T, path string, typ reflect.Type, schema map[string]any) {
	t.Helper()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch typ.Kind() {
	case reflect.Struct:
		props, _ := schema["properties"].(map[string]any)
		fields := yamlFields(typ)
		for name := range fields {
			if _, ok := props[name]; !ok {
				t.Errorf("%s: the schema has no %q, which the loader reads", path, name)
			}
		}
		for name := range props {
			if _, ok := fields[name]; !ok {
				t.Errorf("%s: the schema has %q, which the loader doesn't read", path, name)
			}
		}
		if schema["additionalProperties"] != false {
			t.Errorf("%s: want additionalProperties false, as the validator reports unknown keys", path)
		}
		for name, ft := range fields {
			if sub, ok := props[name].(map[string]any); ok {
				matchType(t, path+"."+name, ft, sub)
			}
		}
	case reflect.Map:
		elem := typ.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		if elem.Kind() != reflect.Struct {
			return // a map of scalars, or of anything (a destination's config)
		}
		sub, ok := schema["additionalProperties"].(map[string]any)
		if !ok {
			t.Errorf("%s: want additionalProperties to describe each entry", path)
			return
		}
		matchType(t, path+".*", elem, sub)
	default:
		// Scalars, lists and anything else: the loader checks no keys inside them.
	}
}

// TestJSONSchemasAcceptWhatValidateAccepts checks the schemas against every file
// event-spec validate accepts: the spec testdata, and the YAML examples in the docs.
func TestJSONSchemasAcceptWhatValidateAccepts(t *testing.T) {
	schemas := map[string]*jsonschema.Schema{}
	for _, kind := range SchemaKinds {
		schemas[kind] = compileKindSchema(t, kind)
	}

	type fixture struct {
		kind, name string
		data       []byte
	}
	var fixtures []fixture
	_ = filepath.WalkDir("testdata", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if kind := fixtureKind(path, data); kind != "" {
			fixtures = append(fixtures, fixture{kind, path, data})
		}
		return nil
	})
	docs, err := filepath.Glob(filepath.Join("..", "docs", "docs", "*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, md := range docs {
		data, rerr := os.ReadFile(md)
		if rerr != nil {
			t.Fatal(rerr)
		}
		for i, block := range yamlBlocks(string(data)) {
			if kind := fixtureKind(block.title, []byte(block.body)); kind != "" {
				fixtures = append(fixtures, fixture{kind, md + " block " + strconv.Itoa(i+1), []byte(block.body)})
			}
		}
	}

	checked := 0
	for _, f := range fixtures {
		if !validateAccepts(t, f.kind, f.data) {
			continue // an invalid example on purpose, or a fragment
		}
		var doc any
		if err := yaml.Unmarshal(f.data, &doc); err != nil {
			continue
		}
		if err := schemas[f.kind].Validate(jsonValue(t, doc)); err != nil {
			t.Errorf("%s: validate accepts this %s, the schema doesn't: %v", f.name, f.kind, err)
		}
		checked++
	}
	t.Logf("%d files checked of %d found", checked, len(fixtures))
	if checked < 20 {
		t.Errorf("only %d files checked; the fixture search has stopped finding them", checked)
	}
}

// fixtureKind is which schema a YAML file is for, from its name and content, or "".
func fixtureKind(name string, data []byte) string {
	name = filepath.ToSlash(name)
	for _, kind := range SchemaKinds {
		if bytes.Contains(data, []byte(SchemaURL(kind))) {
			return kind
		}
	}
	switch {
	case bytes.Contains(data, []byte("$schema:")):
		return "event"
	case strings.HasSuffix(name, "event-spec.yaml"):
		return "workspace"
	case strings.Contains(name, "sources/"):
		return "source"
	case strings.Contains(name, "destinations/"):
		return "destination"
	}
	return ""
}

// validateAccepts reports whether event-spec validate finds nothing wrong with data as a file
// of kind.
func validateAccepts(t *testing.T, kind string, data []byte) bool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.yaml")
	if kind == "destination" {
		// A destination named differently from its file is only a warning, but keep it quiet.
		var d struct {
			Name string `yaml:"name"`
		}
		_ = yaml.Unmarshal(data, &d)
		if d.Name != "" {
			path = filepath.Join(filepath.Dir(path), d.Name+".yaml")
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var errs []ValidationError
	switch kind {
	case "event":
		def, err := LoadEventDef(path)
		if err != nil {
			return false
		}
		errs = ValidateEventDef(def)
	case "source":
		def, err := LoadSourceDef(path)
		if err != nil {
			return false
		}
		errs = ValidateSourceDef(def)
	case "destination":
		def, err := LoadDestinationDef(path)
		if err != nil {
			return false
		}
		errs = ValidateDestinationDef(def)
	case "workspace":
		cfg, err := LoadWorkspaceConfig(path)
		if err != nil {
			return false
		}
		errs = ValidateWorkspaceConfig(cfg, path)
	}
	return len(errs) == 0
}

// jsonValue converts a decoded YAML value to the form the JSON Schema validator takes.
func jsonValue(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

type yamlBlock struct{ title, body string }

var fence = regexp.MustCompile("(?s)```yaml([^\n]*)\n(.*?)```")
var titleAttr = regexp.MustCompile(`title="([^"]+)"`)

func yamlBlocks(md string) []yamlBlock {
	var out []yamlBlock
	for _, m := range fence.FindAllStringSubmatch(md, -1) {
		b := yamlBlock{body: m[2]}
		if tm := titleAttr.FindStringSubmatch(m[1]); tm != nil {
			b.title = tm[1]
		}
		out = append(out, b)
	}
	return out
}

// TestPublishedSchemasMatch keeps the copies the docs site serves at
// https://event-spec.io/schemas/<kind>/v1 the same as the embedded schemas. Run with -update
// to write them.
func TestPublishedSchemasMatch(t *testing.T) {
	for _, kind := range SchemaKinds {
		want, _ := JSONSchema(kind)
		dir := filepath.Join("..", "docs", "static", "schemas", kind)
		// v1 is the URL an event spec's $schema names; v1.json is the same file for tools
		// that go by the extension.
		for _, name := range []string{"v1", "v1.json"} {
			path := filepath.Join(dir, name)
			if *updateSchemas {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, want, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s differs from spec/schemas/%s.v1.json; run go test ./spec -run TestPublishedSchemasMatch -update", path, kind)
			}
		}
	}
}

// TestSchemaKey covers the optional $schema key of sources, destinations and the workspace
// config: its own kind's URL is accepted, another's is reported, and a file that names one
// isn't taken for an event spec when it sits in the specs directory.
func TestSchemaKey(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	files := map[string]string{
		"event-spec.yaml":  "$schema: " + SchemaURL("workspace") + "\nversion: 1\nworkspace: shop\n",
		"web.yaml":         "$schema: " + SchemaURL("source") + "\nname: web\nlanguage: go\n",
		"amplitude.yaml":   "$schema: " + SchemaURL("destination") + "\nname: amplitude\nprovider: amplitude\nconfig:\n  api_key: ${AMPLITUDE_API_KEY}\n",
		"wrong-src.yaml":   "$schema: " + SchemaURL("event") + "\nname: wrong-src\nlanguage: go\n",
		"wrong-dest.yaml":  "$schema: " + SchemaURL("source") + "\nname: wrong-dest\nprovider: noop\n",
		"wrong-space.yaml": "$schema: https://example.com/x\nversion: 1\nworkspace: shop\n",
	}
	paths := map[string]string{}
	for name, body := range files {
		paths[name] = write(name, body)
	}

	defs, errs := WalkEventDefs(dir)
	var names []string
	for _, d := range defs {
		names = append(names, filepath.Base(d.SourcePath))
	}
	// Only another kind's schema keeps a file out: wrong-src names the event schema, and
	// wrong-space a URL that is no kind's, so both are read as event specs and reported.
	sort.Strings(names)
	if len(errs) != 0 || strings.Join(names, " ") != "wrong-space.yaml wrong-src.yaml" {
		t.Errorf("WalkEventDefs found %v, errors %v; want wrong-space.yaml and wrong-src.yaml", names, errs)
	}

	check := func(name string, wantErr bool) {
		t.Helper()
		var got []ValidationError
		switch {
		case strings.Contains(files[name], "provider:"):
			def, err := LoadDestinationDef(paths[name])
			if err != nil {
				t.Fatal(err)
			}
			got = ValidateDestinationDef(def)
		case strings.Contains(files[name], "language:"):
			def, err := LoadSourceDef(paths[name])
			if err != nil {
				t.Fatal(err)
			}
			got = ValidateSourceDef(def)
		default:
			cfg, err := LoadWorkspaceConfig(paths[name])
			if err != nil {
				t.Fatal(err)
			}
			got = ValidateWorkspaceConfig(cfg, paths[name])
		}
		if !wantErr && len(got) != 0 {
			t.Errorf("%s: %v", name, got)
		}
		if wantErr && (len(got) != 1 || got[0].Field != "$schema") {
			t.Errorf("%s: want one $schema error, got %v", name, got)
		}
	}
	check("event-spec.yaml", false)
	check("web.yaml", false)
	check("amplitude.yaml", false)
	check("wrong-src.yaml", true)
	check("wrong-dest.yaml", true)
	check("wrong-space.yaml", true)
}
