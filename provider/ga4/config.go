// Package ga4 implements a Google Analytics 4 provider. It sends track and page calls to
// GA4's Measurement Protocol in batches, with the standard library only.
package ga4

import (
	"fmt"
	"io"
	"strings"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// Regions select the Measurement Protocol host.
const (
	// RegionGlobal sends to www.google-analytics.com. It is the default.
	RegionGlobal = "global"
	// RegionEU sends to region1.google-analytics.com, so the data is collected in the EU.
	RegionEU = "eu"
)

// Config holds the GA4 provider's settings. The data stream's Measurement Protocol API
// secret goes in the embedded ProviderConfig's APIKey, read according to its SecretType,
// along with the batching, retry, proxy, rate limit and transport settings.
//
// Exactly one of MeasurementID and FirebaseAppID is required: MeasurementID for a web data
// stream, FirebaseAppID for an app data stream.
type Config struct {
	provider.ProviderConfig

	// MeasurementID is a web data stream's measurement ID, such as G-XXXXXXXXXX. Each
	// event's anonymous ID is sent as its client_id.
	MeasurementID string

	// FirebaseAppID is an app data stream's Firebase app ID. Each event's anonymous ID is
	// sent as its app_instance_id: the ID the Firebase SDK gives the app installation.
	FirebaseAppID string

	// Region is RegionGlobal or RegionEU. Default: RegionGlobal.
	Region string

	// Debug sends every request to the validation server, /debug/mp/collect, which
	// reports what GA4 would reject. A request it finds a problem in fails with GA4's
	// messages. Events sent there don't appear in reports.
	Debug bool

	// Analytics360 is for a Google Analytics 360 property: a parameter sent as JSON may
	// then be up to MaxValueLength360 characters instead of MaxValueLength.
	Analytics360 bool

	// DisableIdentifyUserProperties makes identify fail with
	// provider.ErrUnsupportedOperation. By default identify keeps the user's traits and
	// sends them as user_properties with that user's later events, since the Measurement
	// Protocol has no call that only sets user properties.
	DisableIdentifyUserProperties bool
}

// String describes the configuration with the API secret and the proxy URL redacted.
func (c Config) String() string {
	parts := []string{}
	if c.MeasurementID != "" {
		parts = append(parts, "MeasurementID: "+c.MeasurementID)
	}
	if c.FirebaseAppID != "" {
		parts = append(parts, "FirebaseAppID: "+c.FirebaseAppID)
	}
	if c.Region != "" {
		parts = append(parts, "Region: "+c.Region)
	}
	if c.Debug {
		parts = append(parts, "Debug: true")
	}
	if c.Analytics360 {
		parts = append(parts, "Analytics360: true")
	}
	if c.DisableIdentifyUserProperties {
		parts = append(parts, "DisableIdentifyUserProperties: true")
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
	return "ga4.Config{" + strings.Join(parts, ", ") + "}"
}

// GoString redacts the secrets from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts the secrets from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }
