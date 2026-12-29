package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dejanradmanovic/event-spec/registry"
	gitregistry "github.com/dejanradmanovic/event-spec/registry/git"
	"github.com/dejanradmanovic/event-spec/registry/local"
	serverclient "github.com/dejanradmanovic/event-spec/registry/server/client"
	"github.com/dejanradmanovic/event-spec/spec"
)

// openRegistry constructs a Registry from the workspace config.
// For git mode the local cache must already exist — run 'event-spec pull' first.
func openRegistry(cfg *spec.WorkspaceConfig) (registry.Registry, error) {
	switch cfg.Registry.Mode {
	case spec.RegistryModeGit:
		return gitregistry.New(gitConfig(cfg))
	case spec.RegistryModeServer:
		if cfg.Registry.URL == "" {
			return nil, fmt.Errorf("registry mode %q: registry.url must be set in event-spec.yaml", cfg.Registry.Mode)
		}
		var apiKey string
		if cfg.Registry.APIKey != "" {
			var err error
			apiKey, err = spec.ResolveSecret(cfg.Registry.APIKey, cfg.Registry.APIKeySecretType)
			if err != nil {
				return nil, fmt.Errorf("resolve api key: %w", err)
			}
		}
		return serverclient.New(serverclient.Config{BaseURL: cfg.Registry.URL, APIKey: apiKey}), nil
	default: // local or empty
		specsDir := cfg.SpecsDir
		if specsDir == "" {
			specsDir = "./specs"
		}
		return local.New(local.Config{
			SpecsDir:        specsDir,
			SourcesDir:      cfg.SourcesDir,
			DestinationsDir: cfg.DestinationsDir,
		})
	}
}

// gitConfig is the git registry that the workspace config sets up.
func gitConfig(cfg *spec.WorkspaceConfig) gitregistry.Config {
	return gitregistry.Config{
		Remote:          cfg.Registry.Remote,
		Branch:          cfg.Registry.Branch,
		Ref:             cfg.Registry.Ref,
		CacheDir:        cfg.Registry.CacheDir,
		SpecsDir:        cfg.Registry.SpecsDir,
		SourcesDir:      cfg.SourcesDir,
		DestinationsDir: cfg.DestinationsDir,
	}
}

// listAllEvents returns every event version in the registry as a pointer slice,
// suitable for applySourceConfig (which handles version pinning) and codegen.Run.
func listAllEvents(ctx context.Context, reg registry.Registry) ([]*spec.EventDef, error) {
	defs, err := reg.ListAllEvents(ctx, registry.ListFilter{})
	if err != nil {
		return nil, err
	}
	ptrs := make([]*spec.EventDef, len(defs))
	for i := range defs {
		ptrs[i] = &defs[i]
	}
	return ptrs, nil
}

// gitCacheDir is where a git registry's cache is: registry.cache_dir, or a directory under
// ~/.event-spec/cache named after the remote.
func gitCacheDir(cfg *spec.WorkspaceConfig) (string, error) {
	if cfg.Registry.CacheDir != "" {
		return cfg.Registry.CacheDir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	h := sha256.Sum256([]byte(cfg.Registry.Remote))
	return filepath.Join(home, ".event-spec", "cache", fmt.Sprintf("%x", h[:6])), nil
}

// resolveSpecsPath returns the local filesystem path of the specs directory
// for the given workspace config. It is used by audit and validate, which must walk the
// directory directly to collect every parse error (the registry stops at the
// first error, which would hide subsequent problems).
//
// For git mode the cache must already exist, for the ref or branch the config
// has; run 'event-spec pull' first.
// For server mode an error is returned: the specs aren't files.
func resolveSpecsPath(cfg *spec.WorkspaceConfig) (string, error) {
	switch cfg.Registry.Mode {
	case spec.RegistryModeGit:
		cacheDir, err := gitCacheDir(cfg)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(cacheDir); os.IsNotExist(err) {
			return "", fmt.Errorf("git cache not found at %s: run 'event-spec pull' first", cacheDir)
		}
		if err := gitregistry.CheckCache(gitConfig(cfg)); err != nil {
			return "", err
		}
		specsDir := cfg.Registry.SpecsDir
		if specsDir == "" {
			specsDir = "specs"
		}
		return filepath.Join(cacheDir, specsDir), nil
	case spec.RegistryModeServer:
		return "", fmt.Errorf("registry mode %q: specs are fetched from the server; use 'event-spec generate' or 'event-spec diff' instead", cfg.Registry.Mode)
	default: // local or empty
		specsDir := cfg.SpecsDir
		if specsDir == "" {
			specsDir = "./specs"
		}
		return specsDir, nil
	}
}
