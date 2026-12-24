package golang

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/dejanradmanovic/event-spec/codegen"
)

//go:embed templates/event.go.tmpl
var eventTmpl string

//go:embed templates/eventspec.go.tmpl
var eventSpecTmpl string

//go:embed templates/catalog.go.tmpl
var catalogTmpl string

var funcMap = template.FuncMap{
	"toPascal":   codegen.ToPascalCase,
	"joinQuoted": codegen.JoinQuoted,
	"goStrings":  goStrings,
	"anyBounds":  anyBounds,
}

// goStrings renders ss as the elements of a Go string slice literal.
func goStrings(ss []string) string {
	quoted := make([]string, len(ss))
	for i, s := range ss {
		quoted[i] = strconv.Quote(s)
	}
	return strings.Join(quoted, ", ")
}

// anyBounds reports whether any property of events has a minimum or maximum.
func anyBounds(events []codegen.EventTemplateData) bool {
	for _, ev := range events {
		for _, p := range ev.AllProps() {
			if p.Minimum != nil || p.Maximum != nil {
				return true
			}
		}
	}
	return false
}

func init() {
	codegen.Register(
		codegen.LangConfig{
			ID:         "go",
			Namer:      GoNamer{},
			TypeMapper: GoTypeMapper{},
			FileExt:    ".go",
		},
		&Engine{},
	)
}

// Engine generates Go source files from TemplateData.
type Engine struct{}

// Generate writes one .go file per event plus eventspec.go into outDir, and catalog.go when
// the source sets client_validation.
func (e *Engine) Generate(td codegen.TemplateData, outDir string) error {
	evtTmpl, err := template.New("event").Funcs(funcMap).Parse(eventTmpl)
	if err != nil {
		return fmt.Errorf("parse go event template: %w", err)
	}

	for _, ev := range td.Events {
		if err := codegen.RenderGoFile(evtTmpl, ev, filepath.Join(outDir, ev.NameRaw+".go")); err != nil {
			return fmt.Errorf("render go event %s: %w", ev.NameRaw, err)
		}
	}

	specTmpl, err := template.New("eventspec").Funcs(funcMap).Parse(eventSpecTmpl)
	if err != nil {
		return fmt.Errorf("parse go eventspec template: %w", err)
	}
	if err := codegen.RenderGoFile(specTmpl, td, filepath.Join(outDir, "eventspec.go")); err != nil {
		return err
	}

	// Go's hooks can read specs from a registry, so the catalog is generated only for
	// client validation, which needs the specs in the generated code.
	if !td.ClientValidation {
		return nil
	}
	catTmpl, err := template.New("catalog").Funcs(funcMap).Parse(catalogTmpl)
	if err != nil {
		return fmt.Errorf("parse go catalog template: %w", err)
	}
	return codegen.RenderGoFile(catTmpl, td, filepath.Join(outDir, "catalog.go"))
}
