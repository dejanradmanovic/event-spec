package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dejanradmanovic/event-spec/spec"
)

// fileName matches the source and destination names the scaffolding commands accept: names
// that are also safe as file names.
var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// scaffoldWorkspaceAt returns the workspace for the scaffolding commands: explicit, else the
// directory holding event-spec.yaml from the working directory up, else the working
// directory. cfg is nil when the workspace has no event-spec.yaml yet.
func scaffoldWorkspaceAt(explicit string) (string, *spec.WorkspaceConfig, error) {
	dir := explicit
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", nil, fmt.Errorf("getwd: %w", err)
		}
		dir = findWorkspaceDir(wd)
		if dir == "" {
			dir = wd
		}
	}
	cfg, err := spec.LoadWorkspaceConfig(filepath.Join(dir, "event-spec.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return dir, nil, nil
	}
	return dir, cfg, err
}

// workspaceSubdir is the workspace's dir for configured, or def when it isn't set.
func workspaceSubdir(wsDir, configured, def string) string {
	if configured == "" {
		configured = def
	}
	if filepath.IsAbs(configured) {
		return configured
	}
	return filepath.Join(wsDir, configured)
}

// scaffoldInit writes dir/event-spec.yaml for the workspace name, and creates the specs,
// sources and destinations dirs it names.
func scaffoldInit(dir, name string, opts spec.WorkspaceScaffoldOpts) (string, error) {
	content, err := spec.ScaffoldWorkspace(name, opts)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "event-spec.yaml")
	if err := spec.WriteScaffoldFile(path, content); err != nil {
		return "", err
	}
	subdirs := []string{"sources", "destinations"}
	if opts.Mode != spec.RegistryModeGit {
		subdirs = append(subdirs, "specs")
	}
	for _, d := range subdirs {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return path, fmt.Errorf("create %s: %w", d, err)
		}
	}
	return path, nil
}

// scaffoldSource writes a source file for name in the workspace's sources dir.
func scaffoldSource(wsDir string, cfg *spec.WorkspaceConfig, name, language string) (string, error) {
	if !fileName.MatchString(name) {
		return "", fmt.Errorf("invalid source name %q: use letters, digits, '-', '_' and '.'", name)
	}
	content, err := spec.ScaffoldSource(name, language)
	if err != nil {
		return "", err
	}
	var configured string
	if cfg != nil {
		configured = cfg.SourcesDir
	}
	path := filepath.Join(workspaceSubdir(wsDir, configured, "sources"), name+".yaml")
	return path, spec.WriteScaffoldFile(path, content)
}

// scaffoldDestination writes a destination file for name in the workspace's destinations dir.
func scaffoldDestination(wsDir string, cfg *spec.WorkspaceConfig, name, provider string) (string, error) {
	if !fileName.MatchString(name) {
		return "", fmt.Errorf("invalid destination name %q: use letters, digits, '-', '_' and '.'", name)
	}
	content, err := spec.ScaffoldDestination(name, provider)
	if err != nil {
		return "", err
	}
	var configured string
	if cfg != nil {
		configured = cfg.DestinationsDir
	}
	path := filepath.Join(workspaceSubdir(wsDir, configured, "destinations"), name+".yaml")
	return path, spec.WriteScaffoldFile(path, content)
}

// scaffoldVersion writes the version of the event nsName after its latest version file, for
// bump.
func scaffoldVersion(wsDir string, cfg *spec.WorkspaceConfig, nsName string, bump spec.VersionBump, status spec.EventStatus) (string, error) {
	namespace, name, err := splitNSName(nsName)
	if err != nil {
		return "", err
	}
	specsBase, err := resolveNewSpecsDir(cfg, wsDir)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(specsBase, namespace, name)
	latest, err := latestVersionFile(dir)
	if err != nil {
		return "", err
	}
	content, err := os.ReadFile(latest)
	if err != nil {
		return "", err
	}
	next, out, err := spec.NextVersion(content, bump, status)
	if err != nil {
		return "", fmt.Errorf("%s: %w", latest, err)
	}
	path := filepath.Join(dir, next+".yaml")
	return path, spec.WriteScaffoldFile(path, out)
}

// latestVersionFile is the version file in dir with the highest SchemaVer.
func latestVersionFile(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no event at %s: create it with event-spec new first", dir)
		}
		return "", err
	}
	var best string
	var bestVer spec.SchemaVer
	for _, e := range entries {
		v, err := spec.ParseSchemaVer(strings.TrimSuffix(e.Name(), ".yaml"))
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") || err != nil {
			continue
		}
		if best == "" || spec.CompareSchemaVer(v, bestVer) > 0 {
			best, bestVer = e.Name(), v
		}
	}
	if best == "" {
		return "", fmt.Errorf("no version file in %s", dir)
	}
	return filepath.Join(dir, best), nil
}

// eventOfFile is the namespace/name of the event spec version file at path, from where it
// sits in the workspace's specs dir: <specs>/<namespace>/<name>/<version>.yaml.
func eventOfFile(wsDir string, cfg *spec.WorkspaceConfig, path string) (string, error) {
	specsBase, err := resolveNewSpecsDir(cfg, wsDir)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(wsDir, path)
	}
	rel, err := filepath.Rel(specsBase, filepath.Clean(path))
	if err != nil {
		return "", err
	}
	rel = filepath.ToSlash(rel)
	_, verErr := spec.ParseSchemaVer(strings.TrimSuffix(filepath.Base(rel), ".yaml"))
	eventPath := filepath.ToSlash(filepath.Dir(rel))
	if verErr != nil || strings.HasPrefix(rel, "../") || !strings.Contains(eventPath, "/") {
		return "", fmt.Errorf("%s is not an event spec version file in %s", path, specsBase)
	}
	return eventPath, nil
}
