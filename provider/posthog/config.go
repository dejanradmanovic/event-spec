// Package posthog implements a PostHog analytics provider. It sends every call to
// PostHog's capture API in batches, with the standard library only.
package posthog

import (
	"fmt"
	"io"
	"strings"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// PostHog Cloud's ingestion hosts. A self-hosted PostHog is reached at its own host.
const (
	USHost = "https://us.i.posthog.com"
	EUHost = "https://eu.i.posthog.com"
)

// DefaultGroupType is the group type a group call identifies when Config.GroupType is
// empty.
const DefaultGroupType = "company"

// API is a PostHog ingestion API.
type API string

// Supported ingestion APIs.
const (
	// APICaptureV1 sends to /i/v1/analytics/events with the project token in an
	// Authorization header, and reads PostHog's result for every event: an event PostHog
	// asks to be retried is sent again, and a dropped one is reported. Self-hosted
	// PostHog serves it from October 2026 onward.
	APICaptureV1 API = "capture_v1"
	// APIBatch sends to the legacy /batch/ endpoint with the project token in the body.
	// Use it for a self-hosted PostHog older than capture v1.
	APIBatch API = "batch"
)

// Config holds the PostHog provider's settings. The project API key goes in the embedded
// ProviderConfig's APIKey, read according to its SecretType, along with the batching,
// retry, proxy, rate limit and transport settings.
type Config struct {
	provider.ProviderConfig

	// Host is the PostHog ingestion host: USHost (the default), EUHost or a self-hosted
	// PostHog's URL. A path in it is kept, so a reverse proxy at
	// https://example.com/ingest works too.
	Host string

	// API is APICaptureV1 (the default) or APIBatch.
	API API

	// GroupType is the PostHog group type a group call identifies, such as "company" or
	// "team". The group call carries only the group's ID, so it is set here. Defaults to
	// DefaultGroupType.
	GroupType string
}

// String describes the configuration with the API key redacted.
func (c Config) String() string {
	var b strings.Builder
	b.WriteString("posthog.Config{")
	parts := []string{}
	if c.Host != "" {
		parts = append(parts, "Host: "+c.Host)
	}
	if c.API != "" {
		parts = append(parts, "API: "+string(c.API))
	}
	if c.GroupType != "" {
		parts = append(parts, "GroupType: "+c.GroupType)
	}
	if c.APIKey != "" {
		parts = append(parts, "APIKey: [redacted]")
	}
	if c.SecretType != "" {
		parts = append(parts, "SecretType: "+string(c.SecretType))
	}
	if c.ProxyURL != "" {
		// The proxy URL can hold credentials.
		parts = append(parts, "ProxyURL: [redacted], ProxyMode: "+string(c.ProxyMode))
	}
	b.WriteString(strings.Join(parts, ", "))
	b.WriteString("}")
	return b.String()
}

// GoString redacts the API key from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts the API key from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }
