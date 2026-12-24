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

var funcMap = template.FuncMap{
	"pyStr":         pyStr,
	"literal":       literal,
	"eventImports":  eventImports,
	"exports":       exports,
	"allExports":    allExports,
	"anyDeprecated": anyDeprecated,
	"enumProps":     enumProps,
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
	if ev.IsDraft {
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
func allExports(events []codegen.EventTemplateData) []string {
	types := []string{"EventSpec"}
	var funcs []string
	for _, ev := range events {
		for _, name := range exports(ev) {
			if unicode.IsUpper(rune(name[0])) {
				types = append(types, name)
			} else {
				funcs = append(funcs, name)
			}
		}
	}
	sort.Strings(types)
	sort.Strings(funcs)
	return append(types, funcs...)
}

func anyDeprecated(events []codegen.EventTemplateData) bool {
	for _, ev := range events {
		if ev.IsDeprecated {
			return true
		}
	}
	return false
}
