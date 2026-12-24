package main

import (
	"context"
	"fmt"
	"io"
	"sort"

	"github.com/dejanradmanovic/event-spec/registry"
	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
	"github.com/spf13/cobra"
)

func newPublishCmd() *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "publish <spec-file> [<spec-file>...]",
		Short: "Publish event spec files to the registry server",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := spec.LoadWorkspaceConfig("event-spec.yaml")
			if err != nil {
				return fmt.Errorf("read event-spec.yaml: %w", err)
			}
			if cfg.Registry.Mode != spec.RegistryModeServer {
				return fmt.Errorf("event-spec publish requires registry.mode: server in event-spec.yaml")
			}
			if cfg.Registry.URL == "" {
				return fmt.Errorf("registry.url must be set in event-spec.yaml")
			}
			if cfg.Registry.APIKey == "" {
				return fmt.Errorf("registry.api_key is required for publish; set it in event-spec.yaml")
			}
			apiKey, err := spec.ResolveSecret(cfg.Registry.APIKey, cfg.Registry.APIKeySecretType)
			if err != nil {
				return fmt.Errorf("resolve api key: %w", err)
			}

			c := serverclient.New(serverclient.Config{BaseURL: cfg.Registry.URL, APIKey: apiKey})
			ctx := context.Background()

			// Oldest version first, so a new version is checked against the ones before it
			// even when they are published in the same run.
			events := make([]*spec.EventDef, 0, len(args))
			for _, file := range args {
				ev, err := spec.LoadEventDef(file)
				if err != nil {
					return fmt.Errorf("load %s: %w", file, err)
				}
				if ev.Status == "" {
					ev.Status = spec.StatusDraft
				}
				events = append(events, ev)
			}
			sortByVersion(events)

			out := cmd.OutOrStdout()
			if dryRun {
				// Each accepted spec counts as published for the specs after it.
				r := &pendingReader{EventReader: c}
				rejected := 0
				for _, ev := range events {
					pc, err := registry.CheckPublish(ctx, r, ev)
					if err != nil {
						return err
					}
					if !reportPublishCheck(out, ev, pc) {
						rejected++
					} else if !pc.Unchanged {
						r.pending = append(r.pending, ev)
					}
				}
				if rejected > 0 {
					return fmt.Errorf("%d spec(s) would be rejected", rejected)
				}
				return nil
			}

			for _, ev := range events {
				if err := c.PublishEvent(ctx, *ev); err != nil {
					return fmt.Errorf("publish %s/%s@%s: %w", ev.Namespace, ev.Name, ev.Version, err)
				}
				_, _ = fmt.Fprintf(out, "published %s/%s@%s\n", ev.Namespace, ev.Name, ev.Version)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check each spec against the server and show its changes, without writing")
	return cmd
}

// reportPublishCheck writes what publishing ev would do, and reports whether the server
// would accept it.
func reportPublishCheck(w io.Writer, ev *spec.EventDef, pc registry.PublishCheck) bool {
	id := fmt.Sprintf("%s/%s@%s", ev.Namespace, ev.Name, ev.Version)
	switch {
	case pc.Unchanged:
		_, _ = fmt.Fprintf(w, "%s: no changes\n", id)
	case pc.Existing != nil:
		_, _ = fmt.Fprintf(w, "%s: %d change(s) to a published version\n", id, len(pc.Changes))
	case pc.Latest == nil:
		_, _ = fmt.Fprintf(w, "%s: new (not yet published)\n", id)
	default:
		_, _ = fmt.Fprintf(w, "%s: new version, %d change(s) from %s\n", id, len(pc.Changes), pc.Latest.Version)
	}
	for _, ch := range pc.Changes {
		breaking := ""
		if ch.Breaking {
			breaking = " [BREAKING]"
		}
		_, _ = fmt.Fprintf(w, "  %-24s %s%s\n", string(ch.Kind), ch.Property, breaking)
	}
	if pc.Err != nil {
		_, _ = fmt.Fprintf(w, "  rejected: %v\n", pc.Err)
		return false
	}
	return true
}

// sortByVersion orders events by namespace and name, then by SchemaVer, oldest first.
// Versions that don't parse keep their place after the ones that do.
func sortByVersion(events []*spec.EventDef) {
	sort.SliceStable(events, func(i, j int) bool {
		a, b := events[i], events[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		va, errA := spec.ParseSchemaVer(a.Version)
		vb, errB := spec.ParseSchemaVer(b.Version)
		if errA != nil || errB != nil {
			return errA == nil && errB != nil
		}
		return spec.CompareSchemaVer(va, vb) < 0
	})
}

// pendingReader reads events from a registry as if pending had been published to it too.
type pendingReader struct {
	registry.EventReader
	pending []*spec.EventDef
}

func (p *pendingReader) GetEvent(ctx context.Context, namespace, name, version string) (*spec.EventDef, error) {
	for _, ev := range p.pending {
		if ev.Namespace == namespace && ev.Name == name && ev.Version == version {
			return ev, nil
		}
	}
	return p.EventReader.GetEvent(ctx, namespace, name, version)
}

func (p *pendingReader) ListEvents(ctx context.Context, filter registry.ListFilter) ([]spec.EventDef, error) {
	events, err := p.EventReader.ListEvents(ctx, filter)
	if err != nil {
		return nil, err
	}
	all := append([]spec.EventDef(nil), events...)
	for _, ev := range p.pending {
		if filter.Namespace == "" || ev.Namespace == filter.Namespace {
			all = append(all, *ev)
		}
	}
	return registry.DeduplicateByLatest(all), nil
}
