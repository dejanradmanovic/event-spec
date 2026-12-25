// Package segment implements a Segment analytics provider. It sends every call to
// Segment's HTTP Tracking API in batches, with the standard library only.
package segment

import (
	"fmt"
	"io"
	"strings"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// Segment's API hosts, one per region. A workspace is served only by its region's host.
const (
	USHost = "https://api.segment.io"
	EUHost = "https://events.eu1.segmentapis.com"
)

// Config holds the Segment provider's settings. The source's write key goes in the
// embedded ProviderConfig's APIKey, read according to its SecretType, along with the
// batching, retry, proxy, rate limit and transport settings.
type Config struct {
	provider.ProviderConfig

	// Host is the Segment API host for the workspace's region: USHost (the default) or
	// EUHost. A path in it is kept, so a reverse proxy at https://example.com/segment
	// works too.
	Host string
}

// String describes the configuration with the write key and the proxy URL redacted.
func (c Config) String() string {
	parts := []string{}
	if c.Host != "" {
		host := c.Host
		if strings.Contains(host, "@") {
			host = "[redacted]"
		}
		parts = append(parts, "Host: "+host)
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
	return "segment.Config{" + strings.Join(parts, ", ") + "}"
}

// GoString redacts the secrets from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts the secrets from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }
