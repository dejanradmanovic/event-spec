package lsp

import (
	"encoding/json"
	"strings"
)

// The catalog's custom methods.
const (
	// MethodCatalog is a request, with no params, for the workspace's Catalog.
	MethodCatalog = "event-spec/catalog"
	// MethodDocument is a request, with params {"uri"}, for the text of a read-only
	// event-spec: document; the result is {"text"}.
	MethodDocument = "event-spec/document"
	// MethodCatalogChanged is a notification, with no params, sent when the catalog may have
	// changed: a file saved, created or deleted, a scaffold, a pull or a publish.
	MethodCatalogChanged = "event-spec/catalogChanged"

	// CommandPull pulls the git registry's cache, as event-spec pull does.
	CommandPull = "event-spec.pull"
	// CommandPublish publishes event spec files to a server registry, as event-spec publish
	// does. Its arguments are the files' paths or URIs.
	CommandPublish = "event-spec.publish"
)

// DocumentScheme is the URI scheme of a read-only document for a registry item that has no
// file in the workspace: a git cache file, or a server copy.
const DocumentScheme = "event-spec"

// Catalog is what MethodCatalog returns: the workspace's events, sources and destinations,
// from whichever registry it uses.
type Catalog struct {
	Registry     CatalogRegistry      `json:"registry"`
	Events       []CatalogEvent       `json:"events"`
	Sources      []CatalogSource      `json:"sources"`
	Destinations []CatalogDestination `json:"destinations"`
}

// CatalogRegistry describes the registry the catalog comes from.
type CatalogRegistry struct {
	// Mode is local, git or server.
	Mode string `json:"mode"`
	// Remote and Ref are the git registry's; Commit is the cache's checked-out commit.
	Remote string `json:"remote,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
	// URL is the server registry's.
	URL string `json:"url,omitempty"`
	// Error is why the registry couldn't be read, such as a git cache not pulled yet or a
	// server that can't be reached. The catalog still lists the workspace's own files.
	Error string `json:"error,omitempty"`
}

// CatalogEvent is one event and every version of it, oldest first.
type CatalogEvent struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	// EventName is the latest version's event name, as providers receive it.
	EventName string           `json:"eventName,omitempty"`
	Versions  []CatalogVersion `json:"versions"`
	// Usage is, for each source that includes the event and whose language event-spec audit
	// scans, whether the source's code calls it. It is empty when no source does.
	Usage []CatalogUsage `json:"usage"`
}

// CatalogUsage is whether one source's code calls an event, as event-spec audit reports it.
type CatalogUsage struct {
	Source    string            `json:"source"`
	Used      bool              `json:"used"`
	Locations []CatalogLocation `json:"locations"`
}

// CatalogLocation is a call site.
type CatalogLocation struct {
	URI string `json:"uri"`
	// Line is 1-based.
	Line int `json:"line"`
}

// CatalogVersion is one version of an event.
type CatalogVersion struct {
	Version string `json:"version"`
	Status  string `json:"status"`
	// URI is the version's file, or an event-spec: document when it has no file.
	URI      string `json:"uri"`
	ReadOnly bool   `json:"readOnly"`
	// Published is set with a server registry: whether the server has this version. A
	// version only in the workspace's specs dir is not published yet.
	Published *bool `json:"published,omitempty"`
}

// CatalogSource is one source.
type CatalogSource struct {
	Name     string   `json:"name"`
	Language string   `json:"language"`
	Events   []string `json:"events"`
	URI      string   `json:"uri"`
	ReadOnly bool     `json:"readOnly"`
}

// CatalogDestination is one destination.
type CatalogDestination struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	URI      string `json:"uri"`
	ReadOnly bool   `json:"readOnly"`
}

type documentParams struct {
	URI string `json:"uri"`
}

func (s *Server) catalog() (any, error) {
	// A client reads the catalog on Refresh: what a server registry has may have changed with
	// no file changing here.
	s.forgetIndex()
	c, err := s.cfg.Catalog()
	if err != nil {
		return nil, &rpcError{Code: codeInternalError, Message: err.Error()}
	}
	return c, nil
}

func (s *Server) readDocument(raw json.RawMessage) (any, error) {
	var p documentParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	if !strings.HasPrefix(p.URI, DocumentScheme+":") {
		return nil, &rpcError{Code: codeInvalidParams, Message: "not an " + DocumentScheme + ": URI: " + p.URI}
	}
	text, err := s.cfg.Document(p.URI)
	if err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	return map[string]any{"text": text}, nil
}

// catalogChanged tells the client the catalog may have changed.
func (s *Server) catalogChanged() {
	s.forgetIndex()
	if s.cfg.Catalog != nil {
		_ = s.out.notify(MethodCatalogChanged, nil)
	}
}

// registryCommand runs pull or publish and reports its output.
func (s *Server) registryCommand(name string, run func() (string, error)) (any, error) {
	output, err := run()
	output = strings.TrimSpace(output)
	s.schedule()
	s.catalogChanged()
	if err != nil {
		message := name + ": " + err.Error()
		if output != "" {
			message = name + ": " + output + "\n" + err.Error()
		}
		_ = s.out.notify("window/showMessage", showMessageParams{Type: messageError, Message: message})
		return nil, &rpcError{Code: codeInvalidParams, Message: message}
	}
	_ = s.out.notify("window/showMessage", showMessageParams{Type: messageInfo, Message: name + ": " + output})
	return map[string]any{"output": output}, nil
}
