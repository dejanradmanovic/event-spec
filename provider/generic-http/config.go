// Package generichttp implements a provider that sends analytics calls as JSON to HTTP
// endpoints the application configures: an internal collector, a warehouse loader, a webhook
// or a vendor with no provider of its own.
package generichttp

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dejanradmanovic/event-spec/provider"
)

const version = "0.1.0"

// Default endpoint paths, joined to BaseURL when an operation's endpoint isn't set.
const (
	DefaultTrackEndpoint    = "/track"
	DefaultIdentifyEndpoint = "/identify"
	DefaultGroupEndpoint    = "/group"
	DefaultPageEndpoint     = "/page"
	DefaultAliasEndpoint    = "/alias"
)

// Config holds the generic HTTP provider's settings. Batching, retry, proxy, rate limit,
// transport and the API key's SecretType live in the embedded ProviderConfig.
type Config struct {
	provider.ProviderConfig

	// BaseURL is the absolute http or https URL the endpoints are resolved against.
	// Required.
	BaseURL string

	// Endpoints overrides where each operation is sent. An unset endpoint keeps its
	// default, such as "/track".
	Endpoints Endpoints

	// Method is POST (the default) or PUT, for every endpoint.
	Method string

	// Headers are extra request headers. Content-Type is always application/json, and
	// Authorization comes from APIKey, Auth or TokenSource when one is set. APIKey is the
	// Authorization header's whole value, sent as is: include a scheme such as "Bearer "
	// if the receiver expects one.
	Headers map[string]string

	// SingleEvent sends each event in its own request, as a bare JSON object, instead of
	// a {"batch": [...]} body holding up to BatchSize events.
	SingleEvent bool

	// Auth fetches and refreshes OAuth 2.0 access tokens. It can't be combined with
	// APIKey or TokenSource.
	Auth *OAuth2

	// TokenSource supplies access tokens for any other refresh mechanism. It is called
	// before the first request, again when its token is about to expire, and after an
	// endpoint answers 401. It can't be combined with APIKey or Auth.
	TokenSource TokenSource
}

// Endpoints holds one endpoint per operation. Each is a path, joined to BaseURL with
// BaseURL's own path kept, or an absolute http or https URL used as is.
type Endpoints struct {
	Track    string
	Identify string
	Group    string
	Page     string
	Alias    string
}

// GrantType is an OAuth 2.0 grant the provider can use without a user.
type GrantType string

// Supported grant types.
const (
	GrantClientCredentials GrantType = "client_credentials"
	GrantRefreshToken      GrantType = "refresh_token"
)

// ClientAuth is how the client authenticates to the token endpoint.
type ClientAuth string

// Supported client authentication methods.
const (
	// ClientAuthBasic sends client_id and client_secret as HTTP Basic credentials
	// (client_secret_basic, the RFC 6749 default).
	ClientAuthBasic ClientAuth = "basic"
	// ClientAuthPost sends them as form fields (client_secret_post).
	ClientAuthPost ClientAuth = "post"
)

// OAuth2 configures access tokens fetched from an OAuth 2.0 token endpoint (RFC 6749).
// ClientSecret and RefreshToken are resolved like APIKey, by ProviderConfig.SecretType.
type OAuth2 struct {
	// TokenURL is the token endpoint. Required.
	TokenURL string
	// GrantType is client_credentials (the default) or refresh_token.
	GrantType GrantType
	// ClientID is required.
	ClientID string
	// ClientSecret is optional: without one, client_id is sent as a form field.
	ClientSecret string
	// RefreshToken is required for the refresh_token grant.
	RefreshToken string
	// Scopes are requested in the token request's scope field.
	Scopes []string
	// Params are extra form fields for the token request, such as audience.
	Params map[string]string
	// ClientAuth is basic (the default) or post.
	ClientAuth ClientAuth
	// OnRefreshToken, when set, receives each new refresh token the token endpoint
	// returns, so the application can store it: the old one may stop working.
	OnRefreshToken func(refreshToken string)
}

// Token is an access token and the time it expires. A zero Expiry means the token is
// used until an endpoint rejects it with 401.
type Token struct {
	AccessToken string
	Expiry      time.Time
}

// TokenSource returns a fresh access token.
type TokenSource func(ctx context.Context) (Token, error)

// String describes the configuration with every secret redacted.
func (c Config) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "generichttp.Config{BaseURL: %s", redactURL(c.BaseURL))
	for _, e := range []struct{ op, v string }{
		{"track", c.Endpoints.Track}, {"identify", c.Endpoints.Identify}, {"group", c.Endpoints.Group},
		{"page", c.Endpoints.Page}, {"alias", c.Endpoints.Alias},
	} {
		if e.v != "" {
			fmt.Fprintf(&b, ", Endpoints.%s: %s", e.op, redactURL(e.v))
		}
	}
	if c.Method != "" {
		fmt.Fprintf(&b, ", Method: %s", c.Method)
	}
	if len(c.Headers) > 0 {
		names := make([]string, 0, len(c.Headers))
		for k := range c.Headers {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Fprintf(&b, ", Headers: [%s] (values redacted)", strings.Join(names, " "))
	}
	if c.SingleEvent {
		b.WriteString(", SingleEvent: true")
	}
	if c.APIKey != "" {
		b.WriteString(", APIKey: [redacted]")
	}
	if c.Auth != nil {
		fmt.Fprintf(&b, ", Auth: %s", c.Auth)
	}
	if c.TokenSource != nil {
		b.WriteString(", TokenSource: set")
	}
	b.WriteString("}")
	return b.String()
}

// GoString redacts secrets from %#v as String does.
func (c Config) GoString() string { return c.String() }

// Format redacts secrets from every fmt verb.
func (c Config) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.String()) }

// String describes the OAuth 2.0 settings with the secrets redacted.
func (a *OAuth2) String() string {
	if a == nil {
		return "<nil>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "{TokenURL: %s, GrantType: %s, ClientID: %s", redactURL(a.TokenURL), a.GrantType, a.ClientID)
	if a.ClientSecret != "" {
		b.WriteString(", ClientSecret: [redacted]")
	}
	if a.RefreshToken != "" {
		b.WriteString(", RefreshToken: [redacted]")
	}
	if len(a.Scopes) > 0 {
		fmt.Fprintf(&b, ", Scopes: %v", a.Scopes)
	}
	if len(a.Params) > 0 {
		b.WriteString(", Params: (values redacted)")
	}
	if a.ClientAuth != "" {
		fmt.Fprintf(&b, ", ClientAuth: %s", a.ClientAuth)
	}
	b.WriteString("}")
	return b.String()
}

// GoString redacts secrets from %#v as String does.
func (a *OAuth2) GoString() string { return a.String() }

// Format redacts secrets from every fmt verb.
func (a *OAuth2) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, a.String()) }

// redactURL keeps a URL's scheme, host and path, and hides its credentials and query
// values, which can hold secrets.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[unparseable URL]"
	}
	return redacted(u)
}

func redacted(u *url.URL) string {
	c := *u
	if c.User != nil {
		c.User = url.User("redacted")
	}
	if c.RawQuery != "" {
		q := c.Query()
		for k := range q {
			q[k] = []string{"redacted"}
		}
		c.RawQuery = q.Encode()
	}
	c.Fragment = ""
	return c.String()
}
