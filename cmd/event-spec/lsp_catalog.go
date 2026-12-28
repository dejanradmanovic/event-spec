package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/dejanradmanovic/event-spec/codegen/audit"
	"github.com/dejanradmanovic/event-spec/internal/lsp"
	"github.com/dejanradmanovic/event-spec/registry"
	gitregistry "github.com/dejanradmanovic/event-spec/registry/git"
	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// registryTimeout bounds each call the language server makes to a server registry.
const registryTimeout = 15 * time.Second

// lspCatalog lists the events, sources and destinations of the workspace the language server
// runs in, from whichever registry it uses. Files that don't parse are left out; diagnostics
// report them.
func lspCatalog() (lsp.Catalog, error) {
	publishedSpecs.forget() // A client that asks again wants to see what is new.
	return buildCatalog(true)
}

// lspIndex is the catalog without usage, for a form's choices.
func lspIndex() (lsp.Catalog, error) { return buildCatalog(false) }

func buildCatalog(usage bool) (lsp.Catalog, error) {
	opts, wsErr := lspWorkspace(nil)
	cfg := opts.Config
	c := lsp.Catalog{Registry: lsp.CatalogRegistry{Mode: spec.RegistryModeLocal}}
	if cfg != nil && cfg.Registry.Mode != "" {
		c.Registry.Mode = cfg.Registry.Mode
	}
	var fileErr *spec.FileError
	if wsErr != nil && (cfg == nil || errors.As(wsErr, &fileErr)) {
		c.Registry.Error = wsErr.Error()
	}

	events := eventIndex{}
	sources := map[string]lsp.CatalogSource{}
	dests := map[string]lsp.CatalogDestination{}
	srcDefs := addWorkspaceFiles(opts, sources, dests)

	switch c.Registry.Mode {
	case spec.RegistryModeGit:
		c.Registry.Remote = cfg.Registry.Remote
		c.Registry.Ref = cmp.Or(cfg.Registry.Ref, cfg.Registry.Branch, "main")
		if opts.SpecsDir == "" {
			if wsErr != nil {
				c.Registry.Error = wsErr.Error()
			}
			break
		}
		if cacheDir, err := gitCacheDir(cfg); err == nil {
			c.Registry.Commit = gitregistry.CacheCommit(context.Background(), cacheDir)
		}
		defs, _ := spec.WalkEventDefs(opts.SpecsDir)
		for _, def := range defs {
			rel, err := filepath.Rel(opts.SpecsDir, def.SourcePath)
			if err != nil {
				continue
			}
			events.add(def, lsp.CatalogVersion{URI: documentURI(append([]string{"git"}, strings.Split(filepath.ToSlash(rel), "/")...)...), ReadOnly: true})
		}
	case spec.RegistryModeServer:
		c.Registry.URL = cfg.Registry.URL
		published := map[string]bool{}
		if client, err := serverClient(cfg); err != nil {
			c.Registry.Error = err.Error()
		} else if err := addServerItems(client, events, sources, dests, published); err != nil {
			c.Registry.Error = err.Error()
		}
		// Versions in the workspace's specs dir, published or not yet: their files win.
		if wsDir, err := os.Getwd(); err == nil {
			if specsDir, err := resolveNewSpecsDir(cfg, wsDir); err == nil {
				defs, _ := spec.WalkEventDefs(specsDir)
				for _, def := range defs {
					on := published[versionKey(def.Namespace, def.Name, def.Version)]
					events.add(def, lsp.CatalogVersion{URI: lsp.FileURI(def.SourcePath), Published: &on})
				}
			}
		}
	default:
		if opts.SpecsDir != "" {
			defs, _ := spec.WalkEventDefs(opts.SpecsDir)
			for _, def := range defs {
				events.add(def, lsp.CatalogVersion{URI: lsp.FileURI(def.SourcePath)})
			}
		}
	}

	if usage {
		addUsage(cfg, events, srcDefs)
	}
	c.Events = events.list()
	c.Sources = sortedValues(sources, func(s lsp.CatalogSource) string { return s.Name })
	c.Destinations = sortedValues(dests, func(d lsp.CatalogDestination) string { return d.Name })
	return c, nil
}

// addWorkspaceFiles adds the sources and destinations in the workspace's own folders.
func addWorkspaceFiles(opts spec.WorkspaceOptions, sources map[string]lsp.CatalogSource, dests map[string]lsp.CatalogDestination) []*spec.SourceDef {
	srcDefs, _ := spec.WalkSourceDefs(opts.SourcesDir)
	for _, def := range srcDefs {
		sources[def.Name] = lsp.CatalogSource{
			Name: def.Name, Language: string(def.Language), Events: nonNil(def.Events), URI: lsp.FileURI(def.SourcePath),
		}
	}
	dstDefs, _ := spec.WalkDestinationDefs(opts.DestinationsDir)
	for _, def := range dstDefs {
		dests[def.Name] = lsp.CatalogDestination{Name: def.Name, Provider: def.Provider, URI: lsp.FileURI(def.SourcePath)}
	}
	return srcDefs
}

// addUsage records, for each workspace source whose language event-spec audit scans, which
// of the events it includes its code calls. It scans what audit scans for the source: its
// audit.path, else event-spec.yaml's, else the workspace.
func addUsage(cfg *spec.WorkspaceConfig, events eventIndex, srcDefs []*spec.SourceDef) {
	var all []*spec.EventDef
	for _, e := range events {
		all = append(all, e.defs...)
	}
	slices.SortFunc(srcDefs, func(a, b *spec.SourceDef) int { return strings.Compare(a.Name, b.Name) })
	for _, src := range srcDefs {
		scanner, err := audit.NewScanner(src.Language)
		if err != nil {
			continue
		}
		path := src.Audit.Path
		if path == "" && cfg != nil {
			path = cfg.Audit.Path
		}
		result, err := scanner.ScanDir(cmp.Or(path, "."))
		if err != nil {
			continue
		}
		report := audit.BuildReport(src.Name, src.Language, applySourceConfig(all, src), result)
		for _, u := range report.Used {
			if e := events[u.EventKey]; e != nil {
				locs := make([]lsp.CatalogLocation, 0, len(u.Locations))
				for _, l := range u.Locations {
					file, err := filepath.Abs(l.File)
					if err != nil {
						continue
					}
					locs = append(locs, lsp.CatalogLocation{URI: lsp.FileURI(file), Line: l.Line})
				}
				e.event.Usage = append(e.event.Usage, lsp.CatalogUsage{Source: src.Name, Used: true, Locations: locs})
			}
		}
		for _, u := range report.Unused {
			if e := events[u.EventKey]; e != nil {
				e.event.Usage = append(e.event.Usage, lsp.CatalogUsage{Source: src.Name, Locations: []lsp.CatalogLocation{}})
			}
		}
	}
}

// addServerItems adds what a server registry holds: every event version, and the sources
// and destinations the workspace has no file for. It records the published versions.
func addServerItems(client *serverclient.Client, events eventIndex, sources map[string]lsp.CatalogSource,
	dests map[string]lsp.CatalogDestination, published map[string]bool,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), registryTimeout)
	defer cancel()
	all, err := client.ListAllEvents(ctx, registry.ListFilter{})
	if err != nil {
		return err
	}
	yes := true
	for i := range all {
		def := &all[i]
		published[versionKey(def.Namespace, def.Name, def.Version)] = true
		events.add(def, lsp.CatalogVersion{
			URI:      documentURI("server", "events", def.Namespace, def.Name, def.Version+".yaml"),
			ReadOnly: true, Published: &yes,
		})
	}
	srcs, err := client.Sources(ctx)
	if err != nil {
		return err
	}
	for _, def := range srcs {
		if _, ok := sources[def.Name]; !ok {
			sources[def.Name] = lsp.CatalogSource{
				Name: def.Name, Language: string(def.Language), Events: nonNil(def.Events),
				URI: documentURI("server", "sources", def.Name+".yaml"), ReadOnly: true,
			}
		}
	}
	dsts, err := client.Destinations(ctx)
	if err != nil {
		return err
	}
	for _, def := range dsts {
		if _, ok := dests[def.Name]; !ok {
			dests[def.Name] = lsp.CatalogDestination{
				Name: def.Name, Provider: def.Provider,
				URI: documentURI("server", "destinations", def.Name+".yaml"), ReadOnly: true,
			}
		}
	}
	return nil
}

// lspDocument returns the text of a read-only event-spec: document: a git cache file, or a
// server registry's copy of an event version, a source or a destination.
func lspDocument(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != lsp.DocumentScheme {
		return "", fmt.Errorf("not an %s: URI: %s", lsp.DocumentScheme, uri)
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	cfg, err := spec.LoadWorkspaceConfig("event-spec.yaml")
	if err != nil {
		return "", fmt.Errorf("read event-spec.yaml: %w", err)
	}
	switch {
	case parts[0] == "git" && cfg.Registry.Mode == spec.RegistryModeGit:
		rel := filepath.FromSlash(strings.Join(parts[1:], "/"))
		if !filepath.IsLocal(rel) {
			return "", fmt.Errorf("no such document: %s", uri)
		}
		specsDir, err := resolveSpecsPath(cfg)
		if err != nil {
			return "", err
		}
		data, err := os.ReadFile(filepath.Join(specsDir, rel))
		return string(data), err
	case parts[0] == "server" && len(parts) >= 3 && cfg.Registry.Mode == spec.RegistryModeServer:
		client, err := serverClient(cfg)
		if err != nil {
			return "", err
		}
		ctx, cancel := context.WithTimeout(context.Background(), registryTimeout)
		defer cancel()
		name := strings.TrimSuffix(parts[len(parts)-1], ".yaml")
		switch {
		case parts[1] == "events" && len(parts) == 5:
			def, err := client.GetEvent(ctx, parts[2], parts[3], name)
			if err != nil {
				return "", err
			}
			return encodeYAML(def)
		case parts[1] == "sources" && len(parts) == 3:
			srcs, err := client.Sources(ctx)
			if err != nil {
				return "", err
			}
			if i := slices.IndexFunc(srcs, func(s spec.SourceDef) bool { return s.Name == name }); i >= 0 {
				return encodeYAML(srcs[i])
			}
		case parts[1] == "destinations" && len(parts) == 3:
			dsts, err := client.Destinations(ctx)
			if err != nil {
				return "", err
			}
			if i := slices.IndexFunc(dsts, func(d spec.DestinationDef) bool { return d.Name == name }); i >= 0 {
				return encodeYAML(dsts[i])
			}
		}
	}
	return "", fmt.Errorf("no such document: %s", uri)
}

// lspPull runs event-spec pull and returns what it printed.
func lspPull() (string, error) {
	return runSubcommand(newPullCmd(), nil)
}

// lspPublish runs event-spec publish on files and returns what it printed.
func lspPublish(files []string) (string, error) {
	defer publishedSpecs.forget()
	return runSubcommand(newPublishCmd(), files)
}

func serverClient(cfg *spec.WorkspaceConfig) (*serverclient.Client, error) {
	r, err := openRegistry(cfg)
	if err != nil {
		return nil, err
	}
	client, ok := r.(*serverclient.Client)
	if !ok {
		return nil, fmt.Errorf("registry mode %q is not a server registry", cfg.Registry.Mode)
	}
	return client, nil
}

// documentURI is an event-spec: URI with the path segments given.
func documentURI(segments ...string) string {
	escaped := make([]string, len(segments))
	for i, s := range segments {
		escaped[i] = url.PathEscape(s)
	}
	return lsp.DocumentScheme + ":/" + strings.Join(escaped, "/")
}

func encodeYAML(v any) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func versionKey(namespace, name, version string) string {
	return namespace + "/" + name + "/" + version
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func sortedValues[T any](m map[string]T, key func(T) string) []T {
	out := make([]T, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b T) int { return strings.Compare(key(a), key(b)) })
	return out
}

// eventIndex collects event versions by namespace/name. A version added again replaces the
// one before, so a workspace file wins over a registry copy when it is added after it.
type eventIndex map[string]*catalogEntry

type catalogEntry struct {
	event    lsp.CatalogEvent
	versions map[string]lsp.CatalogVersion
	latest   string
	defs     []*spec.EventDef
}

func (ix eventIndex) add(def *spec.EventDef, v lsp.CatalogVersion) {
	key := def.Namespace + "/" + def.Name
	e := ix[key]
	if e == nil {
		e = &catalogEntry{event: lsp.CatalogEvent{Namespace: def.Namespace, Name: def.Name}, versions: map[string]lsp.CatalogVersion{}}
		ix[key] = e
	}
	v.Version, v.Status = def.Version, string(def.Status)
	if _, seen := e.versions[def.Version]; !seen {
		e.defs = append(e.defs, def)
	}
	e.versions[def.Version] = v
	if e.latest == "" || compareVersions(def.Version, e.latest) >= 0 {
		e.latest, e.event.EventName = def.Version, def.EventName
	}
}

func (ix eventIndex) list() []lsp.CatalogEvent {
	out := make([]lsp.CatalogEvent, 0, len(ix))
	for _, e := range ix {
		ev := e.event
		if ev.Usage == nil {
			ev.Usage = []lsp.CatalogUsage{}
		}
		ev.Versions = make([]lsp.CatalogVersion, 0, len(e.versions))
		for _, v := range e.versions {
			ev.Versions = append(ev.Versions, v)
		}
		slices.SortFunc(ev.Versions, func(a, b lsp.CatalogVersion) int { return compareVersions(a.Version, b.Version) })
		out = append(out, ev)
	}
	slices.SortFunc(out, func(a, b lsp.CatalogEvent) int {
		return cmp.Or(strings.Compare(a.Namespace, b.Namespace), strings.Compare(a.Name, b.Name))
	})
	return out
}

// compareVersions orders SchemaVer versions, and versions that don't parse after them.
func compareVersions(a, b string) int {
	va, errA := spec.ParseSchemaVer(a)
	vb, errB := spec.ParseSchemaVer(b)
	switch {
	case errA == nil && errB == nil:
		return spec.CompareSchemaVer(va, vb)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return strings.Compare(a, b)
}

// lspPublished reports whether the workspace's git or server registry holds the event spec
// version in content. In local mode the workspace is the registry: none is published.
func lspPublished(path string, content []byte) (bool, error) {
	opts, err := lspWorkspace(nil)
	cfg := opts.Config
	if cfg == nil || cfg.Registry.Mode == "" || cfg.Registry.Mode == spec.RegistryModeLocal {
		return false, err
	}
	ev, err := spec.ParseEventDefBytes(content, path)
	if err != nil {
		return false, err
	}
	r, err := openRegistry(cfg)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = r.GetEvent(ctx, ev.Namespace, ev.Name, ev.Version)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, registry.ErrNotFound):
		return false, nil
	}
	return false, err
}
