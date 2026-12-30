package main

import (
	"errors"
	"os"

	"github.com/spf13/cobra"
)

// version is set at build time via -ldflags="-X main.version=<ver>".
var version = "dev"

func main() {
	if err := newRootCmd().Execute(); err != nil {
		var ee *exitCodeError
		if errors.As(err, &ee) {
			os.Exit(ee.code)
		}
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:          "event-spec",
		Short:        "Provider-agnostic analytics codegen and governance CLI",
		SilenceUsage: true,
		Version:      version,
	}
	root.AddCommand(newPullCmd())
	root.AddCommand(newGenerateCmd())
	root.AddCommand(newValidateCmd())
	root.AddCommand(newDiffCmd())
	root.AddCommand(newInitCmd())
	root.AddCommand(newNewCmd())
	root.AddCommand(newServeCmd())
	root.AddCommand(newAuditCmd())
	root.AddCommand(newDocsCmd())
	root.AddCommand(newPublishCmd())
	root.AddCommand(newAdminCmd())
	root.AddCommand(newLSPCmd(), newMCPCmd())
	return root
}
