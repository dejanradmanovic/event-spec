// Package lsp is the event-spec language server: diagnostics from the same checks as
// event-spec validate, and completion and hover from the workspace files' JSON Schemas,
// over the Language Server Protocol on a pair of streams (stdio, for event-spec lsp).
package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
)

// JSON-RPC error codes the server returns.
const (
	codeParseError     = -32700
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
	codeNotInitialized = -32002
)

// incoming is a request (with an ID) or a notification (without).
type incoming struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type errorResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *rpcError       `json:"error"`
}

type outgoingRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      string `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type notification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

// readMessage reads one message: headers, a blank line, then Content-Length bytes of JSON.
func readMessage(r *bufio.Reader) ([]byte, error) {
	headers, err := textproto.NewReader(r).ReadMIMEHeader()
	if err != nil {
		if errors.Is(err, io.EOF) && len(headers) == 0 {
			return nil, io.EOF
		}
		return nil, fmt.Errorf("read headers: %w", err)
	}
	length, err := strconv.Atoi(strings.TrimSpace(headers.Get("Content-Length")))
	if err != nil || length < 0 {
		return nil, fmt.Errorf("bad Content-Length %q", headers.Get("Content-Length"))
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	return body, nil
}

// writer writes whole messages, one at a time: responses and the notifications a
// diagnostics run sends from its own goroutine share the stream.
type writer struct {
	mu     sync.Mutex
	w      io.Writer
	nextID int // the last ID of a request the server sent
}

func (w *writer) write(msg any) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := fmt.Fprintf(w.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = w.w.Write(body)
	return err
}

func (w *writer) reply(id json.RawMessage, result any, err error) error {
	if err != nil {
		var rerr *rpcError
		if !errors.As(err, &rerr) {
			rerr = &rpcError{Code: codeInternalError, Message: err.Error()}
		}
		return w.write(errorResponse{JSONRPC: "2.0", ID: id, Error: rerr})
	}
	return w.write(response{JSONRPC: "2.0", ID: id, Result: result})
}

func (w *writer) notify(method string, params any) error {
	return w.write(notification{JSONRPC: "2.0", Method: method, Params: params})
}

// request sends a request to the client. Serve ignores the response.
func (w *writer) request(method string, params any) error {
	w.mu.Lock()
	w.nextID++
	id := fmt.Sprintf("event-spec-%d", w.nextID)
	w.mu.Unlock()
	return w.write(outgoingRequest{JSONRPC: "2.0", ID: id, Method: method, Params: params})
}
