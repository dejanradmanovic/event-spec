package main

import (
	"fmt"
	"sort"

	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newValidateCmd() *cobra.Command {
	var strict bool

	cmd := &cobra.Command{
		Use:   "validate [spec-dir]",
		Short: "Validate event specs, sources, destinations, and workspace config",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// Explicit spec-dir: only validate event specs (backward-compat).
			if len(args) > 0 {
				return validateEventSpecs(cmd, args[0])
			}

			// No explicit arg: validate the whole workspace.
			cfg, cfgErr := spec.LoadWorkspaceConfig("event-spec.yaml")

			var specsDir, sourcesDir, destinationsDir string
			if cfgErr == nil {
				var err error
				specsDir, err = resolveSpecsPath(cfg)
				if err != nil {
					return err
				}
				sourcesDir = cfg.SourcesDir
				if sourcesDir == "" {
					sourcesDir = "./sources"
				}
				destinationsDir = cfg.DestinationsDir
				if destinationsDir == "" {
					destinationsDir = "./destinations"
				}
			} else {
				specsDir = "./specs"
				sourcesDir = "./sources"
				destinationsDir = "./destinations"
			}

			var errorCount, warnCount int
			report := func(format string, a ...any) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), format+"\n", a...)
			}

			// Validate workspace config when present.
			if cfgErr == nil {
				for _, verr := range spec.ValidateWorkspaceConfig(cfg, "event-spec.yaml") {
					report("error: %v", verr)
					errorCount++
				}
			}

			// Validate event specs.
			defs, walkErrs := spec.WalkEventDefs(specsDir)
			for _, err := range walkErrs {
				report("error: %v", err)
				errorCount++
			}
			for _, def := range defs {
				for _, verr := range spec.ValidateEventDef(def) {
					report("error: %v", verr)
					errorCount++
				}
			}

			// Validate sources.
			srcDefs, srcErrs := spec.WalkSourceDefs(sourcesDir)
			for _, err := range srcErrs {
				report("error: %v", err)
				errorCount++
			}
			for _, def := range srcDefs {
				for _, verr := range spec.ValidateSourceDef(def) {
					report("error: %v", verr)
					errorCount++
				}
			}
			pinErrs, pinWarns, pinNotes := checkPins(srcDefs, defs)
			for _, msg := range pinErrs {
				report("error: %s", msg)
				errorCount++
			}
			for _, msg := range pinNotes {
				report("note: %s", msg)
			}
			for _, msg := range pinWarns {
				report("warning: %s", msg)
				warnCount++
			}

			// Validate destinations.
			dstDefs, dstErrs := spec.WalkDestinationDefs(destinationsDir)
			for _, err := range dstErrs {
				report("error: %v", err)
				errorCount++
			}
			for _, def := range dstDefs {
				for _, verr := range spec.ValidateDestinationDef(def) {
					report("error: %v", verr)
					errorCount++
				}
			}

			// Check the destination names, and every reference to them.
			nameErrs, nameWarns := spec.CheckDestinationNames(dstDefs)
			refErrs := nameErrs
			names := spec.DestinationNameSet(dstDefs)
			for _, src := range srcDefs {
				refErrs = append(refErrs, spec.CheckSourceDestinations(src, names)...)
			}
			for _, def := range defs {
				refErrs = append(refErrs, spec.CheckEventDestinations(def, srcDefs, names)...)
			}
			for _, verr := range refErrs {
				report("error: %v", verr)
				errorCount++
			}
			for _, verr := range nameWarns {
				report("warning: %v", verr)
				warnCount++
			}

			if errorCount > 0 {
				return fmt.Errorf("%d error(s)", errorCount)
			}
			if strict && warnCount > 0 {
				return fmt.Errorf("%d warning(s) (strict mode)", warnCount)
			}

			msg := fmt.Sprintf("validated %d event spec(s)", len(defs))
			if len(srcDefs) > 0 {
				msg += fmt.Sprintf(", %d source(s)", len(srcDefs))
			}
			if len(dstDefs) > 0 {
				msg += fmt.Sprintf(", %d destination(s)", len(dstDefs))
			}
			msg += ": ok"
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "fail on warnings (a source pins a deleted version, or a destination file is named differently from its destination)")
	return cmd
}

// validateEventSpecs validates only the event spec YAML files in specsDir.
// Used when an explicit spec-dir argument is provided. Without sources there
// is nothing for --strict to check.
func validateEventSpecs(cmd *cobra.Command, specsDir string) error {
	defs, walkErrs := spec.WalkEventDefs(specsDir)

	var errorCount int
	for _, err := range walkErrs {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: %v\n", err)
		errorCount++
	}
	for _, def := range defs {
		for _, verr := range spec.ValidateEventDef(def) {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "error: %v\n", verr)
			errorCount++
		}
	}

	if errorCount > 0 {
		return fmt.Errorf("%d error(s)", errorCount)
	}

	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "validated %d event spec(s): ok\n", len(defs))
	return nil
}

// checkPins checks every source's version_pinning against the specs. Keeping
// deprecated and deleted versions in the plan is normal lifecycle, and so is a
// source staying on a deprecated version while it migrates: that gets a note
// naming the version to move to, and never fails. A pin to a deleted version is
// a warning, which --strict turns into a failure. A pin to a version no spec
// defines is an error, since generate would drop the event.
func checkPins(sources []*spec.SourceDef, defs []*spec.EventDef) (errs, warns, notes []string) {
	versions := map[string]map[string]*spec.EventDef{}
	for _, def := range defs {
		key := def.Namespace + "/" + def.Name
		if versions[key] == nil {
			versions[key] = map[string]*spec.EventDef{}
		}
		versions[key][def.Version] = def
	}

	for _, src := range sources {
		events := make([]string, 0, len(src.VersionPinning))
		for event := range src.VersionPinning {
			events = append(events, event)
		}
		sort.Strings(events)

		for _, event := range events {
			pinned := src.VersionPinning[event]
			def, ok := versions[event][pinned]
			switch {
			case !ok:
				errs = append(errs, fmt.Sprintf("%s: pins %s %s, which no spec defines", src.SourcePath, event, pinned))
			case def.Status == spec.StatusDeprecated || def.Status == spec.StatusDeleted:
				msg := fmt.Sprintf("%s: pins %s %s, which is %s", src.SourcePath, event, pinned, def.Status)
				if latest := latestActive(versions[event]); latest != "" {
					msg += "; the latest active version is " + latest
				}
				if def.Status == spec.StatusDeleted {
					warns = append(warns, msg)
				} else {
					notes = append(notes, msg)
				}
			}
		}
	}
	return errs, warns, notes
}

// latestActive returns the highest active version among an event's versions,
// or "" when none is active.
func latestActive(versions map[string]*spec.EventDef) string {
	var best string
	var bestVer spec.SchemaVer
	for v, def := range versions {
		if def.Status != spec.StatusActive {
			continue
		}
		sv, err := spec.ParseSchemaVer(v)
		if err != nil {
			continue
		}
		if best == "" || spec.CompareSchemaVer(sv, bestVer) > 0 {
			best, bestVer = v, sv
		}
	}
	return best
}
