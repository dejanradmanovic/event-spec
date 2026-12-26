package lsp

import (
	"encoding/json"
	"strings"
	"unicode"
)

// Symbol kinds, from the protocol.
const (
	symbolModule  = 2
	symbolPackage = 4
	symbolEvent   = 24
)

type symbolInformation struct {
	Name          string   `json:"name"`
	Kind          int      `json:"kind"`
	Location      location `json:"location"`
	ContainerName string   `json:"containerName,omitempty"`
}

type location struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

type workspaceSymbolParams struct {
	Query string `json:"query"`
}

// workspaceSymbols are the workspace's event versions, newest first, its sources and its
// destinations, for an editor's symbol picker: each one whose name has the query's characters
// in order, as a picker matches. Only those with a file in the workspace are listed, since a
// symbol is opened at its file.
func (s *Server) workspaceSymbols(raw json.RawMessage) ([]symbolInformation, error) {
	var p workspaceSymbolParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
	}
	symbols := []symbolInformation{}
	c := s.index()
	if c == nil {
		return symbols, nil
	}
	add := func(name string, kind int, uri, container string) {
		if !strings.HasPrefix(uri, "file:") || !fuzzyMatch(name, p.Query) {
			return
		}
		symbols = append(symbols, symbolInformation{
			Name: name, Kind: kind, ContainerName: container, Location: location{URI: uri},
		})
	}
	for _, ev := range c.Events {
		id := ev.Namespace + "/" + ev.Name
		for i := len(ev.Versions) - 1; i >= 0; i-- {
			v := ev.Versions[i]
			container := "event"
			if v.Status != "" {
				container += ", " + v.Status
			}
			if ev.EventName != "" {
				container += ": " + ev.EventName
			}
			add(id+" "+v.Version, symbolEvent, v.URI, container)
		}
	}
	for _, src := range c.Sources {
		add(src.Name, symbolModule, src.URI, "source, "+src.Language)
	}
	for _, d := range c.Destinations {
		add(d.Name, symbolPackage, d.URI, "destination, "+d.Provider)
	}
	return symbols, nil
}

// fuzzyMatch reports whether name has the query's characters, other than spaces, in order,
// ignoring case.
func fuzzyMatch(name, query string) bool {
	rest := []rune(strings.ToLower(name))
	for _, q := range strings.ToLower(query) {
		if unicode.IsSpace(q) {
			continue
		}
		i := 0
		for i < len(rest) && rest[i] != q {
			i++
		}
		if i == len(rest) {
			return false
		}
		rest = rest[i+1:]
	}
	return true
}
