package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/dejanradmanovic/event-spec/internal/lsp"
	"github.com/dejanradmanovic/event-spec/spec"
)

func newLSPCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lsp",
		Short: "Run the language server, for editors, over stdin and stdout",
		Long: `Run the event-spec language server over stdin and stdout. An editor starts it and
talks to it in the Language Server Protocol: it reports what event-spec validate reports as you
type, completes keys and values, shows each field's description on hover, and runs validate and
generate as the event-spec.validate and event-spec.generate commands. Its scaffolding commands
create a workspace, an event, a source, a destination or an event's next version. For a
sidebar, it lists the workspace's events, sources and destinations from whichever registry it
uses, and pulls a git registry or publishes to a server one.

It works on the workspace that holds the folder the editor opened.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return lsp.Serve(cmd.InOrStdin(), cmd.OutOrStdout(), lsp.Config{
				Version:   version,
				Open:      openLSPWorkspace,
				Workspace: lspWorkspace,
				Registry:  publishedSpecs.of,
				Generate:  lspGenerate,
				Scaffold:  lspScaffold,
				Catalog:   lspCatalog,
				Index:     lspIndex,
				Document:  lspDocument,
				Pull:      lspPull,
				Publish:   lspPublish,
				Published: lspPublished,
			})
		},
	}
	// Clients that start a server over stdio often pass --stdio; it is the only transport.
	cmd.Flags().Bool("stdio", true, "talk over stdin and stdout (the default, and the only transport)")
	return cmd
}

// openLSPWorkspace changes to the workspace that holds root, or to root when none does, so
// that the paths in event-spec.yaml resolve as they do for the other commands.
func openLSPWorkspace(root string) error {
	dir := findWorkspaceDir(root)
	if dir == "" {
		dir = root
	}
	return os.Chdir(dir)
}

// lspWorkspace is what event-spec validate checks in the current workspace, with absolute
// paths, reading event-spec.yaml from overlay when the editor has it open.
func lspWorkspace(overlay spec.Overlay) (spec.WorkspaceOptions, error) {
	dir, err := os.Getwd()
	if err != nil {
		return spec.WorkspaceOptions{}, err
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(dir, p)
	}
	opts := spec.WorkspaceOptions{
		SpecsDir:        abs("specs"),
		SourcesDir:      abs("sources"),
		DestinationsDir: abs("destinations"),
	}
	cfgPath := filepath.Join(dir, "event-spec.yaml")
	cfg, err := overlay.LoadWorkspaceConfig(cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		return opts, nil
	}
	if err != nil {
		return opts, err
	}
	if cfg.SourcesDir != "" {
		opts.SourcesDir = abs(cfg.SourcesDir)
	}
	if cfg.DestinationsDir != "" {
		opts.DestinationsDir = abs(cfg.DestinationsDir)
	}
	opts.Config, opts.ConfigPath = cfg, cfgPath
	if cfg.Registry.Mode == spec.RegistryModeServer {
		// What the server has is read when the workspace is checked.
		if opts.SpecsDir = unpublishedSpecsDir(cfg); opts.SpecsDir != "" {
			opts.SpecsDir = abs(opts.SpecsDir)
		}
		return opts, nil
	}
	specsDir, err := resolveSpecsPath(cfg)
	if err != nil {
		// A git cache not pulled yet: check the rest.
		opts.SpecsDir, opts.Incomplete = "", true
		return opts, err
	}
	opts.SpecsDir = abs(specsDir)
	return opts, nil
}

// lspGenerate runs event-spec generate for sources, or every source, and returns its output.
func lspGenerate(sources []string) (string, error) {
	return runSubcommand(newGenerateCmd(), sources)
}

// runSubcommand runs cmd with args and returns what it printed.
func runSubcommand(cmd *cobra.Command, args []string) (string, error) {
	var out bytes.Buffer
	// A nil slice would make cobra read the process's own arguments.
	cmd.SetArgs(append([]string{}, args...))
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err := cmd.Execute()
	return out.String(), err
}

// lspScaffold runs one of the language server's scaffolding commands in the workspace the
// server runs in, and returns the path of the file it wrote. An event goes into the specs dir
// in every registry mode; the editor publishes it to a server registry.
func lspScaffold(command string, args map[string]string) (string, error) {
	wsDir, cfg, err := scaffoldWorkspaceAt("")
	if err != nil {
		return "", err
	}
	switch command {
	case lsp.CommandInit:
		name := args["name"]
		if name == "" {
			name = filepath.Base(wsDir)
		}
		return scaffoldInit(wsDir, name, spec.WorkspaceScaffoldOpts{
			Mode: args["registry"], Remote: args["remote"], URL: args["url"],
		})
	case lsp.CommandNewEvent:
		namespace, name, err := splitNSName(args["event"])
		if err != nil {
			return "", err
		}
		return scaffoldEvent(wsDir, cfg, namespace, name, spec.ScaffoldOpts{
			Type:        spec.EventType(args["type"]),
			Status:      spec.EventStatus(args["status"]),
			Owner:       args["owner"],
			Description: args["description"],
			DisplayName: args["display_name"],
		})
	case lsp.CommandNewSource:
		return scaffoldSource(wsDir, cfg, args["name"], args["language"])
	case lsp.CommandNewDestination:
		return scaffoldDestination(wsDir, cfg, args["name"], args["provider"])
	case lsp.CommandNewVersion:
		event := args["event"]
		if event == "" && args["file"] != "" {
			if event, err = eventOfFile(wsDir, cfg, args["file"]); err != nil {
				return "", err
			}
		}
		return scaffoldVersion(wsDir, cfg, event, spec.VersionBump(args["bump"]), spec.EventStatus(args["status"]))
	}
	return "", fmt.Errorf("unknown command %s", command)
}
