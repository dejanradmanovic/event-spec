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
event-spec-provider-amplitude = { module = "io.event-spec:kotlin-provider-amplitude", version = "0.1.0" }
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
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "0.5.2"),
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

## Full configuration (Go)

```go
amp, err := amplitude.New(amplitude.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${AMPLITUDE_API_KEY}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain to bypass ad-blockers
        ProxyURL:  "https://analytics.yourcompany.com/amp",
        ProxyMode: provider.ProxyReverseProxy,

        // Batching
        BatchSize:     100,
        FlushInterval: 5 * time.Second,
        MaxQueueSize:  10_000,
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
    },
})
```

## Full configuration (Swift)

```swift
import EventSpecAmplitude
import EventSpecAnalytics

let amplitude = try AmplitudeProvider(config: AmplitudeConfig(
    apiKey: "YOUR_AMPLITUDE_API_KEY",
    providerConfig: ProviderConfig(
        // Proxy through your domain to bypass ad-blockers
        proxyURL: "https://analytics.yourcompany.com/amp",
        proxyMode: .reverseProxy,

        // Batching (seconds)
        batchSize: 100,
        flushInterval: 5,
        maxQueueSize: 10_000,
        overflowPolicy: .dropOldest,

        // Retry (seconds); maxRetries: 0 turns retries off
        retry: RetryConfig(
            maxRetries: 3,
            initialBackoff: 0.1,
            maxBackoff: 30,
            multiplier: 2,
            jitter: true
        ),

        // Rate limiting; requestsPerSecond: 0 turns it off
        rateLimit: RateLimitConfig(requestsPerSecond: 30),

        // Per-request timeout (seconds)
        timeout: 30
    )
))
```

Track events are queued and sent in batches. Identify, group and alias are sent right away, so profile and identity changes reach Amplitude before the events that depend on them. Call `try await client.flush()` before your app is suspended or exits to send what is still queued.

To use your own HTTP stack, or a fake one in tests, pass `transport:` with any type that conforms to `HTTPTransport`.

## Configuration reference

### Secret management

| `SecretType` | Behavior |
|-------------|---------|
| `SecretEnvVar` | Reads the API key from the environment variable named by `APIKey` (e.g. `APIKey: "${AMPLITUDE_API_KEY}"`) |
| `SecretPlain` | Uses `APIKey` as the literal key value (not recommended in production) |

The Swift provider takes the key value directly (`AmplitudeConfig(apiKey:)`); read it from wherever your app keeps configuration.

### Proxy modes

| `ProxyMode` | Behavior |
|------------|---------|
| `ProxyNone` | Sends directly to `api2.amplitude.com` |
| `ProxyReverseProxy` | Routes through `ProxyURL` (your reverse proxy forwards to Amplitude) |

In Swift the modes are `.direct`, `.reverseProxy` (keeps Amplitude's path under your proxy URL, e.g. `https://analytics.yourcompany.com/amp/batch`), and `.custom` (sends to the proxy URL exactly as given).

The proxy mode is used to bypass browser ad-blockers in client-side applications by routing analytics through your own domain.

### Overflow policies

| `OverflowPolicy` | Behavior |
|-----------------|---------|
| `OverflowDropOldest` | Drops oldest buffered events when queue is full |
| `OverflowDropNewest` | Drops new events when queue is full (back pressure) |
| `OverflowBlock` | Blocks the caller until queue space is available |

Swift supports `.dropOldest` and `.dropNewest`.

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
