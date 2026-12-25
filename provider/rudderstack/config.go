// Package rudderstack implements a RudderStack analytics provider. It sends every call to
// the HTTP API of a RudderStack data plane in batches, with the standard library only.
package rudderstack

import (
	"fmt"
	"io"
	"strings"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// DefaultChannel is the channel every message carries unless Config.Channel is set: the
// value RudderStack's own server SDKs send.
const DefaultChannel = "server"

// Config holds the RudderStack provider's settings. The source's write key goes in the
// embedded ProviderConfig's APIKey, read according to its SecretType, along with the
// batching, retry, proxy, rate limit and transport settings.
type Config struct {
	provider.ProviderConfig

	// DataPlaneURL is the URL of the workspace's data plane, which RudderStack shows on
	// the Connections page, or of a self-hosted rudder-server. It is required. A path in
	// it is kept, so a reverse proxy at https://example.com/rudderstack works too.
	DataPlaneURL string

	// Channel is the channel every message carries, such as server, web or mobile.
	// Default: DefaultChannel.
	Channel string
}

// String describes the configuration with the write key and the proxy URL redacted.
func (c Config) String() string {
	parts := []string{}
	if c.DataPlaneURL != "" {
		u := c.DataPlaneURL
		if strings.Contains(u, "@") {
			u = "[redacted]"
		}
		parts = append(parts, "DataPlaneURL: "+u)
	}
	if c.Channel != "" {
		parts = append(parts, "Channel: "+c.Channel)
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
	return "rudderstack.Config{" + strings.Join(parts, ", ") + "}"
}

// GoString redacts the secrets from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts the secrets from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }
