package client

import (
	"path/filepath"
	"strings"
	"testing"
)

// A namespace or name that holds separators or ".." can't take a cache file out of the
// cache directory, on any OS.
func TestCacheKeyStaysInTheCacheDir(t *testing.T) {
	dir := t.TempDir()
	c := &Client{cfg: Config{CacheDir: dir}}
	for _, u := range []string{
		"https://registry.example.com/api/v1/events/shop/viewed/1-0-0",
		"https://registry.example.com/api/v1/events/..%2F..%2Fetc/passwd",
		`https://registry.example.com/api/v1/events/..\..\windows\win.ini`,
		"https://registry.example.com/api/v1/events/C:/Users/x",
	} {
		key := urlCacheKey(u)
		if strings.ContainsAny(key, `/\:`) || strings.Contains(key, "..") {
			t.Errorf("urlCacheKey(%q) = %q, want one file name", u, key)
		}
		path, err := c.cachePath(key)
		if err != nil {
			t.Errorf("cachePath(%q): %v", key, err)
			continue
		}
		if filepath.Dir(path) != filepath.Clean(dir) {
			t.Errorf("cachePath(%q) = %q, outside %q", key, path, dir)
		}
	}
	if _, err := c.cachePath("../outside"); err == nil {
		t.Error(`cachePath("../outside") = no error, want one`)
	}
}
