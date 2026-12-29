package git

import (
	"bytes"
	"io"

	"github.com/dejanradmanovic/event-spec/internal/gitref"
)

// redactingWriter passes git's output on without the credentials in its URLs. It holds each
// line until it ends, so that a URL is never cut in two; git ends the lines of its progress
// with "\r", so they still come as they happen.
type redactingWriter struct {
	to   io.Writer
	line []byte
}

func (w *redactingWriter) Write(p []byte) (int, error) {
	w.line = append(w.line, p...)
	if end := bytes.LastIndexAny(w.line, "\r\n") + 1; end > 0 {
		if err := w.pass(end); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// Flush passes on a last line that has no end.
func (w *redactingWriter) Flush() error { return w.pass(len(w.line)) }

func (w *redactingWriter) pass(n int) error {
	_, err := io.WriteString(w.to, gitref.Redact(string(w.line[:n])))
	w.line = append(w.line[:0], w.line[n:]...)
	return err
}
