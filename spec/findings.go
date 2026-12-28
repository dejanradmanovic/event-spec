package spec

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Severity is how serious a [Finding] is.
type Severity string

const (
	// SeverityError fails validation.
	SeverityError Severity = "error"
	// SeverityWarning passes validation unless warnings are treated as errors (--strict).
	SeverityWarning Severity = "warning"
	// SeverityNote is information that never fails validation, such as a source staying on a
	// deprecated version while it migrates.
	SeverityNote Severity = "note"
)

// Finding is one problem [ValidateWorkspace] reports. Path is the file it is in, with forward
// slashes, when there is one; Line and Column are 1-based, and 0 when the position isn't known. Field is the
// dotted path of the setting it is about, such as "properties.currency.enum", when there is
// one.
type Finding struct {
	Severity Severity `json:"severity"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Field    string   `json:"field,omitempty"`
	Message  string   `json:"message"`

	text string // the finding as the text output writes it, after "<severity>: "
}

// String is the finding as `event-spec validate` writes it: the path, the field and the
// message, without the severity.
func (f Finding) String() string { return f.text }

// WorkspaceOptions says what [ValidateWorkspace] checks. An empty directory is not checked.
type WorkspaceOptions struct {
	// Config is the workspace config, checked when ConfigPath is set.
	Config     *WorkspaceConfig
	ConfigPath string

	SpecsDir        string
	SourcesDir      string
	DestinationsDir string

	// Published is what a server registry holds. Files can refer to it, and it is not checked
	// itself: a file of the workspace counts instead of the registry's copy.
	Published *Published

	// Incomplete is for when the registry couldn't be read. A reference to something that
	// isn't in the files is then not reported, since it may be in the registry.
	Incomplete bool

	// Overlay, when set, is read in place of the files on disk it holds.
	Overlay Overlay
}

// Published is every event version, source and destination that a registry holds.
type Published struct {
	Events       []EventDef
	Sources      []SourceDef
	Destinations []DestinationDef
}

// withPublished returns the workspace's definitions, and those published ones that have no
// file in the workspace.
func withPublished[T any](local []*T, published []T, id func(*T) string) []*T {
	have := make(map[string]bool, len(local))
	for _, def := range local {
		have[id(def)] = true
	}
	all := slices.Clone(local)
	for i := range published {
		if def := &published[i]; !have[id(def)] {
			all = append(all, def)
		}
	}
	return all
}

// Report is the result of [ValidateWorkspace]: every finding, in the order the checks ran,
// and what was checked.
type Report struct {
	Findings     []Finding
	EventSpecs   int
	Sources      int
	Destinations int
}

// Count returns the number of findings of severity s.
func (r Report) Count(s Severity) int {
	n := 0
	for _, f := range r.Findings {
		if f.Severity == s {
			n++
		}
	}
	return n
}

// ValidateWorkspace runs every check `event-spec validate` runs, and returns what they find:
// the workspace config, the event specs, the sources and their version pins, the
// destinations, and the references between them. The CLI and the language server both use
// it, so an editor reports what CI reports.
func ValidateWorkspace(opts WorkspaceOptions) Report {
	c := collector{lines: map[string]*yaml.Node{}, read: opts.Overlay.read}

	if opts.ConfigPath != "" && opts.Config != nil {
		for _, verr := range ValidateWorkspaceConfig(opts.Config, opts.ConfigPath) {
			c.validation(SeverityError, verr)
		}
	}

	var defs []*EventDef
	if opts.SpecsDir != "" {
		var walkErrs []error
		defs, walkErrs = walkEventDefs(c.read, opts.SpecsDir)
		c.errs(walkErrs)
		for _, def := range defs {
			for _, verr := range ValidateEventDef(def) {
				c.validation(SeverityError, verr)
			}
		}
	}

	published := opts.Published
	if published == nil {
		published = &Published{}
	}
	knownDefs := withPublished(defs, published.Events, func(d *EventDef) string {
		return d.Namespace + "/" + d.Name + "/" + d.Version
	})

	var srcDefs []*SourceDef
	if opts.SourcesDir != "" {
		var srcErrs []error
		srcDefs, srcErrs = walkSourceDefs(c.read, opts.SourcesDir)
		c.errs(srcErrs)
		for _, def := range srcDefs {
			for _, verr := range ValidateSourceDef(def) {
				c.validation(SeverityError, verr)
			}
		}
		pinErrs, pinWarns, pinNotes := checkPins(srcDefs, knownDefs)
		if opts.Incomplete {
			pinErrs = nil
		}
		for _, groups := range []struct {
			sev  Severity
			pins []pinFinding
		}{{SeverityError, pinErrs}, {SeverityNote, pinNotes}, {SeverityWarning, pinWarns}} {
			for _, p := range groups.pins {
				c.add(groups.sev, p.path, "version_pinning."+p.event, p.message,
					p.path+": "+p.message)
			}
		}
	}

	var dstDefs []*DestinationDef
	if opts.DestinationsDir != "" {
		var dstErrs []error
		dstDefs, dstErrs = walkDestinationDefs(c.read, opts.DestinationsDir)
		c.errs(dstErrs)
		for _, def := range dstDefs {
			for _, verr := range ValidateDestinationDef(def) {
				c.validation(SeverityError, verr)
			}
		}

		// The destination names, and every reference to them.
		nameErrs, nameWarns := CheckDestinationNames(dstDefs)
		refErrs := nameErrs
		if !opts.Incomplete {
			names := DestinationNameSet(withPublished(dstDefs, published.Destinations, func(d *DestinationDef) string { return d.Name }))
			senders := withPublished(srcDefs, published.Sources, func(d *SourceDef) string { return d.Name })
			for _, src := range srcDefs {
				refErrs = append(refErrs, CheckSourceDestinations(src, names)...)
			}
			for _, def := range defs {
				refErrs = append(refErrs, CheckEventDestinations(def, senders, names)...)
			}
		}
		for _, verr := range refErrs {
			c.validation(SeverityError, verr)
		}
		for _, verr := range nameWarns {
			c.validation(SeverityWarning, verr)
		}
	}

	return Report{
		Findings:     c.findings,
		EventSpecs:   len(defs),
		Sources:      len(srcDefs),
		Destinations: len(dstDefs),
	}
}

// CheckEventDef checks the text of one event spec on its own, as [ValidateWorkspace] checks a
// file, for text that isn't in a workspace. The event is nil when the text doesn't parse.
func CheckEventDef(data []byte) (*EventDef, []Finding) {
	const path = "event.yaml" // a name to find positions by; the findings don't have it
	c := collector{lines: map[string]*yaml.Node{}, read: func(string) ([]byte, error) { return data, nil }}
	def, err := ParseEventDefBytes(data, path)
	if err != nil {
		c.errs([]error{err})
	} else {
		for _, verr := range ValidateEventDef(def) {
			c.validation(SeverityError, verr)
		}
		def.SourcePath = ""
	}
	for i := range c.findings {
		c.findings[i].Path = ""
	}
	return def, c.findings
}

type collector struct {
	findings []Finding
	lines    map[string]*yaml.Node // parsed files, for positions; nil when a file can't be parsed
	read     readFunc
}

func (c *collector) add(sev Severity, path, field, message, text string) {
	f := Finding{Severity: sev, Path: filepath.ToSlash(path), Field: field, Message: message, text: text}
	if path != "" && field != "" {
		f.Line, f.Column = c.position(path, field)
	}
	c.findings = append(c.findings, f)
}

func (c *collector) validation(sev Severity, verr ValidationError) {
	c.add(sev, verr.File, verr.Field, verr.Message, verr.Error())
}

func (c *collector) errs(errs []error) {
	for _, err := range errs {
		var fe *FileError
		if errors.As(err, &fe) {
			c.findings = append(c.findings, Finding{
				Severity: SeverityError, Path: filepath.ToSlash(fe.Path), Line: fe.Line(),
				Message: fe.Err.Error(), text: err.Error(),
			})
			continue
		}
		c.findings = append(c.findings, Finding{Severity: SeverityError, Message: err.Error(), text: err.Error()})
	}
}

// position is where field is in the file at path: its key, or the item of a list. When the
// field isn't in the file, such as a required key that is missing, it is the closest setting
// above it that is; 0, 0 when there is none.
func (c *collector) position(path, field string) (line, column int) {
	root, seen := c.lines[path]
	if !seen {
		read := c.read
		if read == nil {
			read = Overlay(nil).read
		}
		root = parseNode(read, path)
		c.lines[path] = root
	}
	if root == nil {
		return 0, 0
	}
	node := root
	var at *yaml.Node
	segs := fieldSegments(field)
	for len(segs) > 0 {
		// A key can have dots in it, such as a property named "page.url".
		var next, pos *yaml.Node
		n := 0
		for next == nil && n < len(segs) {
			n++
			next, pos = child(node, strings.Join(segs[:n], "."))
		}
		if next == nil {
			break
		}
		node, at, segs = next, pos, segs[n:]
	}
	if at == nil {
		return 0, 0
	}
	return at.Line, at.Column
}

func parseNode(read readFunc, path string) *yaml.Node {
	data, err := read(path)
	if err != nil {
		return nil
	}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	return doc.Content[0]
}

var indexSuffix = regexp.MustCompile(`^(.*)\[(\d+)\]$`)

// fieldSegments splits a field such as "properties.tags.enum[2]" into its keys and indexes:
// "properties", "tags", "enum", "[2]".
func fieldSegments(field string) []string {
	var out []string
	for _, part := range strings.Split(field, ".") {
		var idx []string
		for {
			m := indexSuffix.FindStringSubmatch(part)
			if m == nil {
				break
			}
			idx = append([]string{"[" + m[2] + "]"}, idx...)
			part = m[1]
		}
		if part != "" {
			out = append(out, part)
		}
		out = append(out, idx...)
	}
	return out
}

// child is the value under seg in node, and the node whose position stands for it: the key of
// a mapping entry, or the item of a list.
func child(node *yaml.Node, seg string) (value, pos *yaml.Node) {
	if strings.HasPrefix(seg, "[") {
		i, err := strconv.Atoi(strings.Trim(seg, "[]"))
		if err != nil || node.Kind != yaml.SequenceNode || i < 0 || i >= len(node.Content) {
			return nil, nil
		}
		return node.Content[i], node.Content[i]
	}
	if node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == seg {
			return node.Content[i+1], node.Content[i]
		}
	}
	return nil, nil
}

type pinFinding struct {
	path, event, message string
}

// checkPins checks every source's version_pinning against the specs. Keeping deprecated and
// deleted versions in the plan is normal lifecycle, and so is a source staying on a
// deprecated version while it migrates: that gets a note naming the version to move to, and
// never fails. A pin to a deleted version is a warning, which --strict turns into a failure.
// A pin to a version no spec defines is an error, since generate would drop the event.
func checkPins(sources []*SourceDef, defs []*EventDef) (errs, warns, notes []pinFinding) {
	versions := map[string]map[string]*EventDef{}
	for _, def := range defs {
		key := def.Namespace + "/" + def.Name
		if versions[key] == nil {
			versions[key] = map[string]*EventDef{}
		}
		versions[key][def.Version] = def
	}

	for _, src := range sources {
		events := make([]string, 0, len(src.VersionPinning))
		for event := range src.VersionPinning {
			events = append(events, event)
		}
		sort.Strings(events)

		for _, event := range events {
			pinned := src.VersionPinning[event]
			def, ok := versions[event][pinned]
			switch {
			case !ok:
				errs = append(errs, pinFinding{src.SourcePath, event,
					fmt.Sprintf("pins %s %s, which no spec defines", event, pinned)})
			case def.Status == StatusDeprecated || def.Status == StatusDeleted:
				msg := fmt.Sprintf("pins %s %s, which is %s", event, pinned, def.Status)
				if latest := latestActive(versions[event]); latest != "" {
					msg += "; the latest active version is " + latest
				}
				if def.Status == StatusDeleted {
					warns = append(warns, pinFinding{src.SourcePath, event, msg})
				} else {
					notes = append(notes, pinFinding{src.SourcePath, event, msg})
				}
			}
		}
	}
	return errs, warns, notes
}

// latestActive returns the highest active version among an event's versions, or "" when
// none is active.
func latestActive(versions map[string]*EventDef) string {
	var best string
	var bestVer SchemaVer
	for v, def := range versions {
		if def.Status != StatusActive {
			continue
		}
		sv, err := ParseSchemaVer(v)
		if err != nil {
			continue
		}
		if best == "" || CompareSchemaVer(sv, bestVer) > 0 {
			best, bestVer = v, sv
		}
	}
	return best
}
