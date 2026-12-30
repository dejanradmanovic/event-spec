package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/dejanradmanovic/event-spec/codegen/audit"
	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newAuditCmd() *cobra.Command {
	var (
		scanPath    string
		strict      bool
		coverageMin float64
		reportFmt   string
		upload      bool
		branch      string
		// sentinels to detect whether a flag was explicitly set on the CLI
		pathSet        bool
		coverageMinSet bool
		reportFmtSet   bool
	)

	cmd := &cobra.Command{
		Use:   "audit [source]",
		Short: "Scan a codebase and report event usage against the spec registry",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if upload && len(args) == 0 {
				return errors.New("--upload needs a source: event-spec audit <source> --upload")
			}
			if branch != "" && !upload {
				return errors.New("--branch goes with --upload")
			}

			// Load workspace config (optional).
			cfg, cfgErr := spec.LoadWorkspaceConfig("event-spec.yaml")

			// Resolve all event defs and source language from the registry.
			var sourceName, language string
			var defs []*spec.EventDef
			var src *spec.SourceDef

			switch {
			case len(args) > 0:
				if cfgErr != nil {
					return fmt.Errorf("read event-spec.yaml: %w", cfgErr)
				}
				if upload && cfg.Registry.Mode != spec.RegistryModeServer {
					return errors.New("--upload requires registry.mode: server in event-spec.yaml")
				}
				sourceName = args[0]
				var err error
				src, err = sourceToAudit(cfg, sourceName)
				if err != nil {
					return err
				}
				language = src.Language

				reg, err := openRegistry(cfg)
				if err != nil {
					return err
				}
				allDefs, err := listAllEvents(context.Background(), reg)
				if err != nil {
					return fmt.Errorf("list events: %w", err)
				}
				defs = applySourceConfig(allDefs, src)
				for _, w := range deletedPins(allDefs, src) {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w)
				}
			case cfgErr == nil && cfg.Registry.Mode == spec.RegistryModeServer:
				client, err := serverClient(cfg)
				if err != nil {
					return err
				}
				allDefs, err := listAllEvents(context.Background(), client)
				if err != nil {
					return fmt.Errorf("list events: %w", err)
				}
				defs = selectVersions(allDefs, nil)

				// The language of the first source here, or else on the server.
				if srcDefs, _ := spec.WalkSourceDefs(sourcesDirOf(cfg)); len(srcDefs) > 0 {
					language = srcDefs[0].Language
				} else {
					published, err := client.Sources(context.Background())
					if err != nil {
						return fmt.Errorf("list sources: %w", err)
					}
					if len(published) > 0 {
						language = published[0].Language
					}
				}
				if language == "" {
					language = "go"
				}
			default:
				// No source arg: use local specs and attempt to infer language.
				var specsDir string
				if cfgErr == nil {
					var err error
					specsDir, err = resolveSpecsPath(cfg)
					if err != nil {
						return err
					}
				} else {
					specsDir = "./specs"
				}

				var walkErrs []error
				defs, walkErrs = spec.WalkEventDefs(specsDir)
				for _, e := range walkErrs {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: %v\n", e)
				}
				defs = selectVersions(defs, nil)

				// Infer language from the first source def found.
				sourcesDir := "./sources"
				if cfgErr == nil && cfg.SourcesDir != "" {
					sourcesDir = cfg.SourcesDir
				}
				if srcDefs, _ := spec.WalkSourceDefs(sourcesDir); len(srcDefs) > 0 {
					language = srcDefs[0].Language
				}
				if language == "" {
					language = "go" // default when not determinable
				}
			}

			// Settings: a flag, then the source's audit block, then the workspace file's,
			// then the built-in default.
			var layers []spec.AuditConfig
			if src != nil {
				layers = append(layers, src.Audit)
			}
			if cfgErr == nil {
				layers = append(layers, cfg.Audit)
			}
			for _, l := range layers {
				if !pathSet && scanPath == "" {
					scanPath = l.Path
				}
				if !coverageMinSet && coverageMin == 0 {
					coverageMin = l.CoverageMin
				}
				if !reportFmtSet && reportFmt == "" {
					reportFmt = l.Report
				}
			}
			if scanPath == "" {
				scanPath = "."
			}
			if reportFmt == "" {
				reportFmt = "text"
			}
			switch reportFmt {
			case "json", "text", "html":
			default:
				return fmt.Errorf("--report must be one of: json, text, html")
			}

			if len(defs) == 0 {
				return fmt.Errorf("no event specs found")
			}

			// Scan the codebase.
			scanner, err := audit.NewScanner(language)
			if err != nil {
				return err
			}
			result, err := scanner.ScanDir(scanPath)
			if err != nil {
				return fmt.Errorf("scan %s: %w", scanPath, err)
			}

			// Build the coverage report.
			if sourceName == "" {
				sourceName = scanPath
			}
			report := audit.BuildReport(sourceName, language, defs, result)

			// Render the report.
			out := cmd.OutOrStdout()
			switch reportFmt {
			case "json":
				if err := report.WriteJSON(out); err != nil {
					return fmt.Errorf("write report: %w", err)
				}
			case "html":
				report.WriteHTML(out)
			default:
				report.WriteText(out)
			}

			// Before the checks, so that a report that fails them is on the server as well.
			var uploadErr error
			if upload {
				var done string
				if done, uploadErr = uploadAudit(context.Background(), cfg, report, scanPath, branch); uploadErr == nil {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), done)
				}
			}

			// Enforcement checks.
			var violations []string

			if coverageMin > 0 && report.CoveragePct < coverageMin {
				violations = append(violations, fmt.Sprintf(
					"coverage %.1f%% is below the required minimum of %.1f%%",
					report.CoveragePct, coverageMin,
				))
			}

			if strict {
				for _, u := range report.Unused {
					if u.Required {
						declared := u.SpecFile
						if declared == "" { // It is on a server.
							declared = "version " + u.Version
						}
						violations = append(violations, fmt.Sprintf(
							"required event %q is unused (spec: %s)", u.EventKey, declared,
						))
					}
				}
			}

			if len(violations) > 0 {
				for _, v := range violations {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: %s\n", v)
				}
				if uploadErr != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: the report was not uploaded: %v\n", uploadErr)
				}
				return &exitCodeError{code: 1, err: fmt.Errorf("%d audit violation(s)", len(violations))}
			}
			if uploadErr != nil {
				return &exitCodeError{code: 2, err: fmt.Errorf("the audit passed, but its report was not uploaded: %w", uploadErr)}
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&scanPath, "path", "", "path to scan (default: the source's audit.path, then event-spec.yaml's, or the current directory)")
	cmd.Flags().BoolVar(&strict, "strict", false, "fail if any required events are unused")
	cmd.Flags().Float64Var(&coverageMin, "coverage-min", 0, "minimum coverage % required (default: the source's audit.coverage_min, then event-spec.yaml's, or 0)")
	cmd.Flags().StringVar(&reportFmt, "report", "", "output format: json | text | html (default: the source's audit.report, then event-spec.yaml's, or text)")

	cmd.Flags().BoolVar(&upload, "upload", false, "send the report to the server in event-spec.yaml, which keeps the latest one of each source (needs a source and a publisher key)")
	cmd.Flags().StringVar(&branch, "branch", "", "with --upload, the branch of the code (default: the one checked out, or the CI job's)")

	// Track which flags were explicitly provided on the command line.
	cmd.PreRun = func(cmd *cobra.Command, args []string) {
		pathSet = cmd.Flags().Changed("path")
		coverageMinSet = cmd.Flags().Changed("coverage-min")
		reportFmtSet = cmd.Flags().Changed("report")
	}

	return cmd
}

// sourceToAudit loads a source from its file. With a server registry, one without a file here can
// also be on the server.
func sourceToAudit(cfg *spec.WorkspaceConfig, name string) (*spec.SourceDef, error) {
	src, err := spec.LoadSourceDef(filepath.Join(sourcesDirOf(cfg), name+".yaml"))
	if err == nil {
		return src, nil
	}
	if cfg.Registry.Mode != spec.RegistryModeServer || !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("load source %q: %w", name, err)
	}
	client, err := serverClient(cfg)
	if err != nil {
		return nil, err
	}
	published, err := client.Sources(context.Background())
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	for i := range published {
		if published[i].Name == name {
			return &published[i], nil
		}
	}
	return nil, fmt.Errorf("source %q is neither in %s nor on the server at %s", name, sourcesDirOf(cfg), cfg.Registry.URL)
}
