package git

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// pinFile is where Pull notes the pin that the cache is for. It is empty while the cache isn't
// at what a pull asked for. Inside .git, it is no file of the repository's.
func pinFile(cacheDir string) string {
	return filepath.Join(cacheDir, ".git", "event-spec-pin")
}

// pin is the setting that says which specs to use, with its value.
func (c Config) pin() string {
	if c.Ref != "" {
		return "registry.ref " + c.Ref
	}
	return "registry.branch " + c.branch()
}

// CheckCache returns an error when the last pull into the cache was for another ref or branch
// than cfg has, or didn't get as far as checking it out. It says nothing about a cache that isn't
// there, nor about one from a version of event-spec that didn't note its pin.
func CheckCache(cfg Config) error {
	data, err := os.ReadFile(pinFile(cfg.cacheDir()))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read what the git cache is for: %w", err)
	}
	switch pin := strings.TrimSpace(string(data)); pin {
	case cfg.pin():
		return nil
	case "":
		return fmt.Errorf("the git cache isn't at %s, because the last pull failed or is still running: run 'event-spec pull'", cfg.pin())
	default:
		return fmt.Errorf("the git cache is for %s, but the config has %s: run 'event-spec pull'", pin, cfg.pin())
	}
}

func notePin(cacheDir, pin string) error {
	if err := os.WriteFile(pinFile(cacheDir), []byte(pin+"\n"), 0o644); err != nil {
		return fmt.Errorf("note what the git cache is for: %w", err)
	}
	return nil
}
