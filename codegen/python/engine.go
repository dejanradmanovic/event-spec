// Package python provides the Python codegen engine.
package python

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/template"
	"unicode"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.py.tmpl
var eventTmpl string

//go:embed templates/eventspec.py.tmpl
var eventSpecTmpl string

//go:embed templates/catalog.py.tmpl
var catalogTmpl string

//go:embed templates/call.py.tmpl
var callTmpl string

var samples = codegen.SampleLiterals{String: pyStr, True: "True", Object: "{}", Array: "[]"}

var funcMap = template.FuncMap{
	"sample":         samples.SampleLiteral,
	"pyStr":          pyStr,
	"literal":        literal,
	"eventImports":   eventImports,
	"stringList":     codegen.StringList,
	"exports":        exports,
	"allExports":     allExports,
	"anyDeprecated":  anyDeprecated,
	"enumProps":      enumProps,
	"catalogImports": catalogImports,
	"moduleImports":  moduleImports,
	"anySampling":    codegen.AnySampling,
	"upper":          strings.ToUpper,
	"float":          codegen.FormatFloat,
	"deref":          codegen.Deref,
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "python",
			Namer:      SnakeCaseNamer{},
			TypeMapper: PythonTypeMapper{},
			FileExt:    ".py",
		},
		&Engine{},
	)
}

// Engine generates a Python package from TemplateData: one module per event, named after
// the event in snake_case, and an __init__.py with the EventSpec class.
type Engine struct{}

// ExampleCall implements [codegen.Caller].
func (e *Engine) ExampleCall(ev codegen.EventTemplateData) (string, error) {
	return codegen.RenderCall(callTmpl, funcMap, ev)
}

// Generate writes one .py module per event plus __init__.py into outDir.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse python event template: %w", err)
	}
	for _, ev := range td.Events {
		if err := codegen.RenderFile(evtTmpl, ev, filepath.Join(outDir, ev.MethodName+".py")); err != nil {
			return fmt.Errorf("render python event %s: %w", ev.NameRaw, err)
		}
	}

	catTmpl, err := template.New("catalog").Funcs(funcMap).Parse(catalogTmpl)
	if err != nil {
		return fmt.Errorf("parse python catalog template: %w", err)
	}
	if err := codegen.RenderFile(catTmpl, td, filepath.Join(outDir, "catalog.py")); err != nil {
		return fmt.Errorf("render python catalog: %w", err)
	}

	specTmpl, err := template.New("eventspec").Funcs(funcMap).Parse(eventSpecTmpl)
	if err != nil {
		return fmt.Errorf("parse python eventspec template: %w", err)
	}
	return codegen.RenderFile(specTmpl, td, filepath.Join(outDir, "__init__.py"))
}

// pyStr renders s as a Python string literal: double-quoted, or single-quoted when s has a
// double quote and no single quote, which is the quoting ruff's formatter picks. Go's escapes
// (\n, \", \\, \xNN, \uNNNN, \UNNNNNNNN) are all valid in Python.
func pyStr(s string) string {
	q := strconv.Quote(s)
	if strings.Contains(s, `"`) && !strings.Contains(s, "'") {
		return "'" + strings.ReplaceAll(q[1:len(q)-1], `\"`, `"`) + "'"
	}
	return q
}

// literal renders enum values as the subscript of typing.Literal. More than one value goes
// one per line with a trailing comma, so the layout doesn't depend on how long they are.
func literal(values []string) string {
	if len(values) == 1 {
		return pyStr(values[0])
	}
	var b strings.Builder
	b.WriteString("\n")
	for _, v := range values {
		b.WriteString("    " + pyStr(v) + ",\n")
	}
	return b.String()
}

func enumProps(ev codegen.EventTemplateData) []codegen.PropTemplateData {
	var out []codegen.PropTemplateData
	for _, p := range append(append([]codegen.PropTemplateData{}, ev.RequiredProps...), ev.OptionalProps...) {
		if p.IsEnum {
			out = append(out, p)
		}
	}
	return out
}

// eventImports returns an event module's import block, with only the names it uses, in
// the order ruff's isort rules produce.
func eventImports(ev codegen.EventTemplateData) string {
	var lines []string
	if ev.IsDraft || ev.Scoped() {
		lines = append(lines, "from dataclasses import replace")
	}
	var typing []string
	if len(enumProps(ev)) > 0 {
		typing = append(typing, "Literal")
	}
	if len(ev.OptionalProps) > 0 {
		typing = append(typing, "NotRequired")
	}
	if ev.HasProps {
		typing = append(typing, "TypedDict")
	}
	if len(typing) > 0 {
		lines = append(lines, "from typing import "+strings.Join(typing, ", "))
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	runtime := []string{"Client"}
	if ev.Type == "track" {
		runtime = append(runtime, "Event")
	}
	if ev.IsDraft {
		runtime = append(runtime, "EventStatus")
	}
	if ev.PropertyPriority != "" {
		runtime = append(runtime, "PropertyPriority")
	}
	if len(ev.ProviderOverrides) > 0 {
		runtime = append(runtime, "ProviderOverride")
	}
	runtime = append(runtime, "TrackOptions")
	if ev.IsDeprecated {
		runtime = append(runtime, "deprecated")
	}
	lines = append(lines, "from event_spec import "+strings.Join(runtime, ", "))
	return strings.Join(lines, "\n")
}

// exports returns the public names of an event module: its types, then its function.
func exports(ev codegen.EventTemplateData) []string {
	var types []string
	for _, p := range enumProps(ev) {
		types = append(types, p.EnumTypeName)
	}
	if ev.HasProps {
		types = append(types, ev.ParamsTypeName)
	}
	sort.Strings(types)
	return append(types, ev.MethodName)
}

// allExports returns __all__ for the package: EventSpec and every event module's names,
// with type names before function names, as ruff's RUF022 sorts them.
func allExports(td codegen.TemplateData) []string {
	types := []string{"EventSpec"}
	if len(td.Destinations) > 0 {
		types = append(types, "Destination", "Destinations")
	}
	var funcs []string
	for _, ev := range td.Events {
		for _, name := range exports(ev) {
			if unicode.IsUpper(rune(name[0])) {
				types = append(types, name)
			} else {
				funcs = append(funcs, name)
			}
		}
	}
	funcs = append(funcs, "sampling_lookup", "schema_lookup")
	sort.Strings(types)
	sort.Strings(funcs)
	// RUF022 puts SCREAMING_CASE names first.
	return append(append([]string{"EVENT_SCHEMAS", "SAMPLING_POLICIES"}, types...), funcs...)
}

// moduleImport is one relative import in __init__.py.
type moduleImport struct {
	Module     string
	Names      []string
	Deprecated bool
}

// moduleImports returns __init__.py's relative imports: each event module and the
// catalog, sorted by module name as ruff's isort rules sort them.
func moduleImports(td codegen.TemplateData) []moduleImport {
	out := []moduleImport{{
		Module: "catalog",
		Names:  []string{"EVENT_SCHEMAS", "SAMPLING_POLICIES", "sampling_lookup", "schema_lookup"},
	}}
	for _, ev := range td.Events {
		out = append(out, moduleImport{Module: ev.MethodName, Names: exports(ev), Deprecated: ev.IsDeprecated})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Module < out[j].Module })
	return out
}

func anyDeprecated(events []codegen.EventTemplateData) bool {
	for _, ev := range events {
		if ev.IsDeprecated {
			return true
		}
	}
	return false
}

// catalogImports returns catalog.py's import from event_spec, with only the names it
// uses, sorted as ruff's isort rules sort them. It is split one name per line with a
// trailing comma, which ruff keeps however short the line.
func catalogImports(td codegen.TemplateData) string {
	names := []string{"EventSchema", "SamplingPolicy"}
	events := td.CatalogEvents()
	if len(events) > 0 {
		names = append(names, "EventStatus", "ValidationMode")
	}
	for _, ev := range events {
		if len(ev.AllProps()) > 0 {
			names = append(names, "PropertySchema", "PropertyType")
			break
		}
	}
	if codegen.AnySampling(events) {
		names = append(names, "SamplingStrategy")
	}
	sort.Strings(names)
	return "from event_spec import (\n    " + strings.Join(names, ",\n    ") + ",\n)"
}
