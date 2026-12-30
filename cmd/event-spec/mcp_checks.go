package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dejanradmanovic/event-spec/codegen/audit"
	"github.com/dejanradmanovic/event-spec/internal/gitref"
	"github.com/dejanradmanovic/event-spec/spec"
)

type mcpSpecInput struct {
	Spec string `json:"spec" jsonschema:"the whole text of the event spec, as YAML"`
}

type mcpFinding struct {
	Severity string `json:"severity" jsonschema:"error, warning or note"`
	Line     int    `json:"line,omitempty"`
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

type mcpValidation struct {
	Valid    bool         `json:"valid"`
	Findings []mcpFinding `json:"findings"`
}

func mcpValidateSpec(_ context.Context, in mcpSpecInput) (mcpValidation, error) {
	w, err := readMCPSpecs()
	_, findings := checkSpecText(in.Spec, w)
	if err != nil {
		findings = append(findings, mcpFinding{Severity: string(spec.SeverityNote), Field: "destinations",
			Message: "not checked, because the registry can't be read: " + gitref.Redact(err.Error())})
	}
	return mcpValidation{Valid: !hasErrors(findings), Findings: findings}, nil
}

func hasErrors(findings []mcpFinding) bool {
	return slices.ContainsFunc(findings, func(f mcpFinding) bool { return f.Severity == string(spec.SeverityError) })
}

// namespacePart is a folder of a namespace. It has to be a safe name on every system.
var namespacePart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// checkSpecText checks the text of an event spec, on its own and, if w isn't nil, against the
// destinations that there are. The event is nil when the text doesn't parse.
func checkSpecText(text string, w *mcpSpecs) (*spec.EventDef, []mcpFinding) {
	def, found := spec.CheckEventDef([]byte(text))
	findings := []mcpFinding{}
	for _, f := range found {
		findings = append(findings, mcpFinding{string(f.Severity), f.Line, f.Field, f.Message})
	}
	if def == nil {
		return nil, findings
	}
	add := func(field, format string, args ...any) {
		findings = append(findings, mcpFinding{Severity: string(spec.SeverityError), Field: field, Message: fmt.Sprintf(format, args...)})
	}
	// A file without it, or with another kind's, isn't read as an event spec.
	if def.Schema == "" || slices.ContainsFunc(spec.SchemaKinds, func(kind string) bool {
		return kind != "event" && def.Schema == spec.SchemaURL(kind)
	}) {
		add("$schema", "must be %s", spec.SchemaURL("event"))
	}
	for part := range strings.SplitSeq(def.Namespace, "/") {
		if def.Namespace != "" && !namespacePart.MatchString(part) {
			add("namespace", "invalid value %q; use letters, digits, underscores and hyphens, with a slash between levels", def.Namespace)
			break
		}
	}
	if w == nil {
		return def, findings
	}
	sources, _, srcErr := w.sources()
	dests, _, dstErr := w.destinations()
	if srcErr == nil && dstErr == nil {
		for _, verr := range spec.CheckEventDestinations(def, sources, spec.DestinationNameSet(dests)) {
			add(verr.Field, "%s", verr.Message)
		}
	}
	return def, findings
}

type mcpDiffInput struct {
	Event string `json:"event,omitempty" jsonschema:"namespace/name. Not needed with spec, which names its event"`
	From  string `json:"from,omitempty" jsonschema:"the older version. Without it, the one before to, or the latest one with spec"`
	To    string `json:"to,omitempty" jsonschema:"the newer version. Without it, the latest one"`
	Spec  string `json:"spec,omitempty" jsonschema:"the text of a new version that isn't saved yet, as YAML, to compare instead of to"`
}

type mcpChange struct {
	Change   string `json:"change"`
	Property string `json:"property,omitempty"`
	Breaking bool   `json:"breaking"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
}

type mcpDiff struct {
	Event           string      `json:"event"`
	From            string      `json:"from,omitempty" jsonschema:"not set for the first version of an event"`
	To              string      `json:"to"`
	Breaking        bool        `json:"breaking" jsonschema:"whether a change breaks code or reports that use the event"`
	Changes         []mcpChange `json:"changes"`
	RequiredVersion string      `json:"required_version,omitempty" jsonschema:"the smallest version number that fits these changes"`
	VersionOK       bool        `json:"version_ok" jsonschema:"whether the version number of to is allowed"`
	Problem         string      `json:"problem,omitempty"`
}

func mcpDiffEvent(_ context.Context, in mcpDiffInput) (mcpDiff, error) {
	w, err := readMCPSpecs()
	if err != nil {
		return mcpDiff{}, err
	}
	if in.Spec != "" {
		if in.To != "" {
			return mcpDiff{}, errors.New("give either to or spec")
		}
		def, findings := checkSpecText(in.Spec, nil)
		if hasErrors(findings) {
			return mcpDiff{}, findingsError(findings)
		}
		if in.Event != "" && in.Event != def.Namespace+"/"+def.Name {
			return mcpDiff{}, fmt.Errorf("spec is of %s/%s, not of %s", def.Namespace, def.Name, in.Event)
		}
		if in.From == "" {
			return w.diffNew(def), nil
		}
		_, from, err := w.findVersion(def.Namespace+"/"+def.Name, in.From)
		if err != nil {
			return mcpDiff{}, err
		}
		return diffOf(from, def, nil), nil
	}

	e, err := w.find(in.Event)
	if err != nil {
		return mcpDiff{}, err
	}
	to := e.latest()
	if in.To != "" {
		if _, to, err = w.findVersion(e.key, in.To); err != nil {
			return mcpDiff{}, err
		}
	}
	if in.From != "" {
		_, from, err := w.findVersion(e.key, in.From)
		if err != nil {
			return mcpDiff{}, err
		}
		return diffOf(from, to, nil), nil
	}
	i := slices.IndexFunc(e.versions, func(v mcpVersion) bool { return v.def == to })
	if i < 1 {
		return mcpDiff{}, fmt.Errorf("%s has no version before %s", e.key, to.Version)
	}
	return diffOf(e.versions[i-1].def, to, nil), nil
}

// diffNew compares def with the latest version of its event, and checks that it can be added.
func (w *mcpSpecs) diffNew(def *spec.EventDef) mcpDiff {
	i := slices.IndexFunc(w.events, func(e *mcpEvent) bool { return e.key == def.Namespace+"/"+def.Name })
	if i < 0 {
		return mcpDiff{Event: def.Namespace + "/" + def.Name, To: def.Version, Changes: []mcpChange{}, VersionOK: true}
	}
	e := w.events[i]
	_, err := spec.CheckPublish(nil, e.latest(), def)
	if _, exists := e.version(def.Version); exists {
		err = fmt.Errorf("%s has a version %s already, and versions are never changed", e.key, def.Version)
	}
	return diffOf(e.latest(), def, err)
}

func diffOf(from, to *spec.EventDef, problem error) mcpDiff {
	r := buildDiffResult(from, to)
	problem = cmp.Or(problem, r.BumpErr)
	d := mcpDiff{
		Event: r.Namespace + "/" + r.Name, From: r.FromVersion, To: r.ToVersion, Changes: []mcpChange{},
		VersionOK: problem == nil,
	}
	if len(r.Changes) > 0 {
		d.RequiredVersion = r.Suggested.Raw
	}
	if problem != nil {
		d.Problem = problem.Error()
	}
	for _, c := range r.Changes {
		d.Changes = append(d.Changes, mcpChange{string(c.Kind), c.Property, c.Breaking, c.From, c.To})
		d.Breaking = d.Breaking || c.Breaking
	}
	return d
}

func findingsError(findings []mcpFinding) error {
	var b strings.Builder
	b.WriteString("the spec has errors:")
	for _, f := range findings {
		if f.Severity != string(spec.SeverityError) {
			continue
		}
		b.WriteString("\n- ")
		if f.Line > 0 {
			fmt.Fprintf(&b, "line %d: ", f.Line)
		}
		if f.Field != "" {
			b.WriteString(f.Field + ": ")
		}
		b.WriteString(f.Message)
	}
	return errors.New(b.String())
}

type mcpCheckInput struct {
	Event      string         `json:"event" jsonschema:"namespace/name, or the name that is sent"`
	Version    string         `json:"version,omitempty" jsonschema:"such as 1-0-0. Without it, the version that code is generated for"`
	Properties map[string]any `json:"properties,omitempty" jsonschema:"the properties of the example event, by the names in the spec"`
}

type mcpViolation struct {
	Property string `json:"property,omitempty"`
	Message  string `json:"message"`
}

type mcpCheck struct {
	Event    string         `json:"event"`
	Version  string         `json:"version"`
	Valid    bool           `json:"valid" jsonschema:"whether the example matches the spec"`
	Rejected bool           `json:"rejected" jsonschema:"whether it would be rejected where events are validated"`
	Problems []mcpViolation `json:"problems"`
	Notes    []string       `json:"notes,omitempty"`
}

func mcpCheckEvent(_ context.Context, in mcpCheckInput) (mcpCheck, error) {
	w, err := readMCPSpecs()
	if err != nil {
		return mcpCheck{}, err
	}
	e, def, err := w.findVersion(in.Event, in.Version)
	if err != nil {
		return mcpCheck{}, err
	}
	c := mcpCheck{Event: e.key, Version: def.Version, Problems: []mcpViolation{}}
	if in.Properties == nil {
		in.Properties = map[string]any{}
	}
	for _, v := range spec.ValidateEventPayload(def, in.Properties) {
		c.Problems = append(c.Problems, mcpViolation{strings.TrimPrefix(v.Field, "/"), v.Message})
	}
	c.Valid = len(c.Problems) == 0
	c.Rejected = !c.Valid
	if c.Rejected && def.ValidationPolicy() == spec.ValidationWarn {
		c.Rejected = false
		c.Notes = append(c.Notes, "the spec's hooks.validation.mode is warn, so it is sent, with a warning in the log")
	}
	switch def.Status {
	case spec.StatusActive:
	case spec.StatusDeleted:
		c.Rejected = true
		c.Notes = append(c.Notes, "the event is deleted, so it is always rejected")
	case spec.StatusDraft:
		c.Notes = append(c.Notes, "the event is a draft: its wrapper sends nothing, unless the client allows drafts")
	case spec.StatusDeprecated:
		c.Notes = append(c.Notes, "the event is deprecated: don't use it in new code")
	}
	if len(def.ContextProperties) > 0 {
		c.Notes = append(c.Notes, "it also needs these from the context, which aren't checked here: "+strings.Join(def.ContextProperties, ", "))
	}
	return c, nil
}

type mcpAuditInput struct {
	Source string `json:"source" jsonschema:"the name of the source, as in list_sources"`
	Show   string `json:"show,omitempty" jsonschema:"only one kind of event: used, unused or rogue. Without it, all of them"`
	mcpPage
}

type mcpAuditItem struct {
	Result    string   `json:"result" jsonschema:"used: its wrapper is called. unused: it isn't. rogue: sent by name, without the wrapper"`
	Event     string   `json:"event" jsonschema:"namespace/name, or for a rogue event the name in the code"`
	Version   string   `json:"version,omitempty"`
	Required  bool     `json:"required,omitempty" jsonschema:"the spec says that this event has to be used"`
	Calls     int      `json:"calls,omitempty"`
	Locations []string `json:"locations,omitempty" jsonschema:"the first calls, as file:line"`
}

type mcpAuditReport struct {
	Source       string         `json:"source"`
	Language     string         `json:"language"`
	Path         string         `json:"path" jsonschema:"the folder that was scanned"`
	ScannedFiles int            `json:"scanned_files"`
	Used         int            `json:"used"`
	Unused       int            `json:"unused"`
	Rogue        int            `json:"rogue"`
	CoveragePct  float64        `json:"coverage_pct"`
	Events       []mcpAuditItem `json:"events"`
	NextCursor   string         `json:"next_cursor,omitempty" jsonschema:"set if there are more: pass it as cursor"`
	Warnings     []string       `json:"warnings,omitempty"`
}

// mcpMaxLocations is how many calls of an event audit names.
const mcpMaxLocations = 10

func mcpAudit(_ context.Context, in mcpAuditInput) (mcpAuditReport, error) {
	if !slices.Contains([]string{"", "used", "unused", "rogue"}, in.Show) {
		return mcpAuditReport{}, fmt.Errorf("no kind %q; use used, unused or rogue", in.Show)
	}
	w, err := readMCPSpecs()
	if err != nil {
		return mcpAuditReport{}, err
	}
	sources, _, err := w.sources()
	if err != nil {
		return mcpAuditReport{}, err
	}
	src, err := findSource(sources, in.Source)
	if err != nil {
		return mcpAuditReport{}, err
	}
	var all []*spec.EventDef
	for _, e := range w.events {
		all = append(all, e.defs()...)
	}
	defs := applySourceConfig(all, src)
	if len(defs) == 0 {
		return mcpAuditReport{}, fmt.Errorf("source %s includes no events", src.Name)
	}
	scanner, err := audit.NewScanner(src.Language)
	if err != nil {
		return mcpAuditReport{}, err
	}
	path := cmp.Or(src.Audit.Path, w.cfg.Audit.Path, ".")
	result, err := scanner.ScanDir(path)
	if err != nil {
		return mcpAuditReport{}, fmt.Errorf("scan %s: %w", path, err)
	}
	report := audit.BuildReport(src.Name, src.Language, defs, result)

	var items []mcpAuditItem
	add := func(item mcpAuditItem, calls []audit.Location) {
		if in.Show != "" && in.Show != item.Result {
			return
		}
		item.Calls = len(calls)
		for _, l := range calls[:min(len(calls), mcpMaxLocations)] {
			item.Locations = append(item.Locations, fmt.Sprintf("%s:%d", mcpPath(l.File), l.Line))
		}
		items = append(items, item)
	}
	for _, u := range report.Used {
		add(mcpAuditItem{Result: "used", Event: u.EventKey, Version: u.Version}, u.Locations)
	}
	for _, u := range report.Unused {
		add(mcpAuditItem{Result: "unused", Event: u.EventKey, Version: u.Version, Required: u.Required}, nil)
	}
	for _, r := range report.Rogue {
		add(mcpAuditItem{Result: "rogue", Event: r.EventName}, r.Locations)
	}
	key := func(i mcpAuditItem) string { return i.Result + ":" + i.Event }
	slices.SortFunc(items, func(a, b mcpAuditItem) int { return strings.Compare(key(a), key(b)) })
	page, next := pageOf(items, in.mcpPage, key)
	return mcpAuditReport{
		Source: src.Name, Language: src.Language, Path: mcpPath(path), ScannedFiles: report.ScannedFiles,
		Used: len(report.Used), Unused: len(report.Unused), Rogue: len(report.Rogue), CoveragePct: report.CoveragePct,
		Events: page, NextCursor: next, Warnings: deletedPins(all, src),
	}, nil
}

type mcpCreated struct {
	Event   string       `json:"event"`
	Version string       `json:"version"`
	File    string       `json:"file"`
	Diff    *mcpDiff     `json:"diff,omitempty" jsonschema:"what changed from the version before; not set for a new event"`
	Notes   []mcpFinding `json:"notes,omitempty" jsonschema:"warnings about the spec"`
	Next    string       `json:"next"`
}

func mcpCreateEventVersion(_ context.Context, in mcpSpecInput) (mcpCreated, error) {
	publishedSpecs.forget() // The version must not be on the server yet.
	w, err := readMCPSpecs()
	if err != nil {
		return mcpCreated{}, err
	}
	def, findings := checkSpecText(in.Spec, w)
	if hasErrors(findings) {
		return mcpCreated{}, findingsError(findings)
	}
	diff := w.diffNew(def)
	if !diff.VersionOK {
		return mcpCreated{}, errors.New(diff.Problem)
	}
	wsDir, err := os.Getwd()
	if err != nil {
		return mcpCreated{}, err
	}
	specsDir, err := resolveNewSpecsDir(w.cfg, wsDir)
	if err != nil {
		return mcpCreated{}, err
	}
	rel := filepath.Join(filepath.FromSlash(def.Namespace), def.Name, def.Version+".yaml")
	if err := writeInside(specsDir, rel, []byte(in.Spec)); err != nil {
		return mcpCreated{}, err
	}
	created := mcpCreated{
		Event: diff.Event, Version: def.Version, File: mcpPath(filepath.Join(specsDir, rel)), Notes: findings,
		Next: "Ask the user to review the file.",
	}
	if diff.From != "" {
		created.Diff = &diff
	}
	switch w.cfg.Registry.Mode {
	case spec.RegistryModeGit:
		created.Next += " It is in the local copy of the specs repository, and it is published by committing it there."
	case spec.RegistryModeServer:
		created.Next += " They or CI publish it with: event-spec publish " + created.File
	}
	return created, nil
}

// writeInside writes a new file at rel in dir. It never leaves dir, not through a symbolic link
// either, and never changes a file that exists.
func writeInside(dir, rel string, content []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		return fmt.Errorf("create the folder of %s: %w", filepath.ToSlash(rel), err)
	}
	f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s exists already, and versions are never changed", filepath.ToSlash(rel))
	}
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Close())
}
