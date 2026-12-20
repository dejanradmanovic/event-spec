package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"gopkg.in/yaml.v3"
)

// decodeSpecBody decodes a spec (event, source or destination) from the request body into dst.
//
// A Content-Type of application/yaml (or application/x-yaml, text/yaml) is decoded as YAML, so a
// spec file can be sent as-is; anything else is decoded as JSON. Both forms use the spec's own
// key names (event_name, display_name, …). Unknown keys and trailing data are rejected, so a
// body with misspelled or wrongly cased keys fails with an error naming the key instead of
// being stored with fields missing.
func decodeSpecBody(r *http.Request, dst any) error {
	if isYAMLContentType(r.Header.Get("Content-Type")) {
		return decodeYAMLSpec(r.Body, dst)
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("invalid JSON: empty body")
		}
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return errors.New("invalid JSON: unexpected data after the object")
	}
	return nil
}

func decodeYAMLSpec(body io.Reader, dst any) error {
	raw, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("invalid YAML: empty body")
		}
		return fmt.Errorf("invalid YAML: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("invalid YAML: expected a single document")
	}
	return nil
}

func isYAMLContentType(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	switch mediaType {
	case "application/yaml", "application/x-yaml", "text/yaml", "text/x-yaml":
		return true
	}
	return false
}
