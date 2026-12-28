// Package codegen transforms event specs into typed language wrappers using text/template.
package codegen

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	td := buildTemplateData(events, entry.config, workspace, source, pkg)
	td.Destinations = dests
	if err := checkGenerated(events, td.Events); err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	if err := scopeToSource(td.Events, destinations); err != nil {
		return err
	}
	return entry.engine.Generate(td, outDir)
}

// checkGenerated refuses events that would put more than names and text into the generated code,
// or a file outside its directory. The specs may not have been validated.
func checkGenerated(events []*spec.EventDef, data []EventTemplateData) error {
	for _, def := range events {
		if def.Status == spec.StatusDeleted {
			continue
		}
		if errs := spec.CheckGenerated(def); len(errs) > 0 {
			return fmt.Errorf("event %q: %s: %s", def.Name, errs[0].Field, errs[0].Message)
		}
	}
	for _, ev := range data {
		// Every engine names an event's file after one of these.
		for _, name := range []string{ev.NameRaw, ev.ClassName, ev.MethodName} {
			if !isFileName(name) {
				return fmt.Errorf("event %q: %q can't be a file name", ev.NameRaw, name)
			}
		}
	}
	return nil
}

// isFileName reports whether name stays in the directory it is joined to, on every system.
func isFileName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\:\x00") && filepath.Base(name) == name
}
