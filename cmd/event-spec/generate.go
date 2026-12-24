package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dejanradmanovic/event-spec/codegen"
	_ "github.com/dejanradmanovic/event-spec/codegen/golang"
	_ "github.com/dejanradmanovic/event-spec/codegen/kotlin"
	_ "github.com/dejanradmanovic/event-spec/codegen/python"
	_ "github.com/dejanradmanovic/event-spec/codegen/swift"
	_ "github.com/dejanradmanovic/event-spec/codegen/typescript"
	"github.com/dejanradmanovic/event-spec/registry/local"
	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newGenerateCmd() *cobra.Command {
	var (
		lang string
		out  string
	)

	cmd := &cobra.Command{
		Use:   "generate [source...]",
		Short: "Generate typed event wrappers from spec files",
		Long: `Generate typed event wrappers from spec files.

With no arguments, every source in the workspace is generated, each with its own
language, events, version pinning and output path. Name one or more sources to
generate only those. With --lang and no source, every spec is generated for that
language into --out (default ./generated).`,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, cfgErr := spec.LoadWorkspaceConfig("event-spec.yaml")
			langSet, outSet := cmd.Flags().Changed("lang"), cmd.Flags().Changed("out")

			// Which sources to generate: the named ones, or with neither a name nor
			// --lang, every source in the workspace.
			names := args
			if len(names) == 0 && !langSet {
				if cfgErr != nil {
					return fmt.Errorf("no event-spec.yaml found: name a source or pass --lang")
				}
				if outSet {
					return fmt.Errorf("--out needs a source or --lang: each source has its own output path")
				}
				var err error
				names, err = sourceNames(sourcesDirOf(cfg))
				if err != nil {
					return err
				}
				if len(names) == 0 {
					return fmt.Errorf("no sources in %s: name a source or pass --lang", sourcesDirOf(cfg))
				}
			}
			if len(names) > 0 && cfgErr != nil {
				return fmt.Errorf("read event-spec.yaml: %w", cfgErr)
			}
			if len(names) > 1 && outSet {
				return fmt.Errorf("--out takes one source: each source has its own output path")
			}

			// Open the registry for the configured mode (local / git / server).
			// Fall back to a local registry on ./specs when no workspace config exists.
			var workspace string
			var allDefs []*spec.EventDef
			if cfgErr == nil {
				workspace = cfg.Workspace
				reg, err := openRegistry(cfg)
				if err != nil {
					return err
				}
				if allDefs, err = listAllEvents(context.Background(), reg); err != nil {
					return fmt.Errorf("list events: %w", err)
				}
			} else {
				reg, err := local.New(local.Config{SpecsDir: "./specs"})
				if err != nil {
					return fmt.Errorf("open registry: %w", err)
				}
				if allDefs, err = listAllEvents(context.Background(), reg); err != nil {
					return fmt.Errorf("list events: %w", err)
				}
			}

			if len(names) == 0 {
				if out == "" {
					out = "./generated"
				}
				n, err := generateDefs(cmd, allDefs, nil, lang, out, workspace, "", "")
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "generated %d event(s) to %s\n", n, out)
				return nil
			}

			// Generate each source, keep going past a failure, and report every one.
			var failed []string
			for _, name := range names {
				srcLang, srcOut, n, err := generateSource(cmd, cfg, allDefs, workspace, name, lang, out, langSet, outSet)
				if err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s: %v\n", name, err)
					failed = append(failed, name)
					continue
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s: generated %d event(s) to %s (%s)\n", name, n, srcOut, srcLang)
			}
			if len(failed) > 0 {
				return fmt.Errorf("%d of %d source(s) failed to generate: %s", len(failed), len(names), strings.Join(failed, ", "))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&lang, "lang", "", "target language: go, typescript, kotlin, swift, python (overrides source config)")
	cmd.Flags().StringVar(&out, "out", "", "output directory for generated files (overrides source config; one source only)")

	return cmd
}

func sourcesDirOf(cfg *spec.WorkspaceConfig) string {
	if cfg.SourcesDir != "" {
		return cfg.SourcesDir
	}
	return "./sources"
}

// sourceNames returns the names of the source files in dir, the names generate
// takes: <name>.yaml directly in dir, sorted. A missing dir has no sources.
func sourceNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read sources: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
			names = append(names, strings.TrimSuffix(e.Name(), ".yaml"))
		}
	}
	sort.Strings(names)
	return names, nil
}

// generateSource generates one source, with --lang and --out overriding its config
// when set. It returns the language and output path used and the event count.
func generateSource(cmd *cobra.Command, cfg *spec.WorkspaceConfig, allDefs []*spec.EventDef, workspace, name, lang, out string, langSet, outSet bool) (usedLang, usedOut string, count int, err error) {
	src, err := spec.LoadSourceDef(filepath.Join(sourcesDirOf(cfg), name+".yaml"))
	if err != nil {
		return "", "", 0, fmt.Errorf("load source %q: %w", name, err)
	}
	if !langSet {
		lang = src.Language
	}
	if !outSet {
		out = src.Output.Path
	}
	if lang == "" {
		return "", "", 0, fmt.Errorf("source %q has no language; set language or pass --lang", name)
	}
	if out == "" {
		out = "./generated"
	}
	n, err := generateDefs(cmd, allDefs, src, lang, out, workspace, name, src.Output.Package)
	return lang, out, n, err
}

// generateDefs filters allDefs by the source's event patterns and version pins (with
// no source, it still picks one version per event) and generates them.
func generateDefs(cmd *cobra.Command, allDefs []*spec.EventDef, src *spec.SourceDef, lang, out, workspace, sourceName, pkg string) (int, error) {
	defs := applySourceConfig(allDefs, src)
	for _, w := range deletedPins(allDefs, src) {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
	}
	if len(defs) == 0 {
		return 0, fmt.Errorf("no event specs found")
	}
	clientValidation := src != nil && src.ClientValidation
	if err := codegen.Run(defs, lang, out, workspace, sourceName, pkg, codegen.WithClientValidation(clientValidation)); err != nil {
		return 0, err
	}
	return len(defs), nil
}
