---
sidebar_position: 2.5
---

# Generic HTTP Provider

The generic HTTP provider sends analytics calls as JSON to HTTP endpoints you choose: an internal collector, a warehouse loader, a webhook, or a vendor that has no provider yet. You don't have to write a provider just to send a request.

You set a base URL, and each operation (`track`, `identify`, `group`, `page`, `alias`) goes to its own endpoint under it. The provider batches, retries, rate-limits and authenticates like the other providers, including OAuth 2.0 access tokens that it refreshes itself. If you're writing the receiving side, see [The HTTP contract](#the-http-contract).

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The provider is in the module at `provider/generic-http` (package `generichttp`). It uses only the standard library. An application that doesn't import it doesn't compile it.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-api @dejanradmanovic/event-spec-provider-generic-http
```

It sends with `fetch`, and has no dependency besides `@dejanradmanovic/event-spec-api`. It works in Node 18 and later, and in browsers: see [In a browser](#in-a-browser).

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-generic-http = { module = "io.event-spec:kotlin-provider-generic-http", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.generic.http)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecGenericHTTP` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecGenericHTTP`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecGenericHTTP", package: "event-spec"),
        ]
    ),
]
```

It sends with `URLSession` and adds no package dependency.

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-generic-http` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too, and uses only the standard library:

```bash
# uv
uv add event-spec-generic-http

# pip
pip install event-spec-generic-http
```

</TabItem>
</Tabs>

## Basic setup

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/analytics"
    generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
)

collector, err := generichttp.New(generichttp.Config{
    BaseURL: "https://collector.internal/api",
})
if err != nil {
    return err
}

client := analytics.NewClient(analytics.WithProviders(collector))
defer client.Shutdown(ctx)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { Client } from '@dejanradmanovic/event-spec-api';
import { GenericHttpProvider } from '@dejanradmanovic/event-spec-provider-generic-http';

const collector = new GenericHttpProvider({ baseUrl: 'https://collector.internal/api' });

const client = new Client({ providers: [collector] });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.generichttp.GenericHttpConfig
import io.eventspec.analytics.generichttp.GenericHttpProvider

val collector = GenericHttpProvider(GenericHttpConfig(baseUrl = "https://collector.internal/api"))

val client = Client(ClientOptions(providers = listOf(collector)))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecGenericHTTP

let collector = try GenericHTTPProvider(
    config: GenericHTTPConfig(baseURL: "https://collector.internal/api"))

let client = Client(providers: [collector])
```

The initializer throws if the configuration is invalid.

:::note Secrets in apps
An API key, client secret or refresh token bundled into an iOS or macOS app can be read by anyone who has the app. Have your backend issue short-lived tokens instead, and fetch them in a [token source](#your-own-tokens).
:::

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import Client
from event_spec_generic_http import GenericHttpConfig, GenericHttpProvider

collector = GenericHttpProvider(GenericHttpConfig(base_url="https://collector.internal/api"))

client = Client(providers=[collector])
```

The constructor raises `ConfigError`, a `ValueError`, if the configuration is invalid, and `SecretError` if a secret can't be read. Calls are queued and return without waiting for the network; a background thread sends them.

</TabItem>
</Tabs>

Track calls now go to `https://collector.internal/api/track`, identify calls to `https://collector.internal/api/identify`, and so on.

## Full configuration

Every option below is optional except the base URL.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    generichttp "github.com/dejanradmanovic/event-spec/provider/generic-http"
)

collector, err := generichttp.New(generichttp.Config{
    BaseURL: "https://collector.internal/api",

    // Where each operation goes. Unset ones keep their default (/track, /identify, …).
    Endpoints: generichttp.Endpoints{
        Track: "/v1/track/custom",                  // https://collector.internal/api/v1/track/custom
        Alias: "https://identity.internal/merge",   // an absolute URL is used as is
    },

    Method:  "POST", // or "PUT"
    Headers: map[string]string{"X-Tenant": "acme"},

    // One event per request, as a bare JSON object, instead of a batch.
    SingleEvent: false,

    // OAuth 2.0 access tokens, fetched and refreshed by the provider.
    Auth: &generichttp.OAuth2{
        TokenURL:     "https://auth.internal/oauth/token",
        ClientID:     "analytics",
        ClientSecret: "${COLLECTOR_CLIENT_SECRET}",
        Scopes:       []string{"events:write"},
    },

    ProviderConfig: provider.ProviderConfig{
        // How APIKey, Auth.ClientSecret and Auth.RefreshToken are read.
        SecretType: provider.SecretEnvVar,

        // Batching
        BatchSize:      100,
        FlushInterval:  10 * time.Second,
        MaxQueueSize:   10_000,
        OverflowPolicy: provider.OverflowDropOldest,

        // Retry on 429 and 5xx
        RetryConfig: provider.RetryConfig{MaxRetries: 3, InitialBackoff: 100 * time.Millisecond},

        // Requests per second, for every endpoint together
        RateLimitConfig: provider.RateLimitConfig{RequestsPerSecond: 30},

        Timeout: 30 * time.Second,
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { GenericHttpProvider } from '@dejanradmanovic/event-spec-provider-generic-http';

const collector = new GenericHttpProvider({
  baseUrl: 'https://collector.internal/api',

  // Where each operation goes. Unset ones keep their default (/track, /identify, …).
  endpoints: {
    track: '/v1/track/custom', // https://collector.internal/api/v1/track/custom
    alias: 'https://identity.internal/merge', // an absolute URL is used as is
  },

  method: 'POST', // or 'PUT'
  headers: { 'X-Tenant': 'acme' },

  // One event per request, as a bare JSON object, instead of a batch.
  singleEvent: false,

  // OAuth 2.0 access tokens, fetched and refreshed by the provider.
  auth: {
    tokenUrl: 'https://auth.internal/oauth/token',
    clientId: 'analytics',
    clientSecret: process.env.COLLECTOR_CLIENT_SECRET,
    scopes: ['events:write'],
  },

  // Batching
  batchSize: 100,
  flushIntervalMs: 10_000,
  maxQueueSize: 10_000,
  overflowPolicy: 'drop_oldest',

  // Retry on 429 and 5xx
  retryConfig: { maxRetries: 3, initialBackoffMs: 100 },

  // Requests per second, for every endpoint together
  rateLimitConfig: { requestsPerSecond: 30 },

  timeoutMs: 30_000,
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.OverflowPolicy
import io.eventspec.analytics.ProviderConfig
import io.eventspec.analytics.RateLimitConfig
import io.eventspec.analytics.RetryConfig
import io.eventspec.analytics.generichttp.Endpoints
import io.eventspec.analytics.generichttp.GenericHttpConfig
import io.eventspec.analytics.generichttp.GenericHttpProvider
import io.eventspec.analytics.generichttp.OAuth2Config

val collector = GenericHttpProvider(GenericHttpConfig(
    baseUrl = "https://collector.internal/api",

    // Where each operation goes. Unset ones keep their default (/track, /identify, …).
    endpoints = Endpoints(
        track = "/v1/track/custom",                // https://collector.internal/api/v1/track/custom
        alias = "https://identity.internal/merge", // an absolute URL is used as is
    ),

    method = "POST", // or "PUT"
    headers = mapOf("X-Tenant" to "acme"),

    // One event per request, as a bare JSON object, instead of a batch.
    singleEvent = false,

    // OAuth 2.0 access tokens, fetched and refreshed by the provider.
    auth = OAuth2Config(
        tokenUrl = "https://auth.internal/oauth/token",
        clientId = "analytics",
        clientSecret = System.getenv("COLLECTOR_CLIENT_SECRET"),
        scopes = listOf("events:write"),
    ),

    timeoutMs = 30_000,

    providerConfig = ProviderConfig(
        // Batching
        batchSize = 100,
        flushIntervalMs = 10_000,
        maxQueueSize = 10_000,
        overflowPolicy = OverflowPolicy.DROP_OLDEST,

        // Retry on 429 and 5xx
        retryConfig = RetryConfig(maxRetries = 3, initialBackoffMs = 100),

        // Requests per second, for every endpoint together
        rateLimitConfig = RateLimitConfig(requestsPerSecond = 30),
    ),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecGenericHTTP

let collector = try GenericHTTPProvider(config: GenericHTTPConfig(
    baseURL: "https://collector.internal/api",

    // Where each operation goes. Unset ones keep their default (/track, /identify, …).
    endpoints: GenericHTTPEndpoints(
        track: "/v1/track/custom",                 // https://collector.internal/api/v1/track/custom
        alias: "https://identity.internal/merge"   // an absolute URL is used as is
    ),

    method: "POST", // or "PUT"
    headers: ["X-Tenant": "acme"],

    // One event per request, as a bare JSON object, instead of a batch.
    singleEvent: false,

    // OAuth 2.0 access tokens, fetched and refreshed by the provider.
    auth: OAuth2Config(
        tokenURL: "https://auth.internal/oauth/token",
        clientId: "analytics",
        clientSecret: collectorClientSecret, // from your keychain or configuration
        scopes: ["events:write"]
    ),

    providerConfig: ProviderConfig(
        // Batching
        batchSize: 100,
        flushInterval: 10,
        maxQueueSize: 10_000,
        overflowPolicy: .dropOldest,

        // Retry on 429 and 5xx
        retry: RetryConfig(maxRetries: 3, initialBackoff: 0.1),

        // Requests per second, for every endpoint together
        rateLimit: RateLimitConfig(requestsPerSecond: 30),

        timeout: 30
    )
))
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import (
    OverflowPolicy,
    ProviderConfig,
    RateLimitConfig,
    RetryConfig,
    SecretType,
)
from event_spec_generic_http import (
    Endpoints,
    GenericHttpConfig,
    GenericHttpProvider,
    OAuth2,
)

collector = GenericHttpProvider(
    GenericHttpConfig(
        base_url="https://collector.internal/api",
        # Where each operation goes. Unset ones keep their default (/track, /identify, …).
        endpoints=Endpoints(
            track="/v1/track/custom",  # https://collector.internal/api/v1/track/custom
            alias="https://identity.internal/merge",  # an absolute URL is used as is
        ),
        method="POST",  # or "PUT"
        headers={"X-Tenant": "acme"},
        # One event per request, as a bare JSON object, instead of a batch.
        single_event=False,
        # OAuth 2.0 access tokens, fetched and refreshed by the provider.
        auth=OAuth2(
            token_url="https://auth.internal/oauth/token",
            client_id="analytics",
            client_secret="COLLECTOR_CLIENT_SECRET",
            scopes=("events:write",),
        ),
        # How api_key, auth.client_secret and auth.refresh_token are read.
        secret_type=SecretType.ENV_VAR,
        provider_config=ProviderConfig(
            # Batching
            batch_size=100,
            flush_interval=10.0,
            max_queue_size=10_000,
            overflow_policy=OverflowPolicy.DROP_OLDEST,
            # Retry on 429 and 5xx
            retry=RetryConfig(max_retries=3, initial_backoff=0.1),
            # Requests per second, for every endpoint together
            rate_limit=RateLimitConfig(requests_per_second=30),
            timeout=30.0,
        ),
    )
)
```

</TabItem>
</Tabs>

## Endpoints

Each operation has its own endpoint. Leave an endpoint unset and it keeps its default:

| Operation | Default endpoint |
|-----------|------------------|
| `track` | `/track` |
| `identify` | `/identify` |
| `group` | `/group` |
| `page` | `/page` |
| `alias` | `/alias` |

An endpoint is either of these:

- **A path**, joined to the base URL with the base URL's own path kept. `https://collector.internal/api` with `/v1/track/custom` gives `https://collector.internal/api/v1/track/custom`.
- **An absolute `http` or `https` URL**, used exactly as given.

A query string is kept. If the base URL and a path endpoint both have one, they are combined, and the endpoint's value wins for a key they share. To send every operation to one URL, give every endpoint the same path. Each event's `type` field tells the receiver which operation it is.

Creating the provider fails if the base URL or an endpoint is missing or malformed.

## Authentication

Use at most one of these. With none, requests carry no `Authorization` header.

### API key

The API key is sent as the `Authorization` header's value, exactly as given: `Authorization: <key>`. If your receiver expects a scheme, include it in the key, such as `Bearer abc123` or `Basic dXNlcjpwYXNz`. Where the SDK supports secret types, the key can also name an environment variable or a file, as for [Amplitude](./amplitude.md#api-key).

### OAuth 2.0

OAuth 2.0 settings make the provider fetch access tokens from an OAuth 2.0 token endpoint and sends each request with `Authorization: Bearer <token>`. The provider never needs a user to sign in, so it supports two grants:

| Grant | Needs |
|-------|-------|
| `client_credentials` (default) | A client ID, usually a client secret |
| `refresh_token` | A client ID and a refresh token |

How tokens are handled:

- **Caching and refresh.** The token is fetched before the first request and cached. It is refreshed shortly before it expires: 60 seconds before, or a tenth of its lifetime early if that's shorter. When the token endpoint gives no `expires_in`, the token is used until an endpoint rejects it.
- **Rejected tokens.** When an endpoint answers 401, the provider refreshes the token and sends the request once more; this doesn't count as a retry. A second 401 fails the request.
- **One refresh at a time.** Requests that need a token while it is being refreshed wait for that refresh.
- **Client authentication.** With a client secret, `client_id` and `client_secret` go to the token endpoint as HTTP Basic credentials. Set client authentication to `post` to send them as form fields instead. Without a secret, `client_id` is sent as a form field.
- **Extra fields.** The scopes go in the request's `scope` field. The params add any other form fields your server needs, such as `audience`.
- **Rotated refresh tokens.** When the token endpoint returns a new refresh token, the provider uses it from then on. The old one may stop working, so give the provider a refresh token callback to store the new one: on restart, configure the stored token.
- **Token endpoint errors.** 429 and 5xx responses are retried with backoff. Any other error fails the requests waiting for the token, and the next request tries again.

### Your own tokens

For any other way of getting tokens, give a token source: a function that returns an access token and when it expires. It is called and cached the same way as OAuth 2.0 tokens, and called again after a 401.

<Tabs>
<TabItem value="go" label="Go">

```go
collector, err := generichttp.New(generichttp.Config{
    BaseURL: "https://collector.internal/api",
    TokenSource: func(ctx context.Context) (generichttp.Token, error) {
        tok, expiresAt, err := fetchCollectorToken(ctx) // your code
        return generichttp.Token{AccessToken: tok, Expiry: expiresAt}, err
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
const collector = new GenericHttpProvider({
  baseUrl: 'https://collector.internal/api',
  tokenSource: async () => {
    const { token, expiresAt } = await fetchCollectorToken(); // your code
    return { accessToken: token, expiresAt };
  },
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.generichttp.Token

val collector = GenericHttpProvider(GenericHttpConfig(
    baseUrl = "https://collector.internal/api",
    tokenSource = {
        val (token, expiresAt) = fetchCollectorToken() // your code
        Token(accessToken = token, expiresAt = expiresAt)
    },
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
let collector = try GenericHTTPProvider(config: GenericHTTPConfig(
    baseURL: "https://collector.internal/api",
    tokenSource: {
        let (token, expiresAt) = try await fetchCollectorToken() // your code
        return GenericHTTPToken(accessToken: token, expiresAt: expiresAt)
    }
))
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec_generic_http import GenericHttpConfig, GenericHttpProvider, Token


def collector_token() -> Token:
    token, expires_at = fetch_collector_token()  # your code
    return Token(token, expires_at)


collector = GenericHttpProvider(
    GenericHttpConfig(base_url="https://collector.internal/api", token_source=collector_token)
)
```

The token source is called from the thread that sends, so it may block.

</TabItem>
</Tabs>

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| Base URL | required | Absolute `http` or `https` URL that the endpoints are resolved against |
| Endpoints | `/track`, `/identify`, … | Where each operation goes; see [Endpoints](#endpoints) |
| Method | `POST` | `POST` or `PUT`, for every endpoint |
| Headers | none | Extra request headers. `Content-Type` is always `application/json`, and `Authorization` can't be set together with an API key, OAuth 2.0 or a token source |
| Single event | off | Send each event in its own request as a bare JSON object |
| API key | none | Sent as the `Authorization` header's value, as is; include a scheme such as `Bearer` if your receiver expects one |
| OAuth 2.0 | none | See [OAuth 2.0](#oauth-20) |
| Token source | none | See [Your own tokens](#your-own-tokens) |
| Batch size | 100 | Most events in one request |
| Flush interval | 10 seconds | How often queued events are sent |
| Max queue size | 10,000 | Most queued events before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Requests per second | 30 | The rate limit, token requests not included |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes). It applies to the endpoints and the token endpoint |

Secrets never appear in the provider's errors or logs, or when you print its configuration. This covers the API key, header values, the client secret, refresh and access tokens, and credentials or query values in a URL.

## In a browser

When the provider runs in a browser, two things matter:

- **CORS.** The receiver must allow requests from your site's origin. With `PUT`, an `Authorization` header or headers of your own, the browser sends a preflight `OPTIONS` request first, and the receiver's response must allow that method and those headers. The token endpoint needs the same.
- **Secrets.** Anything in a browser bundle is public. Don't give a browser build an API key, client secret or refresh token that must stay private. Have your backend issue a short-lived token instead, and fetch it in a token source.

## Destination config (YAML)

On the registry server, declare the destination in YAML. `endpoints`, `headers` and `auth` are nested maps, and any string at any level can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/collector.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: collector
provider: generic-http
config:
  base_url: https://collector.internal/api
  endpoints:
    track: /v1/track/custom
  headers:
    X-Tenant: acme
  auth:
    type: oauth2
    token_url: https://auth.internal/oauth/token
    client_id: analytics
    client_secret: "${COLLECTOR_CLIENT_SECRET}"
    scopes: events:write
```

| Config key | Type | Description |
|------------|------|-------------|
| `base_url` | string | Required. The base URL |
| `endpoints` | map | `track`, `identify`, `group`, `page`, `alias`: a path or an absolute URL each |
| `method` | string | `POST` or `PUT` |
| `headers` | map | Header names and values |
| `single_event` | boolean | Single-event mode |
| `api_key` | string | The API key |
| `auth` | map | `type: oauth2` with `token_url`, `client_id`, `client_secret`, `grant_type` (`client_credentials` or `refresh_token`), `refresh_token`, `scopes` (a list, or one space-separated string), `params` (a map) and `client_auth` (`basic` or `post`) |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through, endpoints and token endpoint alike |

In the registry UI's destination form, set a nested value with a dotted key, such as `endpoints.track` or `auth.client_secret`.

The server can't store a refresh token that the token endpoint rotates. It uses the new token until it restarts, and logs a warning that names the destination, so you can update `refresh_token`.

:::warning Destination editors choose where the server sends requests
A destination's `base_url`, endpoints and `token_url` can point anywhere the registry server can reach, internal addresses included. Sending to internal collectors is a main use of this provider, so the server doesn't block them. Only give destination edit access to people you trust with the server's network position.
:::

## The HTTP contract

This is what a receiver gets, and what it must answer.

### Requests

Each request goes to the endpoint of its operation, with the configured method, `Content-Type: application/json` and your headers. A request holds one operation's events: when a flush has several operations queued, it sends one request per operation, in the order track, identify, group, page, alias. A request holds at most the batch size of events:

```json
{
  "batch": [
    {
      "type": "track",
      "message_id": "6f1c…",
      "timestamp": "2026-01-01T12:00:00.123Z",
      "event_name": "Product Viewed",
      "user_id": "user-1",
      "anonymous_id": "anon-1",
      "properties": { "product_id": "sku-1" },
      "context": { "locale": "en-US", "session_id": "sess-abc" }
    }
  ]
}
```

In single-event mode, each request's body is one event object, without the `batch` wrapper.

### Event fields

Every event has these fields:

| Field | Description |
|-------|-------------|
| `type` | `track`, `identify`, `group`, `page` or `alias` |
| `message_id` | Unique per call. It stays the same when a request is retried, so a receiver can drop duplicates |
| `timestamp` | When the call was made: UTC, millisecond precision |
| `context` | The message context; see below. `{}` when empty |

Each operation adds its own fields:

| Operation | Fields |
|-----------|--------|
| `track` | `event_name`, `user_id`, `anonymous_id`, `properties` |
| `identify` | `user_id`, `anonymous_id`, `traits` |
| `group` | `user_id`, `anonymous_id`, `group_id`, `traits` |
| `page` | `user_id`, `anonymous_id`, `name`, `properties` |
| `alias` | `user_id`, `previous_id` |

An empty `user_id`, `anonymous_id`, `message_id` or `event_name` is left out. `properties` and `traits` are always objects, `{}` when empty. Property values keep their JSON types.

`context` holds the standard context fields under their usual names: `library`, `app`, `device`, `os`, `network`, `screen` (objects), and `locale`, `timezone`, `user_agent`, `ip` (strings). Any other context property, such as `session_id`, sits beside them under its own name.

### Responses

| Response | What the provider does |
|----------|------------------------|
| Any 2xx | Success. The body is ignored |
| 429, 500, 502, 503, 504 | Retried with exponential backoff, with the same body and `message_id` |
| 401 | With OAuth 2.0 or a token source: refreshes the token and sends once more. Otherwise a failure |
| 3xx | A failure. Redirects are not followed, so headers and tokens never go to another address |
| Anything else | A failure, without retry |

## Supported operations

`track`, `identify`, `group`, `page` and `alias` are all supported. See the [capability matrix](./index.md).
