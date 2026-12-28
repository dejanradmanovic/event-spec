package lsp

import (
	"slices"
	"strings"

	"github.com/dejanradmanovic/event-spec/form"
)

// index is the workspace's events and destinations, for a form's choices. It is cached until
// a file changes or the client reads the catalog again, since a form is described again on
// every edit and, with a server registry, reading it is a request to the server. One read
// while the registry can't be reached isn't cached, so the next form tries again.
func (s *Server) index() *Catalog {
	if s.cfg.Index == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cachedIndex == nil {
		c, err := s.cfg.Index()
		if err != nil {
			return nil
		}
		if c.Registry.Error != "" {
			return &c
		}
		s.cachedIndex = &c
	}
	return s.cachedIndex
}

func (s *Server) forgetIndex() {
	s.mu.Lock()
	s.cachedIndex = nil
	s.mu.Unlock()
}

// names are what a source or an event spec can name from the workspace, for the form's
// choices and for completion.
type names struct {
	ids      []string            // event IDs, namespace/name
	globs    []string            // a glob per namespace, namespace/**
	versions map[string][]string // each event's versions, by ID
	dests    []string            // destination names
	// overrides are the keys provider_overrides takes: destination names, then the provider
	// types they use.
	overrides []string
}

func namesOf(c *Catalog) names {
	n := names{versions: map[string][]string{}}
	if c == nil {
		return n
	}
	for _, ev := range c.Events {
		id := ev.Namespace + "/" + ev.Name
		n.ids = append(n.ids, id)
		if g := ev.Namespace + "/**"; !slices.Contains(n.globs, g) {
			n.globs = append(n.globs, g)
		}
		for _, v := range ev.Versions {
			n.versions[id] = append(n.versions[id], v.Version)
		}
	}
	for _, d := range c.Destinations {
		n.dests = append(n.dests, d.Name)
	}
	n.overrides = slices.Clone(n.dests)
	for _, d := range c.Destinations {
		if d.Provider != "" && !slices.Contains(n.overrides, d.Provider) {
			n.overrides = append(n.overrides, d.Provider)
		}
	}
	return n
}

// eventsChoices are what a source's events list takes: every event, a namespace, or one event.
func (n names) eventsChoices() []string {
	return append(append([]string{"**"}, n.globs...), n.ids...)
}

// addChoices offers the workspace's events and destinations where a source or an event spec
// names them: a source's events, as event IDs and namespace globs; its version pins, by event
// and then by that event's versions; either's destinations; and an event's provider overrides,
// by destination or provider type and then, in each property map, by the event's properties.
// Each still takes any value.
func addChoices(kind string, fields []form.Field, c *Catalog) {
	if c == nil || kind != "source" && kind != "event" {
		return
	}
	n := namesOf(c)
	var properties []string
	for _, fld := range fields {
		if kind == "event" && fld.Key == "properties" && fld.Type == "map" {
			for _, e := range fld.Entries {
				properties = append(properties, e.Key)
			}
		}
	}
	for i := range fields {
		fld := &fields[i]
		switch {
		case fld.Key == "destinations" && fld.Type == "list":
			offerItems(fld, n.dests)
		case kind == "source" && fld.Key == "events" && fld.Type == "list":
			offerItems(fld, n.eventsChoices())
		case kind == "source" && fld.Key == "version_pinning" && fld.Type == "map":
			fld.Keys = n.ids
			for j := range fld.Entries {
				offer(&fld.Entries[j], n.versions[fld.Entries[j].Key])
			}
		case kind == "event" && fld.Key == "provider_overrides" && fld.Type == "map":
			fld.Keys = n.overrides
			for j := range fld.Entries {
				offerPropertyMap(&fld.Entries[j], properties)
			}
			if fld.Template != nil {
				offerPropertyMap(fld.Template, properties)
			}
		}
	}
}

// offerPropertyMap offers the event's properties as the keys of an override's property_map.
func offerPropertyMap(override *form.Field, properties []string) {
	for i := range override.Fields {
		if f := &override.Fields[i]; f.Key == "property_map" && f.Type == "map" {
			f.Keys = properties
		}
	}
}

func offerItems(fld *form.Field, values []string) {
	for i := range fld.Items {
		offer(&fld.Items[i], values)
	}
	if fld.Template != nil {
		offer(fld.Template, values)
	}
}

// offer makes a text setting a choice of values that also takes others.
func offer(fld *form.Field, values []string) {
	if fld.Type != "text" || len(values) == 0 {
		return
	}
	fld.Type, fld.Enum, fld.AllowOther = "enum", values, true
}

// workspaceCompletions are the workspace's names where the cursor is in a source or an event
// spec, as the form offers them: a list item of a source's events or of destinations, a key
// of a source's version_pinning or its value, a key of an event's provider_overrides, or a
// key of one of its property maps. keys says whether they are keys, which completion follows
// with ": ".
func (s *Server) workspaceCompletions(kind string, c cursor, lines []string) (values []string, keys bool) {
	if kind != "source" && kind != "event" {
		return nil, false
	}
	path := strings.Join(c.path, ".")
	item := c.inValue && c.key == "" && strings.HasSuffix(path, ".[]")
	unset := func(vs []string) []string {
		return slices.DeleteFunc(slices.Clone(vs), func(v string) bool { return c.siblings[v] })
	}
	switch {
	case item && path == "destinations.[]":
		return namesOf(s.index()).dests, false
	case kind == "source" && item && path == "events.[]":
		return namesOf(s.index()).eventsChoices(), false
	case kind == "source" && path == "version_pinning" && !c.inValue:
		return unset(namesOf(s.index()).ids), true
	case kind == "source" && path == "version_pinning" && c.inValue:
		return namesOf(s.index()).versions[c.key], false
	case kind == "event" && path == "provider_overrides" && !c.inValue:
		return unset(namesOf(s.index()).overrides), true
	case kind == "event" && len(c.path) == 3 && c.path[0] == "provider_overrides" &&
		c.path[2] == "property_map" && !c.inValue:
		return unset(topKeysUnder(lines, "properties")), true
	}
	return nil, false
}

// topKeysUnder are the keys of the mapping under a top-level key, such as an event's property
// names under properties.
func topKeysUnder(lines []string, top string) []string {
	var out []string
	in, childIndent := false, -1
	for _, l := range lines {
		l = strings.TrimRight(l, "\r")
		if blank(l) {
			continue
		}
		ind, isItem, _, rest := lineShape(l)
		key, hasKey := keyOf(rest)
		if ind == 0 {
			in = hasKey && key == top && !isItem
			continue
		}
		if !in || isItem || !hasKey {
			continue
		}
		if childIndent < 0 {
			childIndent = ind
		}
		if ind == childIndent {
			out = append(out, key)
		}
	}
	return out
}
