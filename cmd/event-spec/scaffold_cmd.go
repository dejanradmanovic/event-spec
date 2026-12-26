package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var (
		mode   string
		remote string
		url    string
	)
	cmd := &cobra.Command{
		Use:   "init [workspace-name]",
		Short: "Create event-spec.yaml and the workspace's folders",
		Long: `Create event-spec.yaml in the current directory, with the specs, sources and destinations
folders it names. The workspace name defaults to the directory's name.

  event-spec init
  event-spec init shop --registry git --remote git@github.com:acme/tracking-plan.git
  event-spec init shop --registry server --url https://registry.example.com`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := os.Getwd()
			if err != nil {
				return err
			}
			name := filepath.Base(dir)
			if len(args) == 1 {
				name = args[0]
			}
			path, err := scaffoldInit(dir, name, spec.WorkspaceScaffoldOpts{Mode: mode, Remote: remote, URL: url})
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Created %s\n", relPathFrom(dir, path))
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Next: add a source with  event-spec new source <name> --language <language>")
			return nil
		},
	}
	cmd.Flags().StringVar(&mode, "registry", "local", "registry mode: local | git | server")
	cmd.Flags().StringVar(&remote, "remote", "", "git registry: the tracking plan repository's clone URL")
	cmd.Flags().StringVar(&url, "url", "", "server registry: the registry server's URL")
	return cmd
}

func newNewSourceCmd() *cobra.Command {
	var language, workspace string
	cmd := &cobra.Command{
		Use:   "source [name]",
		Short: "Scaffold a source file",
		Long: `Scaffold sources/<name>.yaml, a source that generates code in --language for every event.
Without a name, it asks for the name and the language.

  event-spec new source web-app --language typescript`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := askScaffold(cmd, args, "language", &language, "Source name: ",
				"Language ["+strings.Join(spec.SourceLanguages, "|")+"]: ")
			if err != nil {
				return err
			}
			wsDir, cfg, err := scaffoldWorkspaceAt(workspace)
			if err != nil {
				return err
			}
			path, err := scaffoldSource(wsDir, cfg, name, language)
			if err != nil {
				return err
			}
			return printCreated(cmd, wsDir, path)
		},
	}
	cmd.Flags().StringVar(&language, "language", "", "language to generate: "+strings.Join(spec.SourceLanguages, " | "))
	cmd.Flags().StringVar(&workspace, "workspace", "", "explicit path to workspace root containing event-spec.yaml")
	return cmd
}

func newNewDestinationCmd() *cobra.Command {
	var provider, workspace string
	cmd := &cobra.Command{
		Use:   "destination [name]",
		Short: "Scaffold a destination file",
		Long: `Scaffold destinations/<name>.yaml for --provider, with the config keys it needs as ${VAR}
references, so no secret is written to the file. Without a name, it asks for the name and the
provider.

  event-spec new destination amplitude-prod --provider amplitude`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := askScaffold(cmd, args, "provider", &provider, "Destination name: ",
				"Provider ["+strings.Join(spec.DestinationProviders, "|")+"]: ")
			if err != nil {
				return err
			}
			wsDir, cfg, err := scaffoldWorkspaceAt(workspace)
			if err != nil {
				return err
			}
			path, err := scaffoldDestination(wsDir, cfg, name, provider)
			if err != nil {
				return err
			}
			return printCreated(cmd, wsDir, path)
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "provider: "+strings.Join(spec.DestinationProviders, " | "))
	cmd.Flags().StringVar(&workspace, "workspace", "", "explicit path to workspace root containing event-spec.yaml")
	return cmd
}

func newNewVersionCmd() *cobra.Command {
	var (
		major, minor, patch bool
		workspace, status   string
	)
	cmd := &cobra.Command{
		Use:   "version <namespace/event_name>",
		Short: "Scaffold the next version of an event spec",
		Long: `Copy the event's latest version file to the next version, as a draft with an empty
changelog. --minor is the default; pick the bump the change needs, which validate checks.
To deprecate or delete an event, make its next version with that status: a minor bump for
deprecated, a major one for deleted.

  event-spec new version ecommerce/checkout_started --major
  event-spec new version ecommerce/checkout_started --major --status deleted`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bump := spec.BumpMinor
			switch {
			case major && !minor && !patch:
				bump = spec.BumpMajor
			case patch && !major && !minor:
				bump = spec.BumpPatch
			case major || patch:
				return fmt.Errorf("pick one of --major, --minor and --patch")
			}
			wsDir, cfg, err := scaffoldWorkspaceAt(workspace)
			if err != nil {
				return err
			}
			path, err := scaffoldVersion(wsDir, cfg, args[0], bump, spec.EventStatus(status))
			if err != nil {
				return err
			}
			return printCreated(cmd, wsDir, path)
		},
	}
	cmd.Flags().BoolVar(&major, "major", false, "a breaking change")
	cmd.Flags().BoolVar(&minor, "minor", false, "a change that breaks no caller (the default)")
	cmd.Flags().BoolVar(&patch, "patch", false, "a change only to descriptions or metadata")
	cmd.Flags().StringVar(&status, "status", "draft", "the new version's status: draft | active | deprecated | deleted")
	cmd.Flags().StringVar(&workspace, "workspace", "", "explicit path to workspace root containing event-spec.yaml")
	return cmd
}

// askScaffold is the name a new source or destination takes, and its flag's value: from the
// argument and the flag, which it then needs, or, without an argument, asked for the name
// and, unless the flag is set, the value.
func askScaffold(cmd *cobra.Command, args []string, flag string, value *string, namePrompt, valuePrompt string) (string, error) {
	if len(args) == 1 {
		if *value == "" {
			return "", fmt.Errorf("required flag(s) %q not set", flag)
		}
		return args[0], nil
	}
	reader := bufio.NewReader(cmd.InOrStdin())
	name, err := promptLine(reader, namePrompt, cmd.OutOrStdout())
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", fmt.Errorf("a name is required")
	}
	if *value == "" {
		if *value, err = promptLine(reader, valuePrompt, cmd.OutOrStdout()); err != nil {
			return "", err
		}
		if *value == "" {
			return "", fmt.Errorf("a %s is required", flag)
		}
	}
	return name, nil
}

func printCreated(cmd *cobra.Command, wsDir, path string) error {
	rel := filepath.ToSlash(relPathFrom(wsDir, path))
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Created %s\n", rel)
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Next: edit it, then run  event-spec validate\n")
	return nil
}
