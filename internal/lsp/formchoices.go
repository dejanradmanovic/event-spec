package lsp

import "slices"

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

// addChoices offers the workspace's events and destinations where a source or an event spec
// names them: a source's events, as event IDs and namespace globs; its version pins, by event
// and then by that event's versions; and either's destinations. Each still takes any value.
func addChoices(kind string, fields []FormField, c *Catalog) {
	if c == nil || kind != "source" && kind != "event" {
		return
	}
	var ids, globs, dests []string
	versions := map[string][]string{}
	for _, ev := range c.Events {
		id := ev.Namespace + "/" + ev.Name
		ids = append(ids, id)
		if g := ev.Namespace + "/**"; !slices.Contains(globs, g) {
			globs = append(globs, g)
		}
		for _, v := range ev.Versions {
			versions[id] = append(versions[id], v.Version)
		}
	}
	for _, d := range c.Destinations {
		dests = append(dests, d.Name)
	}
	for i := range fields {
		fld := &fields[i]
		switch {
		case fld.Key == "destinations" && fld.Type == "list":
			offerItems(fld, dests)
		case kind == "source" && fld.Key == "events" && fld.Type == "list":
			offerItems(fld, append(append([]string{"**"}, globs...), ids...))
		case kind == "source" && fld.Key == "version_pinning" && fld.Type == "map":
			fld.Keys = ids
			for j := range fld.Entries {
				offer(&fld.Entries[j], versions[fld.Entries[j].Key])
			}
		}
	}
}

func offerItems(fld *FormField, values []string) {
	for i := range fld.Items {
		offer(&fld.Items[i], values)
	}
	if fld.Template != nil {
		offer(fld.Template, values)
	}
}

// offer makes a text setting a choice of values that also takes others.
func offer(fld *FormField, values []string) {
	if fld.Type != "text" || len(values) == 0 {
		return
	}
	fld.Type, fld.Enum, fld.AllowOther = "enum", values, true
}
