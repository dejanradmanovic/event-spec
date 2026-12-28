package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/dejanradmanovic/event-spec/registry"
	"github.com/dejanradmanovic/event-spec/spec"
)

// unpublishedSpecsDir is where a workspace with a server registry keeps the specs it is going
// to publish, or "" when it has no such directory.
func unpublishedSpecsDir(cfg *spec.WorkspaceConfig) string {
	dir := cfg.SpecsDir
	if dir == "" {
		dir = "./specs"
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// readPublished reads what the workspace's server registry holds.
func readPublished(ctx context.Context, cfg *spec.WorkspaceConfig) (*spec.Published, error) {
	client, err := serverClient(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	var found spec.Published
	if found.Events, err = client.ListAllEvents(ctx, registry.ListFilter{}); err == nil {
		if found.Sources, err = client.Sources(ctx); err == nil {
			found.Destinations, err = client.Destinations(ctx)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read the registry at %s: %w", cfg.Registry.URL, err)
	}
	return &found, nil
}

// publishedSpecs is for the language server, which checks the workspace after every edit.
var publishedSpecs publishedCache

const (
	publishedFor   = time.Minute
	unreachableFor = 30 * time.Second
)

// publishedCache remembers what a server registry holds for a while, and also that it couldn't
// be read, so that an editor doesn't wait for it again after every edit.
type publishedCache struct {
	mu       sync.Mutex
	registry spec.RegistryConfig
	until    time.Time
	found    *spec.Published
	err      error
}

// of returns nil for a workspace without a server registry.
func (c *publishedCache) of(cfg *spec.WorkspaceConfig) (*spec.Published, error) {
	if cfg.Registry.Mode != spec.RegistryModeServer {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.registry != cfg.Registry || time.Now().After(c.until) {
		c.registry = cfg.Registry
		c.found, c.err = readPublished(context.Background(), cfg)
		c.until = time.Now().Add(publishedFor)
		if c.err != nil {
			c.until = time.Now().Add(unreachableFor)
		}
	}
	return c.found, c.err
}

func (c *publishedCache) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.until = time.Time{}
}
