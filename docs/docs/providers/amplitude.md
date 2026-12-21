---
sidebar_position: 2
---

# Amplitude Provider

The Amplitude provider delivers events to the [Amplitude HTTP API v2](https://www.docs.developers.amplitude.com/analytics/apis/http-v2-api/) using batching, retry, and optional reverse-proxy support.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The Amplitude provider is included in the module at `provider/amplitude`.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-amplitude
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-amplitude = { module = "io.event-spec:kotlin-provider-amplitude", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.amplitude)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecAmplitude` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecAmplitude`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecAmplitude", package: "event-spec"),
        ]
    ),
]
```

</TabItem>
</Tabs>

## Basic setup

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/amplitude"
)

amp, err := amplitude.New(amplitude.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${AMPLITUDE_API_KEY}",
        SecretType: provider.SecretEnvVar,
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { AmplitudeProvider } from '@dejanradmanovic/event-spec-provider-amplitude';

const amp = new AmplitudeProvider({
    apiKey: process.env.AMPLITUDE_API_KEY!,
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.amplitude.AmplitudeConfig
import io.eventspec.analytics.amplitude.AmplitudeProvider

val amp = AmplitudeProvider(AmplitudeConfig(
    apiKey = System.getenv("AMPLITUDE_API_KEY")!!,
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAmplitude

let amplitude = try AmplitudeProvider(config: AmplitudeConfig(apiKey: "YOUR_AMPLITUDE_API_KEY"))
```

The initializer throws only if the endpoint or proxy URL is malformed.

:::note API keys in apps
An Amplitude API key bundled into an iOS or macOS app can be read by anyone who has the app. If that matters to you, send events through the [event-spec server provider](./event-spec.md) instead: the app then holds only an event-spec key, and the Amplitude key stays on your server.
:::

</TabItem>
</Tabs>

## Full configuration

Every option below is optional except the API key; the values shown are the defaults unless noted.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/amplitude"
)

amp, err := amplitude.New(amplitude.Config{
    // Amplitude batch API URL
    Endpoint: "https://api2.amplitude.com/batch",

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${AMPLITUDE_API_KEY}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain to bypass ad-blockers (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/amp",
        ProxyMode: provider.ProxyReverseProxy,

        // Batching
        BatchSize:      100,
        FlushInterval:  10 * time.Second,
        MaxQueueSize:   10_000,
        OverflowPolicy: provider.OverflowDropOldest,

        // Retry
        RetryConfig: provider.RetryConfig{
            MaxRetries:     3,
            InitialBackoff: 100 * time.Millisecond,
            MaxBackoff:     30 * time.Second,
            Multiplier:     2.0,
            Jitter:         true,
        },

        // Rate limiting
        RateLimitConfig: provider.RateLimitConfig{
            RequestsPerSecond: 30,
        },

        // Per-request timeout
        Timeout: 30 * time.Second,
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { AmplitudeProvider } from '@dejanradmanovic/event-spec-provider-amplitude';

const amp = new AmplitudeProvider({
    apiKey: process.env.AMPLITUDE_API_KEY!,

    // Amplitude batch API URL
    endpoint: 'https://api2.amplitude.com/batch',

    // Proxy through your domain to bypass ad-blockers (default: direct)
    proxyUrl: 'https://analytics.yourcompany.com/amp',
    proxyMode: 'reverse_proxy',

    // Batching
    batchSize: 100,
    flushIntervalMs: 10_000,
    maxQueueSize: 10_000,
    overflowPolicy: 'drop_oldest',

    // Retry
    retryConfig: {
        maxRetries: 3,
        initialBackoffMs: 100,
        maxBackoffMs: 30_000,
        multiplier: 2,
        jitter: true,
    },

    // Rate limiting (default: unlimited)
    rateLimitConfig: {
        requestsPerSecond: 30,
    },
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.OverflowPolicy
import io.eventspec.analytics.ProviderConfig
import io.eventspec.analytics.ProxyMode
import io.eventspec.analytics.RateLimitConfig
import io.eventspec.analytics.RetryConfig
import io.eventspec.analytics.amplitude.AmplitudeConfig
import io.eventspec.analytics.amplitude.AmplitudeProvider

val amp = AmplitudeProvider(AmplitudeConfig(
    apiKey = System.getenv("AMPLITUDE_API_KEY")!!,

    // Amplitude batch API URL
    endpoint = "https://api2.amplitude.com/batch",

    providerConfig = ProviderConfig(
        // Proxy through your domain to bypass ad-blockers (default: DIRECT)
        proxyUrl = "https://analytics.yourcompany.com/amp",
        proxyMode = ProxyMode.REVERSE_PROXY,

        // Batching
        batchSize = 100,
        flushIntervalMs = 10_000,
        maxQueueSize = 10_000,
        overflowPolicy = OverflowPolicy.DROP_OLDEST,

        // Retry
        retryConfig = RetryConfig(
            maxRetries = 3,
            initialBackoffMs = 100,
            maxBackoffMs = 30_000,
            multiplier = 2.0,
            jitter = true,
        ),

        // Rate limiting (default: 0 = unlimited)
        rateLimitConfig = RateLimitConfig(requestsPerSecond = 30),
    ),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAmplitude
import EventSpecAnalytics

let amplitude = try AmplitudeProvider(config: AmplitudeConfig(
    apiKey: "YOUR_AMPLITUDE_API_KEY",

    // Amplitude batch API URL
    endpoint: "https://api2.amplitude.com/batch",

    providerConfig: ProviderConfig(
        // Proxy through your domain to bypass ad-blockers (default: .direct)
        proxyURL: "https://analytics.yourcompany.com/amp",
        proxyMode: .reverseProxy,

        // Batching (seconds)
        batchSize: 100,
        flushInterval: 10,
        maxQueueSize: 10_000,
        overflowPolicy: .dropOldest,

        // Retry (seconds)
        retry: RetryConfig(
            maxRetries: 3,
            initialBackoff: 0.1,
            maxBackoff: 30,
            multiplier: 2,
            jitter: true
        ),

        // Rate limiting
        rateLimit: RateLimitConfig(requestsPerSecond: 30),

        // Per-request timeout (seconds)
        timeout: 30
    )
))
```

To use your own HTTP stack, or a fake one in tests, pass `transport:` with any type that conforms to `HTTPTransport`.

</TabItem>
</Tabs>

Track events are queued and sent in batches of `batchSize`, at least every flush interval. Identify, group and alias are sent right away, so profile and identity changes reach Amplitude before the events that depend on them. Call `flush()` on the client before your process or app exits to send what is still queued.

## Configuration reference

Durations are `time.Duration` in Go, milliseconds in TypeScript and Kotlin (the `…Ms` fields), and seconds in Swift.

### API key

| Language | How the key is supplied |
|----------|-------------------------|
| Go | `APIKey`, interpreted according to `SecretType` (below) |
| TypeScript, Kotlin, Swift | `apiKey` is the key itself; read it from wherever your app keeps configuration |

In Go, `SecretType` decides what `APIKey` holds:

| `SecretType` | Behavior |
|-------------|---------|
| `SecretInline` (default) | `APIKey` is the literal key (fine for development; avoid committing it) |
| `SecretEnvVar` | `APIKey` names an environment variable, e.g. `"${AMPLITUDE_API_KEY}"` |
| `SecretFile` | `APIKey` is a path to a file containing the key |

### Proxy modes

| Mode | Go | TypeScript | Kotlin | Swift | Behavior |
|------|----|------------|--------|-------|----------|
| Direct (default) | `ProxyDirect` | `'direct'` | `DIRECT` | `.direct` | Sends to the endpoint |
| Reverse proxy | `ProxyReverseProxy` | `'reverse_proxy'` | `REVERSE_PROXY` | `.reverseProxy` | Swaps the endpoint's scheme and host for the proxy URL's and keeps Amplitude's path under the proxy path, e.g. `https://analytics.yourcompany.com/amp/batch` |
| Custom | `ProxyCustom` | `'custom'` | `CUSTOM` | `.custom` | Sends to the proxy URL exactly as given |

Routing analytics through your own domain keeps browser ad-blockers from dropping events in client-side applications.

### Overflow policies

What happens when a track event arrives and `maxQueueSize` events are already buffered:

| Policy | Go | TypeScript | Kotlin | Swift | Behavior |
|--------|----|------------|--------|-------|----------|
| Drop oldest (default) | `OverflowDropOldest` | `'drop_oldest'` | `DROP_OLDEST` | `.dropOldest` | Evicts the oldest buffered event |
| Drop newest | `OverflowDropNewest` | `'drop_newest'` | `DROP_NEWEST` | `.dropNewest` | Discards the incoming event |
| Block | `OverflowBlock` | — | — | — | The caller waits until there is room |

### Rate limiting and timeout

- `requestsPerSecond` caps requests to Amplitude. Go and Swift default to 30 (Amplitude's limit); TypeScript and Kotlin default to unlimited. A value of 0 means unlimited in TypeScript, Kotlin and Swift; in Go it means the default of 30.
- The per-request timeout is 30 seconds in Go and Swift, set with `Timeout` / `timeout`. Kotlin uses a fixed 10-second connect and 30-second read timeout; TypeScript uses the runtime's `fetch` default.

## Destination config (YAML)

When using the server registry, declare destination config in YAML:

```yaml title="destinations/amplitude.yaml"
name: amplitude
type: amplitude
config:
  api_key: "${AMPLITUDE_API_KEY}"
  batch_size: 100
  flush_interval: "5s"
```

## Supported operations

`track`, `identify`, `group` and `alias` are supported in every SDK. Amplitude has no page concept, so `page` is rejected with an unsupported-operation error (`ErrUnsupportedOperation` in Go, `ProviderError.unsupportedOperation(.page)` in Swift) instead of being silently dropped. Through the client, the call reports that provider as failed. See the [capability matrix](./index.md).
