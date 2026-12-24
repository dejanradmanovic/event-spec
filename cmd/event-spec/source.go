package main

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/dejanradmanovic/event-spec/spec"
)

// applySourceConfig filters defs by the event glob patterns declared in src,
// then deduplicates to one version per event (see selectVersions).
// When src is nil (no source arg given), only deduplication is applied.
func applySourceConfig(defs []*spec.EventDef, src *spec.SourceDef) []*spec.EventDef {
	filtered := defs
	if src != nil && len(src.Events) > 0 {
		filtered = nil
		for _, def := range defs {
			for _, pattern := range src.Events {
				if matchesEventPattern(pattern, def.Namespace, def.Name) {
					filtered = append(filtered, def)
					break
				}
			}
		}
	}

	var pinning map[string]string
	if src != nil {
		pinning = src.VersionPinning
	}
	return selectVersions(filtered, pinning)
}

// matchesEventPattern reports whether an event identified by namespace/name
// matches the given source event pattern. Supported forms:
//
//	"**"              — matches every event
//	"ecommerce/**"    — matches any event whose namespace is "ecommerce"
//	"ecommerce/*"     — single-level wildcard within the namespace segment
//	"auth/user_login" — exact namespace/name match
func matchesEventPattern(pattern, namespace, name string) bool {
	if pattern == "**" {
		return true
	}
	eventPath := namespace + "/" + name
	if pattern == eventPath {
		return true
	}
	// "ns/**" — match any event in that namespace (or nested namespace).
	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		return namespace == prefix || strings.HasPrefix(namespace, prefix+"/")
	}
	// Standard single-level glob via path.Match (uses forward-slash semantics).
	ok, err := path.Match(pattern, eventPath)
	return err == nil && ok
}

// selectVersions deduplicates defs to one EventDef per (namespace, name) pair, for
// generate and audit. When pinning maps "namespace/name" to a version string, that
// exact version is used, unless it is deleted: a deleted event is never generated or
// audited, so the event is left out (see deletedPins). Otherwise the version is picked
// by status, active over deprecated over draft, and then by the highest SchemaVer, so a
// draft of the next version does not replace the active one. Deleted versions are never
// picked.
func selectVersions(defs []*spec.EventDef, pinning map[string]string) []*spec.EventDef {
	return pickVersions(defs, pinning, codegenRank)
}

// catalogVersions deduplicates defs to one EventDef per event for the docs catalog. It
// picks as selectVersions does, but an event with only deleted versions keeps its latest
// one, so the catalog lists it with its deleted badge.
func catalogVersions(defs []*spec.EventDef) []*spec.EventDef {
	return pickVersions(defs, nil, func(s spec.EventStatus) int {
		if s == spec.StatusDeleted {
			return 1
		}
		return codegenRank(s) + 1
	})
}

// codegenRank orders the statuses selectVersions picks from, best first; 0 is never picked.
func codegenRank(s spec.EventStatus) int {
	switch s {
	case spec.StatusActive:
		return 3
	case spec.StatusDeprecated:
		return 2
	case spec.StatusDraft:
		return 1
	case spec.StatusDeleted:
		return 0
	}
	return 0
}

func pickVersions(defs []*spec.EventDef, pinning map[string]string, rank func(spec.EventStatus) int) []*spec.EventDef {
	type key struct{ ns, name string }
	groups := map[key][]*spec.EventDef{}
	// Preserve input order for deterministic output.
	var order []key
	for _, def := range defs {
		k := key{def.Namespace, def.Name}
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], def)
	}

	out := make([]*spec.EventDef, 0, len(order))
	for _, k := range order {
		versions := groups[k]
		eventKey := k.ns + "/" + k.name

		if pinnedVer, ok := pinning[eventKey]; ok {
			for _, def := range versions {
				if def.Version == pinnedVer && def.Status != spec.StatusDeleted {
					out = append(out, def)
					break
				}
			}
			continue
		}

		var best *spec.EventDef
		var bestVer spec.SchemaVer
		bestRank := 0
		for _, def := range versions {
			r := rank(def.Status)
			if r <= 0 {
				continue
			}
			sv, err := spec.ParseSchemaVer(def.Version)
			if err != nil {
				continue
			}
			if best == nil || r > bestRank || (r == bestRank && spec.CompareSchemaVer(sv, bestVer) > 0) {
				best, bestVer, bestRank = def, sv, r
			}
		}
		if best != nil {
			out = append(out, best)
		}
	}
	return out
}

// deletedPins returns a warning for each event src pins to a deleted version, which
// selectVersions leaves out.
func deletedPins(defs []*spec.EventDef, src *spec.SourceDef) []string {
	if src == nil {
		return nil
	}
	var warns []string
	for _, def := range defs {
		if def.Status != spec.StatusDeleted {
			continue
		}
		event := def.Namespace + "/" + def.Name
		if src.VersionPinning[event] == def.Version {
			warns = append(warns, fmt.Sprintf("source %s pins %s %s, which is deleted; it is left out", src.Name, event, def.Version))
		}
	}
	sort.Strings(warns)
	return warns
}
