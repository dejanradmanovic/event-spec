package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	registryserver "github.com/dejanradmanovic/event-spec/registry/server"
	"github.com/dejanradmanovic/event-spec/spec"
	_ "github.com/lib/pq"
	"github.com/spf13/cobra"
	_ "modernc.org/sqlite"
)

func newServeCmd() *cobra.Command {
	var (
		port int
		dsn  string
	)

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the registry HTTP server",
		RunE: func(cmd *cobra.Command, args []string) error {
			if dsn == "" {
				return fmt.Errorf("--db is required: provide a PostgreSQL (postgres://...) or SQLite (file:./registry.db) DSN")
			}

			workspace := ""
			if cfg, err := spec.LoadWorkspaceConfig("event-spec.yaml"); err == nil {
				workspace = cfg.Workspace
			}

			srv, err := registryserver.NewFromDSN(dsn, registryserver.Config{Port: port})
			if err != nil {
				if _, ok := errors.AsType[*url.Error](err); ok {
					// The error quotes the address, which has the password.
					return errors.New("--db is not a valid address: special characters in the user name or password must be percent-encoded")
				}
				return fmt.Errorf("init registry server: %w", err)
			}

			if workspace != "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "workspace: %s\n", workspace)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Listening on :%d (db: %s)\n", port, describeDB(dsn))

			httpSrv := &http.Server{
				Addr:    fmt.Sprintf(":%d", port),
				Handler: srv,
			}

			stop := make(chan os.Signal, 1)
			signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

			errCh := make(chan error, 1)
			go func() {
				if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
					errCh <- err
				}
				close(errCh)
			}()

			select {
			case sig := <-stop:
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "received %s, shutting down\n", sig)
			case err := <-errCh:
				return err
			}

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			// Requests first, since each may add events, and then the events still held.
			return errors.Join(httpSrv.Shutdown(ctx), srv.Shutdown(ctx))
		},
	}

	cmd.Flags().IntVar(&port, "port", 8080, "listening port")
	cmd.Flags().StringVar(&dsn, "db", "", "database DSN (postgres://... or file:./registry.db)")

	return cmd
}

// describeDB names the database of a DSN for the log, with nothing that could be a secret: a
// password can be in the address, in its parameters, or in a "host=... password=..." DSN.
func describeDB(dsn string) string {
	if strings.HasPrefix(dsn, "host=") {
		return "postgres"
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "postgres"
		}
		return "postgres://" + u.Host + u.Path
	}
	path, _, _ := strings.Cut(dsn, "?")
	return path
}
