package spec

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ScaffoldOpts configures the generated event spec template.
type ScaffoldOpts struct {
	Type        EventType
	Status      EventStatus
	Owner       string
	Description string
	DisplayName string
}

// ScaffoldEventDef generates a minimal, valid YAML event spec for namespace/name.
// The returned bytes pass ValidateEventDef immediately after creation.
// All ScaffoldOpts fields are optional; zero values get sensible defaults.
func ScaffoldEventDef(namespace, name string, opts ScaffoldOpts) ([]byte, error) {
	if opts.Type == "" {
		opts.Type = TypeTrack
	}
	if opts.Status == "" {
		opts.Status = StatusDraft
	}
	if opts.DisplayName == "" {
		opts.DisplayName = toDisplayName(name)
	}

	def := EventDef{
		Schema:      "https://event-spec.io/schemas/event/v1",
		Name:        name,
		DisplayName: opts.DisplayName,
		Description: opts.Description,
		Version:     "1-0-0",
		Changelog:   "Initial version",
		Status:      opts.Status,
		Namespace:   namespace,
		Owner:       opts.Owner,
		Type:        opts.Type,
		EventName:   opts.DisplayName,
		Properties:  map[string]PropertyDef{},
	}

	return yaml.Marshal(&def)
}

// WriteScaffoldFile writes content to path, creating parent directories as needed.
// Returns an error if path already exists.
func WriteScaffoldFile(path string, content []byte) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("file already exists: %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create directories: %w", err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// toDisplayName converts a snake_case name to "Title Case" display name.
func toDisplayName(name string) string {
	words := strings.Split(name, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// WorkspaceScaffoldOpts configures ScaffoldWorkspace.
type WorkspaceScaffoldOpts struct {
	// Mode is the registry mode: local (the default), git or server.
	Mode string
	// Remote is the git clone URL, for git mode.
	Remote string
	// URL is the registry server's URL, for server mode.
	URL string
}

// ScaffoldWorkspace generates an event-spec.yaml for the workspace name, with the specs,
// sources and destinations dirs and a registry block for opts.Mode.
func ScaffoldWorkspace(name string, opts WorkspaceScaffoldOpts) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("a workspace name is required")
	}
	var registry string
	switch opts.Mode {
	case "", RegistryModeLocal:
		registry = "registry:\n  mode: local\n"
	case RegistryModeGit:
		if opts.Remote == "" {
			return nil, fmt.Errorf("a git registry needs the repository's clone URL")
		}
		registry = fmt.Sprintf("registry:\n  mode: git\n  remote: %s\n  branch: main\n", yamlString(opts.Remote))
	case RegistryModeServer:
		if opts.URL == "" {
			return nil, fmt.Errorf("a server registry needs the server's URL")
		}
		registry = fmt.Sprintf("registry:\n  mode: server\n  url: %s\n  api_key: \"${EVENT_SPEC_API_KEY}\"\n", yamlString(opts.URL))
	default:
		return nil, fmt.Errorf("unknown registry mode %q; use local, git or server", opts.Mode)
	}
	return []byte(fmt.Sprintf(`$schema: %q
version: 1
workspace: %s
%sspecs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
`, SchemaURL("workspace"), yamlString(name), registry)), nil
}

// SourceLanguages are the languages a source can generate code for.
var SourceLanguages = []string{"go", "typescript", "kotlin", "swift", "python"}

// ScaffoldSource generates a source file for name, generating language code for every event.
func ScaffoldSource(name, language string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("a source name is required")
	}
	if !slices.Contains(SourceLanguages, language) {
		return nil, fmt.Errorf("unknown language %q; use one of: %s", language, strings.Join(SourceLanguages, ", "))
	}
	return []byte(fmt.Sprintf(`$schema: %q
name: %s
language: %s
# The events this source tracks, as namespace/name patterns: ecommerce/** or auth/user_signed_up.
events:
  - "**"
output:
  path: ./generated
`, SchemaURL("source"), yamlString(name), language)), nil
}

// DestinationProviders are the providers ScaffoldDestination knows the config of.
var DestinationProviders = []string{
	"amplitude", "posthog", "mixpanel", "segment", "rudderstack", "ga4", "generic-http",
	"event-spec", "noop",
}

// destinationKeys are the config keys each provider needs, written as ${VAR} references so no
// secret lands in the file.
var destinationKeys = map[string][]string{
	"amplitude":    {"api_key"},
	"posthog":      {"api_key"},
	"mixpanel":     {"api_key"},
	"segment":      {"api_key"},
	"rudderstack":  {"api_key", "data_plane_url"},
	"ga4":          {"api_key", "measurement_id"},
	"generic-http": {"base_url"},
}

// ScaffoldDestination generates a destination file for name, with the config keys provider
// needs as ${VAR} references named after the provider and key, such as ${AMPLITUDE_API_KEY}.
func ScaffoldDestination(name, provider string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("a destination name is required")
	}
	if !slices.Contains(DestinationProviders, provider) {
		return nil, fmt.Errorf("unknown provider %q; use one of: %s", provider, strings.Join(DestinationProviders, ", "))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "$schema: %q\nname: %s\nprovider: %s\n", SchemaURL("destination"), yamlString(name), provider)
	if keys := destinationKeys[provider]; len(keys) > 0 {
		b.WriteString("config:\n")
		prefix := strings.ToUpper(strings.ReplaceAll(provider, "-", "_"))
		for _, k := range keys {
			fmt.Fprintf(&b, "  %s: \"${%s_%s}\"\n", k, prefix, strings.ToUpper(k))
		}
	}
	return []byte(b.String()), nil
}

// VersionBump names the part of a SchemaVer NextVersion increments.
type VersionBump string

// The parts of a SchemaVer.
const (
	BumpMajor VersionBump = "major"
	BumpMinor VersionBump = "minor"
	BumpPatch VersionBump = "patch"
)

// NextVersion returns the version after latest for bump, and the content of its version file:
// latest's YAML with the new version, status (draft when empty) and an empty changelog.
// Comments and key order are kept. Deprecating or deleting an event is a new version with
// that status, by the bump the status change needs: minor, or major for deleted.
func NextVersion(latest []byte, bump VersionBump, status EventStatus) (version string, content []byte, err error) {
	switch status {
	case "":
		status = StatusDraft
	case StatusDraft, StatusActive, StatusDeprecated, StatusDeleted:
	default:
		return "", nil, fmt.Errorf("unknown status %q; use draft, active, deprecated or deleted", status)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(latest, &doc); err != nil {
		return "", nil, fmt.Errorf("parse: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", nil, fmt.Errorf("not an event spec")
	}
	root := doc.Content[0]
	current := mappingValue(root, "version")
	if current == nil {
		return "", nil, fmt.Errorf("no version")
	}
	v, err := ParseSchemaVer(current.Value)
	if err != nil {
		return "", nil, err
	}
	switch bump {
	case BumpMajor:
		v = SchemaVer{Major: v.Major + 1}
	case BumpMinor, "":
		v = SchemaVer{Major: v.Major, Minor: v.Minor + 1}
	case BumpPatch:
		v = SchemaVer{Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}
	default:
		return "", nil, fmt.Errorf("unknown bump %q; use major, minor or patch", bump)
	}
	next := fmt.Sprintf("%d-%d-%d", v.Major, v.Minor, v.Patch)
	setMappingValue(root, "version", next)
	setMappingValue(root, "status", string(status))
	setMappingValue(root, "changelog", "")
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", nil, err
	}
	if err := enc.Close(); err != nil {
		return "", nil, err
	}
	return next, out.Bytes(), nil
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// setMappingValue sets key to the string value, adding the key at the end when m lacks it.
func setMappingValue(m *yaml.Node, key, value string) {
	if n := mappingValue(m, key); n != nil {
		n.Kind, n.Tag, n.Value, n.Style, n.Content = yaml.ScalarNode, "!!str", value, 0, nil
		if value == "" {
			n.Style = yaml.DoubleQuotedStyle
		}
		return
	}
	style := yaml.Style(0)
	if value == "" {
		style = yaml.DoubleQuotedStyle
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value, Style: style})
}

// yamlString is s as a YAML scalar: plain when that reads back as the same string, else quoted.
func yamlString(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Sprintf("%q", s)
	}
	return strings.TrimSuffix(string(out), "\n")
}
