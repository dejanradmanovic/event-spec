package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/dejanradmanovic/event-spec/spec"
)

// Commands the server runs through workspace/executeCommand.
const (
	CommandValidate = "event-spec.validate"
	CommandGenerate = "event-spec.generate"

	// The scaffolding commands. Each takes one object argument, of string values, writes a
	// file and returns {"path", "uri"} for the client to open. See Config.Scaffold.
	CommandInit           = "event-spec.init"
	CommandNewEvent       = "event-spec.new.event"
	CommandNewSource      = "event-spec.new.source"
	CommandNewDestination = "event-spec.new.destination"
	CommandNewVersion     = "event-spec.new.version"
)

// ScaffoldCommands are the scaffolding commands, in the order the server lists them.
var ScaffoldCommands = []string{CommandInit, CommandNewEvent, CommandNewSource, CommandNewDestination, CommandNewVersion}

// Config is what the server needs from the CLI.
type Config struct {
	// Version is reported to the client as the server's version.
	Version string
	// Open is called once, on initialize, with the directory the client opened. event-spec
	// lsp changes to the workspace that holds it.
	Open func(root string) error
	// Workspace returns what event-spec validate checks, with absolute paths, reading the
	// workspace config from overlay when it holds it. An error is shown to the user, and the
	// options it returns are still used.
	Workspace func(overlay spec.Overlay) (spec.WorkspaceOptions, error)
	// Registry returns what the workspace's server registry holds, or nil when it has none. It
	// is asked on every check, so it has to remember its answer. An error is shown to the user,
	// and the files are checked without it.
	Registry func(cfg *spec.WorkspaceConfig) (*spec.Published, error)
	// Generate runs event-spec generate for the sources named, or every source when none are,
	// and returns what it printed.
	Generate func(sources []string) (string, error)
	// Scaffold runs one of ScaffoldCommands with the client's arguments and returns the path
	// of the file it wrote.
	Scaffold func(command string, args map[string]string) (string, error)
	// Catalog returns the workspace's events, sources and destinations, for MethodCatalog.
	Catalog func() (Catalog, error)
	// Index returns the workspace's events, with their versions, and its sources and
	// destinations, as Catalog does but without usage, which is slower to find. A form offers
	// them as choices. Nil: it offers none.
	Index func() (Catalog, error)
	// Document returns the text of a read-only event-spec: document, for MethodDocument.
	Document func(uri string) (string, error)
	// Pull runs event-spec pull and returns what it printed.
	Pull func() (string, error)
	// Publish runs event-spec publish on files and returns what it printed.
	Publish func(files []string) (string, error)
	// Published reports whether the event spec version in the file at path, with content, is
	// published, so a form doesn't edit it. Nil: none is.
	Published func(path string, content []byte) (bool, error)
	// Debounce is how long after the last change diagnostics are computed. Default: 300ms.
	Debounce time.Duration
}

type document struct {
	uri  string
	text string
}

// Server is one language server session.
type Server struct {
	cfg Config
	out *writer

	mu          sync.Mutex
	docs        map[string]*document // by clean path
	opts        spec.WorkspaceOptions
	published   map[string]bool // URIs that have diagnostics
	timer       *time.Timer
	initialized bool
	shutdown    bool
	lastErr     string // the last workspace error shown, so it is shown once
	cachedIndex *Catalog
	// idle: the server waits for a workspace. See waiting.
	idle bool
	// codeActionsOn: the client runs commands as code actions. See codeActions.
	codeActionsOn   bool
	canShowDocument bool

	validating sync.Mutex
}

// Serve runs the server on r and w until the client sends exit, or r ends.
func Serve(r io.Reader, w io.Writer, cfg Config) error {
	if cfg.Debounce <= 0 {
		cfg.Debounce = 300 * time.Millisecond
	}
	s := &Server{
		cfg:       cfg,
		out:       &writer{w: w},
		docs:      map[string]*document{},
		published: map[string]bool{},
	}
	br := bufio.NewReader(r)
	for {
		body, err := readMessage(br)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var msg incoming
		if err := json.Unmarshal(body, &msg); err != nil {
			_ = s.out.reply(json.RawMessage("null"), nil, &rpcError{Code: codeParseError, Message: err.Error()})
			continue
		}
		if msg.Method == "" {
			continue // the response to a request the server sent
		}
		if msg.Method == "exit" {
			s.stopTimer()
			if s.isShutdown() {
				return nil
			}
			return errors.New("exit before shutdown")
		}
		isRequest := len(msg.ID) > 0 && string(msg.ID) != "null"
		result, err := s.handle(msg, isRequest)
		if isRequest {
			if werr := s.out.reply(msg.ID, result, err); werr != nil {
				return werr
			}
		}
	}
}

func (s *Server) isShutdown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdown
}

func (s *Server) handle(msg incoming, isRequest bool) (any, error) {
	s.mu.Lock()
	initialized := s.initialized
	s.mu.Unlock()
	if !initialized && msg.Method != "initialize" {
		if isRequest {
			return nil, &rpcError{Code: codeNotInitialized, Message: "the server is not initialized"}
		}
		return nil, nil
	}
	if s.waiting(msg.Method) {
		return idleAnswer(msg.Method), nil
	}

	switch msg.Method {
	case "initialize":
		return s.initialize(msg.Params)
	case "initialized":
		go s.validate()
		return nil, nil
	case "shutdown":
		s.stopTimer()
		s.mu.Lock()
		s.shutdown = true
		s.mu.Unlock()
		return nil, nil
	case "textDocument/didOpen":
		var p didOpenParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, err
		}
		s.setDocument(p.TextDocument.URI, func(string) string { return p.TextDocument.Text })
	case "textDocument/didChange":
		var p didChangeParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, err
		}
		s.setDocument(p.TextDocument.URI, func(text string) string {
			for _, c := range p.ContentChanges {
				text = applyChange(text, c.Range, c.Text)
			}
			return text
		})
	case "textDocument/didSave":
		s.schedule()
		s.catalogChanged()
	case "workspace/didChangeWatchedFiles":
		s.schedule()
		s.catalogChanged()
	case MethodCatalog:
		if s.cfg.Catalog == nil {
			return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + msg.Method}
		}
		return s.catalog()
	case MethodChoices:
		return s.choices(), nil
	case MethodForm:
		var p formParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return s.form(p)
	case MethodFormEdit:
		var p formEditParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return s.formEdit(p)
	case MethodDocument:
		if s.cfg.Document == nil {
			return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + msg.Method}
		}
		return s.readDocument(msg.Params)
	case "textDocument/didClose":
		var p didCloseParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, err
		}
		if path, ok := uriToPath(p.TextDocument.URI); ok {
			s.mu.Lock()
			delete(s.docs, path)
			s.mu.Unlock()
			s.schedule()
		}
	case "textDocument/completion":
		var p textDocumentPositionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return s.completion(p), nil
	case "textDocument/hover":
		var p textDocumentPositionParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return s.hover(p), nil
	case "textDocument/codeAction":
		return s.codeActions(msg.Params)
	case "workspace/symbol":
		return s.workspaceSymbols(msg.Params)
	case "workspace/executeCommand":
		var p executeCommandParams
		if err := json.Unmarshal(msg.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return s.executeCommand(p)
	default:
		if isRequest {
			return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + msg.Method}
		}
	}
	return nil, nil
}

func (s *Server) initialize(raw json.RawMessage) (any, error) {
	var p initializeParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
	}
	root := p.RootPath
	if len(p.WorkspaceFolders) > 0 {
		if path, ok := uriToPath(p.WorkspaceFolders[0].URI); ok {
			root = path
		}
	} else if path, ok := uriToPath(p.RootURI); ok {
		root = path
	}
	if root == "" {
		root, _ = os.Getwd()
	}
	// The root option is a URI, a path, or a path relative to the client's folder.
	if option := p.InitializationOptions.Root; option != "" {
		if path, ok := uriToPath(option); ok {
			root = path
		} else if filepath.IsAbs(option) {
			root = cleanPath(option)
		} else {
			root = filepath.Join(root, filepath.FromSlash(option))
		}
	}
	if s.cfg.Open != nil {
		if err := s.cfg.Open(root); err != nil {
			return nil, err
		}
	}
	// Where sources and destinations live, for completion before the first diagnostics run.
	var opts spec.WorkspaceOptions
	if s.cfg.Workspace != nil {
		opts, _ = s.cfg.Workspace(nil)
	}
	s.mu.Lock()
	s.initialized = true
	s.opts = opts
	s.idle = p.InitializationOptions.RequireWorkspace && opts.ConfigPath == ""
	s.codeActionsOn = p.InitializationOptions.CodeActions
	s.canShowDocument = p.Capabilities.Window.ShowDocument.Support || p.InitializationOptions.ShowDocument
	s.mu.Unlock()

	commands := []string{CommandValidate}
	if s.cfg.Generate != nil {
		commands = append(commands, CommandGenerate)
	}
	if s.cfg.Scaffold != nil {
		commands = append(commands, ScaffoldCommands...)
	}
	if s.cfg.Pull != nil {
		commands = append(commands, CommandPull)
	}
	if s.cfg.Publish != nil {
		commands = append(commands, CommandPublish)
	}
	capabilities := map[string]any{
		// What the server offers beyond the protocol, for clients that show a catalog.
		"experimental": map[string]any{
			"eventSpec": map[string]any{
				"catalog": s.cfg.Catalog != nil, "form": true, "choices": true,
				// event-spec.new.version takes a status.
				"versionStatus": true,
			},
		},
		"textDocumentSync": map[string]any{
			"openClose": true,
			"change":    1, // full
			"save":      map[string]any{"includeText": false},
		},
		"completionProvider":     map[string]any{"triggerCharacters": []string{":", " "}},
		"hoverProvider":          true,
		"executeCommandProvider": map[string]any{"commands": commands},
	}
	if s.cfg.Index != nil {
		capabilities["workspaceSymbolProvider"] = true
	}
	if p.InitializationOptions.CodeActions {
		capabilities["codeActionProvider"] = map[string]any{"codeActionKinds": []string{codeActionKind}}
	}
	return map[string]any{
		"capabilities": capabilities,
		"serverInfo":   map[string]any{"name": "event-spec", "version": s.cfg.Version},
	}, nil
}

func (s *Server) setDocument(uri string, update func(string) string) {
	path, ok := uriToPath(uri)
	if !ok {
		return
	}
	s.mu.Lock()
	doc := s.docs[path]
	if doc == nil {
		doc = &document{uri: uri}
		s.docs[path] = doc
	}
	doc.text = update(doc.text)
	s.mu.Unlock()
	s.schedule()
}

func (s *Server) document(uri string) (path, text string, ok bool) {
	path, ok = uriToPath(uri)
	if !ok {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc := s.docs[path]
	if doc == nil {
		return "", "", false
	}
	return path, doc.text, true
}

func (s *Server) schedule() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.shutdown || s.idle {
		return
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.timer = time.AfterFunc(s.cfg.Debounce, func() { s.validate() })
}

func (s *Server) stopTimer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
}

// validate runs the checks event-spec validate runs, on the open documents' text, and
// publishes the findings: each file's, and an empty list for a file that had some before.
// validate checks the workspace and publishes its findings as diagnostics.
func (s *Server) validate() spec.Report { return s.check(true) }

// report checks the workspace without publishing anything. A form uses it: a client that
// asks for the form again when diagnostics change would otherwise never stop asking.
func (s *Server) report() spec.Report { return s.check(false) }

func (s *Server) check(publish bool) spec.Report {
	s.validating.Lock()
	defer s.validating.Unlock()

	s.mu.Lock()
	overlay := spec.Overlay{}
	uris := map[string]string{}
	for path, doc := range s.docs {
		overlay[path] = []byte(doc.text)
		uris[path] = doc.uri
	}
	s.mu.Unlock()

	var opts spec.WorkspaceOptions
	var wsErr error
	if s.cfg.Workspace != nil {
		opts, wsErr = s.cfg.Workspace(overlay)
	}
	if wsErr == nil && s.cfg.Registry != nil && opts.Config != nil {
		if opts.Published, wsErr = s.cfg.Registry(opts.Config); wsErr != nil {
			opts.Incomplete = true
		}
	}
	opts.Overlay = overlay
	s.mu.Lock()
	s.opts = opts
	s.mu.Unlock()

	report := spec.ValidateWorkspace(opts)
	if !publish {
		return report
	}

	diags := map[string][]diagnostic{}
	add := func(path string, line, column int, sev spec.Severity, message string) {
		path = cleanPath(path)
		uri := uris[path]
		if uri == "" {
			uri = pathToURI(path)
		}
		diags[uri] = append(diags[uri], diagnostic{
			Range:    findingRange(lineText(overlay, path, line), line, column),
			Severity: severityOf(sev),
			Source:   "event-spec",
			Message:  message,
		})
	}

	var ferr *spec.FileError
	switch {
	case wsErr == nil:
		s.showOnce("")
	case errors.As(wsErr, &ferr):
		add(ferr.Path, ferr.Line(), 0, spec.SeverityError, ferr.Err.Error())
		s.showOnce("")
	default:
		s.showOnce(wsErr.Error())
	}

	for _, f := range report.Findings {
		if f.Path == "" {
			_ = s.out.notify("window/logMessage", showMessageParams{Type: messageWarning, Message: f.Message})
			continue
		}
		message := f.Message
		if f.Field != "" {
			message = f.Field + ": " + message
		}
		add(filepath.FromSlash(f.Path), f.Line, f.Column, f.Severity, message)
	}

	s.mu.Lock()
	previous := s.published
	s.published = map[string]bool{}
	for uri := range diags {
		s.published[uri] = true
	}
	s.mu.Unlock()

	uriList := make([]string, 0, len(diags))
	for uri := range diags {
		uriList = append(uriList, uri)
	}
	sort.Strings(uriList)
	for _, uri := range uriList {
		_ = s.out.notify("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: diags[uri]})
	}
	for uri := range previous {
		if _, still := diags[uri]; !still {
			_ = s.out.notify("textDocument/publishDiagnostics", publishDiagnosticsParams{URI: uri, Diagnostics: []diagnostic{}})
		}
	}
	return report
}

// showOnce shows a workspace error to the user when it differs from the last one shown.
func (s *Server) showOnce(message string) {
	s.mu.Lock()
	changed := message != s.lastErr
	s.lastErr = message
	s.mu.Unlock()
	if changed && message != "" {
		_ = s.out.notify("window/showMessage", showMessageParams{Type: messageWarning, Message: "event-spec: " + message})
	}
}

func (s *Server) executeCommand(p executeCommandParams) (any, error) {
	switch p.Command {
	case CommandValidate:
		report := s.validate()
		if len(p.Arguments) > 0 {
			name, ok := p.Arguments[0].(string)
			if !ok || name == "" {
				return nil, &rpcError{Code: codeInvalidParams, Message: "event-spec.validate takes a source name"}
			}
			return s.validateSource(report, name)
		}
		errs, warns := report.Count(spec.SeverityError), report.Count(spec.SeverityWarning)
		msgType := messageInfo
		if errs > 0 {
			msgType = messageError
		}
		_ = s.out.notify("window/showMessage", showMessageParams{
			Type: msgType,
			Message: fmt.Sprintf("event-spec validate: %d event spec(s), %d source(s), %d destination(s): %s",
				report.EventSpecs, report.Sources, report.Destinations, countText(errs, warns)),
		})
		return map[string]any{
			"ok":       errs == 0,
			"errors":   errs,
			"warnings": warns,
			"notes":    report.Count(spec.SeverityNote),
		}, nil
	case CommandGenerate:
		if s.cfg.Generate == nil {
			break
		}
		var sources []string
		for _, a := range p.Arguments {
			name, ok := a.(string)
			if !ok {
				return nil, &rpcError{Code: codeInvalidParams, Message: "event-spec.generate takes source names"}
			}
			sources = append(sources, name)
		}
		output, err := s.cfg.Generate(sources)
		output = strings.TrimSpace(output)
		if err != nil {
			message := "event-spec generate: " + err.Error()
			if output != "" {
				message += "\n" + output
			}
			_ = s.out.notify("window/showMessage", showMessageParams{Type: messageError, Message: message})
			return nil, &rpcError{Code: codeInternalError, Message: message}
		}
		_ = s.out.notify("window/showMessage", showMessageParams{Type: messageInfo, Message: "event-spec generate: " + output})
		return map[string]any{"output": output}, nil
	case CommandPull:
		if s.cfg.Pull == nil {
			break
		}
		return s.registryCommand("event-spec pull", s.cfg.Pull)
	case CommandPublish:
		if s.cfg.Publish == nil {
			break
		}
		var files []string
		for _, a := range p.Arguments {
			file, ok := a.(string)
			if !ok {
				return nil, &rpcError{Code: codeInvalidParams, Message: "event-spec.publish takes file paths or URIs"}
			}
			if path, ok := uriToPath(file); ok {
				file = path
			}
			files = append(files, file)
		}
		if len(files) == 0 {
			return nil, &rpcError{Code: codeInvalidParams, Message: "event-spec.publish takes file paths or URIs"}
		}
		return s.registryCommand("event-spec publish", func() (string, error) { return s.cfg.Publish(files) })
	default:
		if s.cfg.Scaffold != nil && slices.Contains(ScaffoldCommands, p.Command) {
			return s.scaffold(p)
		}
	}
	return nil, &rpcError{Code: codeInvalidParams, Message: "unknown command: " + p.Command}
}

// scaffold runs a scaffolding command, whose one argument is an object of strings, and
// returns the file it wrote, for the client to open.
func (s *Server) scaffold(p executeCommandParams) (any, error) {
	args := map[string]string{}
	if len(p.Arguments) > 1 {
		return nil, &rpcError{Code: codeInvalidParams, Message: p.Command + " takes one object argument"}
	}
	if len(p.Arguments) == 1 {
		obj, ok := p.Arguments[0].(map[string]any)
		if !ok {
			return nil, &rpcError{Code: codeInvalidParams, Message: p.Command + " takes one object argument"}
		}
		for k, v := range obj {
			str, ok := v.(string)
			if !ok {
				return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("%s: %q must be a string", p.Command, k)}
			}
			if path, ok := uriToPath(str); k == "file" && ok {
				str = path
			}
			args[k] = str
		}
	}
	path, err := s.cfg.Scaffold(p.Command, args)
	if err != nil {
		message := p.Command + ": " + err.Error()
		_ = s.out.notify("window/showMessage", showMessageParams{Type: messageError, Message: message})
		return nil, &rpcError{Code: codeInvalidParams, Message: message}
	}
	s.schedule()
	s.catalogChanged()
	s.showDocument(pathToURI(path))
	return map[string]any{"path": path, "uri": pathToURI(path)}, nil
}

func countText(errs, warns int) string {
	if errs == 0 && warns == 0 {
		return "ok"
	}
	return fmt.Sprintf("%d error(s), %d warning(s)", errs, warns)
}

func severityOf(sev spec.Severity) int {
	switch sev {
	case spec.SeverityError:
		return severityError
	case spec.SeverityWarning:
		return severityWarning
	case spec.SeverityNote:
		return severityInformation
	}
	return severityError
}

// findingRange is a finding's range: from its column to the end of its line, or the whole
// first line when it has no position. line and column are 1-based.
func findingRange(text string, line, column int) lspRange {
	if line <= 0 {
		return lspRange{End: position{Character: utf16Len(text)}}
	}
	start := 0
	if column > 1 {
		runes := []rune(text)
		if column-1 < len(runes) {
			start = utf16Len(string(runes[:column-1]))
		}
	}
	end := utf16Len(strings.TrimRight(text, " \t\r"))
	if end < start {
		end = start
	}
	return lspRange{Start: position{Line: line - 1, Character: start}, End: position{Line: line - 1, Character: end}}
}

// lineText is the 1-based line of a file, from overlay or disk; "" when there is none.
func lineText(overlay spec.Overlay, path string, line int) string {
	data, ok := overlay[path]
	if !ok {
		var err error
		if data, err = os.ReadFile(path); err != nil {
			return ""
		}
	}
	if line <= 0 {
		line = 1
	}
	lines := strings.Split(string(data), "\n")
	if line > len(lines) {
		return ""
	}
	return strings.TrimRight(lines[line-1], "\r")
}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// byteOffset is the byte offset in line of a UTF-16 character offset, clamped to the line.
func byteOffset(line string, char int) int {
	units := 0
	for i, r := range line {
		if units >= char {
			return i
		}
		units += len(utf16.Encode([]rune{r}))
	}
	return len(line)
}

// applyChange applies one content change: the whole text when rng is nil.
func applyChange(text string, rng *lspRange, newText string) string {
	if rng == nil {
		return newText
	}
	start, end := offsetOf(text, rng.Start), offsetOf(text, rng.End)
	if end < start {
		start, end = end, start
	}
	return text[:start] + newText + text[end:]
}

func offsetOf(text string, p position) int {
	offset := 0
	for line := 0; line < p.Line; line++ {
		i := strings.IndexByte(text[offset:], '\n')
		if i < 0 {
			return len(text)
		}
		offset += i + 1
	}
	rest := text[offset:]
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	return offset + byteOffset(rest, p.Character)
}

var windowsDrive = regexp.MustCompile(`^/[A-Za-z]:`)

// uriToPath is the clean file path of a file: URI.
func uriToPath(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	p := u.Path
	if windowsDrive.MatchString(p) {
		p = p[1:]
	}
	return cleanPath(filepath.FromSlash(p)), true
}

func pathToURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// cleanPath cleans a path, with an upper-case drive letter on Windows, so that a client's
// "e:\..." and the walk's "E:\..." are one file.
func cleanPath(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" && len(path) >= 2 && path[1] == ':' {
		path = strings.ToUpper(path[:1]) + path[1:]
	}
	return path
}

// FileURI returns the file: URI of path, as the server writes it.
func FileURI(path string) string { return pathToURI(cleanPath(path)) }
