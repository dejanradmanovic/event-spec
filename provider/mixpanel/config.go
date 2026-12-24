// Package mixpanel implements a Mixpanel analytics provider. It sends track calls to
// Mixpanel's /track or /import API, and identify and group calls to its user and group
// profile APIs, in batches, with the standard library only.
package mixpanel

import (
	"fmt"
	"io"
	"strings"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// Mixpanel's API hosts, one per data residency region. A project is served only by its
// region's host.
const (
	USHost = "https://api.mixpanel.com"
	EUHost = "https://api-eu.mixpanel.com"
	INHost = "https://api-in.mixpanel.com"
)

// API is the Mixpanel API that track calls go to.
type API string

const (
	// APITrack sends events to /track, with the project token in each event and no
	// Authorization header, as a form post that a browser sends without a CORS preflight.
	// Mixpanel's own client SDKs use it. Mixpanel drops /track events more than 5 days
	// old.
	APITrack API = "track"
	// APIImport sends events to /import, authenticated with the project token or a
	// service account, for servers. It takes events of any age, and reports the ones it
	// rejects.
	APIImport API = "import"
)

// DefaultGroupKey is the group key a group call identifies when Config.GroupKey is
// empty.
const DefaultGroupKey = "company"

// Config holds the Mixpanel provider's settings. The project token goes in the embedded
// ProviderConfig's APIKey, read according to its SecretType, along with the batching,
// retry, proxy, rate limit and transport settings.
type Config struct {
	provider.ProviderConfig

	// Host is the Mixpanel API host for the project's data residency region: USHost (the
	// default), EUHost or INHost. A path in it is kept, so a reverse proxy at
	// https://example.com/mixpanel works too.
	Host string

	// API is where track calls go: APITrack, or APIImport. Defaults to APITrack, or to
	// APIImport when ServiceAccount is set.
	API API

	// ServiceAccount, when set, authenticates /import with a service account instead of
	// the project token. It needs APIImport. The user and group profile APIs always use
	// the project token.
	ServiceAccount *ServiceAccount

	// GroupKey is the Mixpanel group key a group call identifies, such as "company". The
	// group call carries only the group's ID, so it is set here. Defaults to
	// DefaultGroupKey.
	GroupKey string
}

// ServiceAccount is a Mixpanel service account with access to the project.
type ServiceAccount struct {
	// Username is the service account's username.
	Username string
	// Secret is the service account's secret, read according to the provider's
	// SecretType, as the project token is.
	Secret string
	// ProjectID is the Mixpanel project's ID, which /import needs with a service account.
	ProjectID string
}

// String describes the configuration with the token and the service account secret
// redacted.
func (c Config) String() string {
	parts := []string{}
	if c.Host != "" {
		parts = append(parts, "Host: "+c.Host)
	}
	if c.API != "" {
		parts = append(parts, "API: "+string(c.API))
	}
	if c.GroupKey != "" {
		parts = append(parts, "GroupKey: "+c.GroupKey)
	}
	if c.APIKey != "" {
		parts = append(parts, "APIKey: [redacted]")
	}
	if c.ServiceAccount != nil {
		parts = append(parts, "ServiceAccount: "+c.ServiceAccount.String())
	}
	if c.SecretType != "" {
		parts = append(parts, "SecretType: "+string(c.SecretType))
	}
	if c.ProxyURL != "" {
		// The proxy URL can hold credentials.
		parts = append(parts, "ProxyURL: [redacted], ProxyMode: "+string(c.ProxyMode))
	}
	return "mixpanel.Config{" + strings.Join(parts, ", ") + "}"
}

// GoString redacts the secrets from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts the secrets from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }

// String describes the service account with its secret redacted.
func (s ServiceAccount) String() string {
	return "{Username: " + s.Username + ", Secret: [redacted], ProjectID: " + s.ProjectID + "}"
}

// GoString redacts the secret from %#v as String does.
func (s ServiceAccount) GoString() string { return s.String() }

// Format redacts the secret from every fmt verb.
func (s ServiceAccount) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.String()) }
