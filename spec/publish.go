package spec

import "fmt"

// CheckPublish applies the registry's versioning rule to publishing ev: every change is a
// new version. existing is the registry's copy of ev's version, and latest its highest
// version of the event; either is nil when the registry has none.
//
//   - When ev's version is already published, ev must match it: republishing an unchanged
//     version is allowed (and writes nothing), any change is an error.
//   - Otherwise ev must be newer than latest, by a bump at least as big as its changes
//     from latest require (see ValidateVersionBump).
//
// It returns the changes from the version ev is compared with. An error names the version
// to publish instead.
func CheckPublish(existing, latest, ev *EventDef) ([]Change, error) {
	if existing != nil {
		changes := Diff(existing, ev)
		if len(changes) == 0 {
			return nil, nil
		}
		return changes, fmt.Errorf("%s/%s@%s is already published and can't be changed; publish the change as a new version%s",
			ev.Namespace, ev.Name, ev.Version, suggestion(latest, ev))
	}
	if latest == nil {
		return nil, nil
	}
	changes := Diff(latest, ev)
	from, fromErr := ParseSchemaVer(latest.Version)
	to, toErr := ParseSchemaVer(ev.Version)
	if fromErr == nil && toErr == nil && CompareSchemaVer(to, from) <= 0 {
		return changes, fmt.Errorf("%s/%s@%s: a new version must be newer than the latest, %s%s",
			ev.Namespace, ev.Name, ev.Version, latest.Version, suggestion(latest, ev))
	}
	// ValidateVersionBump's error names the version to publish instead.
	if err := ValidateVersionBump(latest, ev, changes); err != nil {
		return changes, fmt.Errorf("%s/%s@%s: %w", ev.Namespace, ev.Name, ev.Version, err)
	}
	return changes, nil
}

// suggestion is " (suggested: <version>)": the smallest version after latest that covers
// ev's changes from it, or "" when latest is nil or its version doesn't parse.
func suggestion(latest, ev *EventDef) string {
	if latest == nil {
		return ""
	}
	v, err := ParseSchemaVer(latest.Version)
	if err != nil {
		return ""
	}
	return fmt.Sprintf(" (suggested: %s)", SuggestVersion(v, Diff(latest, ev)).Raw)
}
