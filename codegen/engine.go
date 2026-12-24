// Package codegen transforms event specs into typed language wrappers using text/template.
package codegen

import (
	"fmt"
	"os"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Engine renders TemplateData into language-specific source files.
type Engine interface {
	Generate(td TemplateData, outDir string) error
}

// Run resolves the engine for lang, builds template data, and generates output files into outDir.
// workspace, source, and pkg are metadata embedded in generated file headers and import paths.
// destinations are the source's destinations: the generated code declares their names and a
// way to register one provider per destination.
func Run(events []*spec.EventDef, lang, outDir, workspace, source, pkg string, destinations []string) error {
	entry, ok := registry[lang]
	if !ok {
		return fmt.Errorf("unsupported language: %q", lang)
	}
	dests, err := buildDestinations(destinations, entry.config.Namer)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	td := buildTemplateData(events, entry.config, workspace, source, pkg)
	td.Destinations = dests
	if err := scopeToSource(td.Events, destinations); err != nil {
		return err
	}
	return entry.engine.Generate(td, outDir)
}
