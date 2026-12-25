package spec

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// readFunc reads a workspace file: os.ReadFile, or one that gives an editor's unsaved text
// first (see [WorkspaceOptions.Overlay]).
type readFunc func(path string) ([]byte, error)

// Overlay holds files' text by path, read in place of what is on disk: an editor's unsaved
// changes. Paths are compared after filepath.Clean.
type Overlay map[string][]byte

func (o Overlay) read(path string) ([]byte, error) {
	if data, ok := o[filepath.Clean(path)]; ok {
		return data, nil
	}
	return os.ReadFile(path)
}

// LoadWorkspaceConfig is [LoadWorkspaceConfig], reading the file from o when it holds it.
func (o Overlay) LoadWorkspaceConfig(path string) (*WorkspaceConfig, error) {
	return loadWorkspaceConfig(o.read, path)
}

// LoadEventDef parses a single event spec YAML file.
func LoadEventDef(path string) (*EventDef, error) { return loadEventDef(os.ReadFile, path) }

func loadEventDef(read readFunc, path string) (*EventDef, error) {
	data, err := read(path)
	if err != nil {
		return nil, &FileError{Op: "read", Path: path, Err: err}
	}
	return ParseEventDefBytes(data, path)
}

// LoadSourceDef parses a source YAML file.
func LoadSourceDef(path string) (*SourceDef, error) { return loadSourceDef(os.ReadFile, path) }

func loadSourceDef(read readFunc, path string) (*SourceDef, error) {
	data, err := read(path)
	if err != nil {
		return nil, &FileError{Op: "read", Path: path, Err: err}
	}
	var def SourceDef
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, &FileError{Op: "parse", Path: path, Err: err}
	}
	def.SourcePath = path
	def.UnknownFields = unknownFields(data, reflect.TypeOf(def))
	return &def, nil
}

// LoadDestinationDef parses a destination YAML file.
func LoadDestinationDef(path string) (*DestinationDef, error) {
	return loadDestinationDef(os.ReadFile, path)
}

func loadDestinationDef(read readFunc, path string) (*DestinationDef, error) {
	data, err := read(path)
	if err != nil {
		return nil, &FileError{Op: "read", Path: path, Err: err}
	}
	var def DestinationDef
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, &FileError{Op: "parse", Path: path, Err: err}
	}
	def.SourcePath = path
	def.UnknownFields = unknownFields(data, reflect.TypeOf(def))
	return &def, nil
}

// LoadWorkspaceConfig parses an event-spec.yaml workspace config file.
func LoadWorkspaceConfig(path string) (*WorkspaceConfig, error) {
	return loadWorkspaceConfig(os.ReadFile, path)
}

func loadWorkspaceConfig(read readFunc, path string) (*WorkspaceConfig, error) {
	data, err := read(path)
	if err != nil {
		return nil, &FileError{Op: "read", Path: path, Err: err}
	}
	var cfg WorkspaceConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, &FileError{Op: "parse", Path: path, Err: err}
	}
	cfg.UnknownFields = unknownFields(data, reflect.TypeOf(cfg))
	return &cfg, nil
}

// WalkEventDefs walks specsDir recursively and returns all EventDef files whose
// $schema header is set, other than to a source's, destination's or workspace config's schema. Files that fail to parse are collected separately so
// the caller can decide whether to treat them as errors or warnings.
func WalkEventDefs(specsDir string) ([]*EventDef, []error) {
	return walkEventDefs(os.ReadFile, specsDir)
}

func walkEventDefs(read readFunc, specsDir string) ([]*EventDef, []error) {
	var defs []*EventDef
	var errs []error

	err := filepath.WalkDir(specsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return nil
		}
		def, err := loadEventDef(read, path)
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		if def.Schema == "" || isOtherKindSchema(def.Schema) {
			// Not an event spec file (e.g. workspace config, source, destination).
			return nil
		}
		defs = append(defs, def)
		return nil
	})
	if err != nil {
		errs = append(errs, fmt.Errorf("walk %s: %w", specsDir, err))
	}
	return defs, errs
}

// WalkSourceDefs walks sourcesDir recursively and returns all parsed SourceDef
// files. If sourcesDir does not exist, both return values are nil.
func WalkSourceDefs(sourcesDir string) ([]*SourceDef, []error) {
	return walkSourceDefs(os.ReadFile, sourcesDir)
}

func walkSourceDefs(read readFunc, sourcesDir string) ([]*SourceDef, []error) {
	if _, err := os.Stat(sourcesDir); os.IsNotExist(err) {
		return nil, nil
	}
	var defs []*SourceDef
	var errs []error
	err := filepath.WalkDir(sourcesDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return nil
		}
		def, loadErr := loadSourceDef(read, path)
		if loadErr != nil {
			errs = append(errs, loadErr)
			return nil
		}
		defs = append(defs, def)
		return nil
	})
	if err != nil {
		errs = append(errs, fmt.Errorf("walk %s: %w", sourcesDir, err))
	}
	return defs, errs
}

// WalkDestinationDefs walks destinationsDir recursively and returns all parsed
// DestinationDef files. If destinationsDir does not exist, both return values are nil.
func WalkDestinationDefs(destinationsDir string) ([]*DestinationDef, []error) {
	return walkDestinationDefs(os.ReadFile, destinationsDir)
}

func walkDestinationDefs(read readFunc, destinationsDir string) ([]*DestinationDef, []error) {
	if _, err := os.Stat(destinationsDir); os.IsNotExist(err) {
		return nil, nil
	}
	var defs []*DestinationDef
	var errs []error
	err := filepath.WalkDir(destinationsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return nil
		}
		def, loadErr := loadDestinationDef(read, path)
		if loadErr != nil {
			errs = append(errs, loadErr)
			return nil
		}
		defs = append(defs, def)
		return nil
	})
	if err != nil {
		errs = append(errs, fmt.Errorf("walk %s: %w", destinationsDir, err))
	}
	return defs, errs
}

// ParseEventDefBytes parses an event spec from raw YAML bytes.
// sourcePath is stored in EventDef.SourcePath for error reporting.
func ParseEventDefBytes(data []byte, sourcePath string) (*EventDef, error) {
	var def EventDef
	if err := yaml.Unmarshal(data, &def); err != nil {
		return nil, &FileError{Op: "parse", Path: sourcePath, Err: err}
	}
	def.SourcePath = sourcePath
	def.UnknownFields = unknownFields(data, reflect.TypeOf(def))
	return &def, nil
}

// ParseSchemaVer parses a SchemaVer string like "1-2-0" into its components.
func ParseSchemaVer(v string) (SchemaVer, error) {
	parts := strings.Split(v, "-")
	if len(parts) != 3 {
		return SchemaVer{}, fmt.Errorf("invalid SchemaVer %q: must be MAJOR-MINOR-PATCH", v)
	}
	sv := SchemaVer{Raw: v}
	if n, err := fmt.Sscanf(parts[0], "%d", &sv.Major); n != 1 || err != nil {
		return SchemaVer{}, fmt.Errorf("invalid SchemaVer %q: major is not an integer", v)
	}
	if n, err := fmt.Sscanf(parts[1], "%d", &sv.Minor); n != 1 || err != nil {
		return SchemaVer{}, fmt.Errorf("invalid SchemaVer %q: minor is not an integer", v)
	}
	if n, err := fmt.Sscanf(parts[2], "%d", &sv.Patch); n != 1 || err != nil {
		return SchemaVer{}, fmt.Errorf("invalid SchemaVer %q: patch is not an integer", v)
	}
	return sv, nil
}

// CompareSchemaVer returns -1, 0, or 1 when comparing a to b.
func CompareSchemaVer(a, b SchemaVer) int {
	if a.Major != b.Major {
		return signum(a.Major - b.Major)
	}
	if a.Minor != b.Minor {
		return signum(a.Minor - b.Minor)
	}
	return signum(a.Patch - b.Patch)
}

func signum(n int) int {
	if n < 0 {
		return -1
	}
	if n > 0 {
		return 1
	}
	return 0
}

// isOtherKindSchema reports whether url is the JSON Schema of a file that isn't an event spec.
func isOtherKindSchema(url string) bool {
	for _, kind := range SchemaKinds {
		if kind != "event" && url == SchemaURL(kind) {
			return true
		}
	}
	return false
}
