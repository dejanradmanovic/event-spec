package lsp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dejanradmanovic/event-spec/internal/specschema"
	"github.com/dejanradmanovic/event-spec/spec"
)

// A client that turns on initializationOptions.codeActions runs the server's commands as code
// actions: Validate and Generate on every workspace file, a source's own Validate and
// Generate, and an event spec's next versions and, with a server registry, Publish. The
// server then opens a file a command writes, with window/showDocument when the client
// supports it, since such a client does nothing with a command's result.

type codeActionParams struct {
	TextDocument textDocumentIdentifier `json:"textDocument"`
}

type command struct {
	Title     string `json:"title"`
	Command   string `json:"command"`
	Arguments []any  `json:"arguments,omitempty"`
}

type codeAction struct {
	Title   string  `json:"title"`
	Kind    string  `json:"kind"`
	Command command `json:"command"`
}

// codeActionKind is the kind of every action: a source action, which applies to the whole
// file rather than to a selection.
const codeActionKind = "source"

func (s *Server) codeActions(raw json.RawMessage) ([]codeAction, error) {
	actions := []codeAction{}
	s.mu.Lock()
	enabled, opts := s.codeActionsOn, s.opts
	s.mu.Unlock()
	if !enabled {
		return actions, nil
	}
	var p codeActionParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	path, text, ok := s.document(p.TextDocument.URI)
	if !ok {
		return actions, nil
	}
	top := specschema.TopScalars(strings.Split(text, "\n"))
	kind := s.kindOf(path, top)
	if kind == "" {
		return actions, nil
	}
	add := func(title, name string, args ...any) {
		actions = append(actions, codeAction{
			Title: title, Kind: codeActionKind,
			Command: command{Title: title, Command: name, Arguments: args},
		})
	}
	mode := spec.RegistryModeLocal
	if opts.Config != nil && opts.Config.Registry.Mode != "" {
		mode = opts.Config.Registry.Mode
	}

	switch kind {
	case "source":
		if name := top["name"]; name != "" {
			add(fmt.Sprintf("Event Spec: Validate the source %s", name), CommandValidate, name)
			if s.cfg.Generate != nil {
				add(fmt.Sprintf("Event Spec: Generate the source %s", name), CommandGenerate, name)
			}
		}
	case "event":
		if s.cfg.Scaffold != nil && mode != spec.RegistryModeServer {
			for _, bump := range []spec.VersionBump{spec.BumpMinor, spec.BumpMajor, spec.BumpPatch} {
				add(fmt.Sprintf("Event Spec: New %s version of this event", bump), CommandNewVersion,
					map[string]any{"file": p.TextDocument.URI, "bump": string(bump)})
			}
		}
		if s.cfg.Publish != nil && mode == spec.RegistryModeServer {
			add("Event Spec: Publish this event spec", CommandPublish, p.TextDocument.URI)
		}
	}
	add("Event Spec: Validate the workspace", CommandValidate)
	if s.cfg.Generate != nil {
		add("Event Spec: Generate every source", CommandGenerate)
	}
	if s.cfg.Pull != nil && mode == spec.RegistryModeGit {
		add("Event Spec: Pull the git registry", CommandPull)
	}
	return actions, nil
}

// showDocument asks the client to open the file at uri, when it runs commands as code actions
// and can open one.
func (s *Server) showDocument(uri string) {
	s.mu.Lock()
	show := s.codeActionsOn && s.canShowDocument
	s.mu.Unlock()
	if show {
		_ = s.out.request("window/showDocument", map[string]any{"uri": uri, "takeFocus": true})
	}
}

// waiting reports whether the server waits for a workspace, with
// initializationOptions.requireWorkspace, and so answers method with nothing. It follows the
// open files meanwhile, and looks for the workspace again when a file is opened or saved, or
// files change: then it stops waiting and validates.
func (s *Server) waiting(method string) bool {
	s.mu.Lock()
	idle := s.idle
	s.mu.Unlock()
	if !idle {
		return false
	}
	switch method {
	case "initialize", "shutdown":
		return false
	case "textDocument/didOpen", "textDocument/didSave", "workspace/didChangeWatchedFiles":
		return !s.wake()
	case "textDocument/didChange", "textDocument/didClose":
		return false
	}
	return true
}

// wake stops the server waiting when the folder it works on has a workspace now.
func (s *Server) wake() bool {
	if s.cfg.Workspace == nil {
		return false
	}
	opts, _ := s.cfg.Workspace(nil)
	if opts.ConfigPath == "" {
		return false
	}
	s.mu.Lock()
	s.idle, s.opts = false, opts
	s.mu.Unlock()
	s.schedule()
	return true
}

// idleAnswer is what a waiting server answers a request with: no completions, and nothing
// else.
func idleAnswer(method string) any {
	switch method {
	case "textDocument/completion":
		return completionList{Items: []completionItem{}}
	case "textDocument/codeAction":
		return []codeAction{}
	}
	return nil
}
