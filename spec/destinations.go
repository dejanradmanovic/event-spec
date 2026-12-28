package spec

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// MatchesEventPattern reports whether the event namespace/name matches a source's event
// pattern. Supported forms:
//
//	"**"              every event
//	"ecommerce/**"    every event in the ecommerce namespace, or a namespace under it
//	"shop*/**"        the same for every namespace the glob matches; "**/**" is every event
//	"ecommerce/*"     a single-level glob, as path.Match
//	"auth/user_login" exactly that event
func MatchesEventPattern(pattern, namespace, name string) bool {
	if pattern == "**" {
		return true
	}
	eventPath := namespace + "/" + name
	if pattern == eventPath {
		return true
	}
	if prefix, ok := strings.CutSuffix(pattern, "/**"); ok {
		return prefix == "**" || inNamespace(prefix, namespace)
	}
	ok, err := path.Match(pattern, eventPath)
	return err == nil && ok
}

// inNamespace reports whether the glob matches the namespace or one it is under.
func inNamespace(glob, namespace string) bool {
	for {
		if ok, err := path.Match(glob, namespace); glob == namespace || err == nil && ok {
			return true
		}
		i := strings.LastIndex(namespace, "/")
		if i < 0 {
			return false
		}
		namespace = namespace[:i]
	}
}

// SourceSendsEvent reports whether any of a source's event patterns matches the event.
func SourceSendsEvent(src *SourceDef, namespace, name string) bool {
	for _, p := range src.Events {
		if MatchesEventPattern(p, namespace, name) {
			return true
		}
	}
	return false
}

// CheckDestinationNames checks the destinations themselves: two with the same name are an
// error, and a file whose name differs from its destination's name is a warning.
func CheckDestinationNames(dests []*DestinationDef) (errs, warns []ValidationError) {
	seen := map[string]string{}
	for _, d := range dests {
		if d.Name == "" {
			continue
		}
		if first, ok := seen[d.Name]; ok {
			errs = append(errs, ValidationError{File: d.SourcePath, Field: "name",
				Message: fmt.Sprintf("destination %q is also defined in %s", d.Name, first)})
		} else {
			seen[d.Name] = d.SourcePath
		}
		if d.SourcePath == "" {
			continue
		}
		base := strings.TrimSuffix(filepath.Base(d.SourcePath), filepath.Ext(d.SourcePath))
		if base != d.Name {
			warns = append(warns, ValidationError{File: d.SourcePath, Field: "name",
				Message: fmt.Sprintf("destination %q is in %s; name the file %s.yaml", d.Name, filepath.Base(d.SourcePath), d.Name)})
		}
	}
	return errs, warns
}

// CheckSourceDestinations reports each name in a source's destinations that no destination
// in names has.
func CheckSourceDestinations(src *SourceDef, names map[string]bool) []ValidationError {
	var errs []ValidationError
	for _, n := range src.Destinations {
		if !names[n] {
			errs = append(errs, ValidationError{File: src.SourcePath, Field: "destinations",
				Message: fmt.Sprintf("no destination is named %q", n)})
		}
	}
	return errs
}

// CheckEventDestinations reports each name in an event's destinations that none of the
// sources sending it lists. An event no source sends, or whose sources list no destinations,
// is checked against names, every destination's name, instead. With nothing to check
// against, nothing is reported.
func CheckEventDestinations(ev *EventDef, sources []*SourceDef, names map[string]bool) []ValidationError {
	if len(ev.Destinations) == 0 {
		return nil
	}
	allowed := map[string]bool{}
	var senders []string
	for _, src := range sources {
		if len(src.Destinations) == 0 || !SourceSendsEvent(src, ev.Namespace, ev.Name) {
			continue
		}
		senders = append(senders, src.Name)
		for _, n := range src.Destinations {
			allowed[n] = true
		}
	}
	if len(senders) == 0 {
		allowed = names
	}
	if len(allowed) == 0 {
		return nil
	}
	sort.Strings(senders)
	var errs []ValidationError
	for _, n := range ev.Destinations {
		if allowed[n] {
			continue
		}
		msg := fmt.Sprintf("no destination is named %q", n)
		if len(senders) > 0 {
			msg = fmt.Sprintf("%q is not a destination of any source that sends this event (%s)", n, strings.Join(senders, ", "))
		}
		errs = append(errs, ValidationError{File: ev.SourcePath, Field: "destinations", Message: msg})
	}
	return errs
}

// DestinationNameSet returns the set of the destinations' names.
func DestinationNameSet(dests []*DestinationDef) map[string]bool {
	names := make(map[string]bool, len(dests))
	for _, d := range dests {
		if d.Name != "" {
			names[d.Name] = true
		}
	}
	return names
}
