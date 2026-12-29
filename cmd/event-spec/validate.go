package main

import (
	"encoding/json"
	"fmt"

	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newValidateCmd() *cobra.Command {
	var (
		strict    bool
		format    string
		formatSet bool
		strictSet bool
	)

	cmd := &cobra.Command{
		Use:   "validate [spec-dir]",
		Short: "Validate event specs, sources, destinations, and workspace config",
		Args:  cobra.MaximumNArgs(1),
		PreRun: func(cmd *cobra.Command, _ []string) {
			formatSet = cmd.Flags().Changed("format")
			strictSet = cmd.Flags().Changed("strict")
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, cfgErr := spec.LoadWorkspaceConfig("event-spec.yaml")

			// A flag wins, then the workspace config, then the built-in default. A format
			// the config gets wrong falls back to text, so the finding about it can be shown.
			if formatSet {
				if format != "text" && format != "json" {
					return fmt.Errorf("--format must be one of: text, json")
				}
			} else {
				format = "text"
				if cfgErr == nil && (cfg.Validate.Format == "text" || cfg.Validate.Format == "json") {
					format = cfg.Validate.Format
				}
			}
			if !strictSet && cfgErr == nil {
				strict = cfg.Validate.Strict
			}

			// Explicit spec-dir: only validate event specs (backward-compat).
			if len(args) > 0 {
				report := spec.ValidateWorkspace(spec.WorkspaceOptions{SpecsDir: args[0]})
				return renderValidation(cmd, report, format, strict, false)
			}

			// No explicit arg: validate the whole workspace.
			opts := spec.WorkspaceOptions{
				SpecsDir:        "./specs",
				SourcesDir:      "./sources",
				DestinationsDir: "./destinations",
			}
			if cfgErr == nil {
				var err error
				if cfg.Registry.Mode == spec.RegistryModeServer {
					opts.SpecsDir = unpublishedSpecsDir(cfg)
					opts.Published, err = readPublished(cmd.Context(), cfg)
				} else {
					opts.SpecsDir, err = resolveSpecsPath(cfg)
				}
				if err != nil {
					// A mistake in the config can be the reason, such as a remote that pull refuses.
					config := spec.ValidateWorkspace(spec.WorkspaceOptions{Config: cfg, ConfigPath: "event-spec.yaml"})
					if config.Count(spec.SeverityError) > 0 {
						return renderValidation(cmd, config, format, strict, true)
					}
					return err
				}
				if cfg.SourcesDir != "" {
					opts.SourcesDir = cfg.SourcesDir
				}
				if cfg.DestinationsDir != "" {
					opts.DestinationsDir = cfg.DestinationsDir
				}
				opts.Config, opts.ConfigPath = cfg, "event-spec.yaml"
			}
			if err := renderValidation(cmd, spec.ValidateWorkspace(opts), format, strict, true); err != nil {
				return err
			}
			if opts.Published != nil && format == "text" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "checked against %d published event version(s) at %s\n",
					len(opts.Published.Events), cfg.Registry.URL)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "fail on warnings (a source pins a deleted version, or a destination file is named differently from its destination)")
	cmd.Flags().StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

// validationResult is the JSON document --format json writes.
type validationResult struct {
	OK       bool           `json:"ok"`
	Errors   int            `json:"errors"`
	Warnings int            `json:"warnings"`
	Findings []spec.Finding `json:"findings"`
}

// renderValidation writes the report in format and returns the error that sets the exit
// code. Text writes each finding to stderr and a summary to stdout; JSON writes one
// document to stdout and nothing to stderr. With strict, warnings fail as errors do.
// workspace is whether sources and destinations were checked, for the summary.
func renderValidation(cmd *cobra.Command, report spec.Report, format string, strict, workspace bool) error {
	errorCount := report.Count(spec.SeverityError)
	warnCount := report.Count(spec.SeverityWarning)
	var failure error
	switch {
	case errorCount > 0:
		failure = fmt.Errorf("%d error(s)", errorCount)
	case strict && warnCount > 0:
		failure = fmt.Errorf("%d warning(s) (strict mode)", warnCount)
	}

	if format == "json" {
		findings := report.Findings
		if findings == nil {
			findings = []spec.Finding{}
		}
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		if err := enc.Encode(validationResult{
			OK: failure == nil, Errors: errorCount, Warnings: warnCount, Findings: findings,
		}); err != nil {
			return err
		}
		if failure != nil {
			// The document says what failed; stderr stays empty.
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			return failure
		}
		return nil
	}

	for _, f := range report.Findings {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", f.Severity, f)
	}
	if failure != nil {
		return failure
	}
	msg := fmt.Sprintf("validated %d event spec(s)", report.EventSpecs)
	if workspace {
		if report.Sources > 0 {
			msg += fmt.Sprintf(", %d source(s)", report.Sources)
		}
		if report.Destinations > 0 {
			msg += fmt.Sprintf(", %d destination(s)", report.Destinations)
		}
	}
	msg += ": ok"
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
	return nil
}
