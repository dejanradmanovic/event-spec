---
sidebar_position: 2.45
---

# Segment Provider

The Segment provider sends every call to [Segment](https://segment.com) through its HTTP Tracking API, in batches, to the workspace's US or EU region. Segment then forwards the data to the destinations connected to the source. It works in web apps and on servers, and batches, retries and rate-limits like the other providers.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The Segment provider is included in the module at `provider/segment`. It uses only the standard library.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-segment
```

It needs `@dejanradmanovic/event-spec-api` and sends with `fetch`, in browsers and in Node.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-segment = { module = "io.event-spec:kotlin-provider-segment", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.segment)
}
```

It needs `io.event-spec:kotlin-api` and uses no Segment SDK.

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecSegment` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecSegment`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecSegment", package: "event-spec"),
        ]
    ),
]
```

It sends with `URLSession`, uses no Segment SDK and adds no package dependency.

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-segment` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too, and uses only the standard library:

```bash
# uv
uv add event-spec-segment

# pip
pip install event-spec-segment
```

</TabItem>
</Tabs>

## Basic setup

The provider needs the write key of a Segment source. Create an HTTP API source in Segment and copy the write key from its settings.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/segment"
)

sg, err := segment.New(segment.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${SEGMENT_WRITE_KEY}",
        SecretType: provider.SecretEnvVar,
    },
    Host: segment.EUHost, // for a workspace in Segment's EU region
})
```

`New` returns an error if the write key can't be read or the configuration is invalid.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { EU_HOST, SegmentProvider } from '@dejanradmanovic/event-spec-provider-segment';

const segment = new SegmentProvider({
  apiKey: 'YOUR_WRITE_KEY',
  host: EU_HOST, // for a workspace in Segment's EU region
});
```

The constructor throws if the configuration is invalid.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.segment.SegmentConfig
import io.eventspec.analytics.segment.SegmentProvider

val segment = SegmentProvider(SegmentConfig(
    apiKey = "YOUR_WRITE_KEY",
    host = SegmentConfig.EU_HOST, // for a workspace in Segment's EU region
))
```

The constructor throws `IllegalArgumentException` if the configuration is invalid.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecSegment

let segment = try SegmentProvider(
    config: SegmentConfig(
        apiKey: "YOUR_WRITE_KEY",
        host: SegmentConfig.euHost  // for a workspace in Segment's EU region
    ))
```

The initializer throws `SegmentError.invalidConfiguration` if the configuration is invalid.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec_segment import EU_HOST, SegmentConfig, SegmentProvider

segment = SegmentProvider(
    SegmentConfig(
        api_key="YOUR_WRITE_KEY",
        host=EU_HOST,  # for a workspace in Segment's EU region
    )
)
```

The constructor raises `ConfigError`, a `ValueError`, if the configuration is invalid, and `SecretError` if the write key can't be read.

</TabItem>
</Tabs>

## Full configuration

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/segment"
)

sg, err := segment.New(segment.Config{
    // Segment API host: segment.USHost or segment.EUHost
    Host: segment.USHost,

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${SEGMENT_WRITE_KEY}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain to bypass ad-blockers (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/segment",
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
        },

        // Rate limiting
        RateLimitConfig: provider.RateLimitConfig{
            RequestsPerSecond: 30,
        },

        Timeout: 30 * time.Second,
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { SegmentProvider, US_HOST } from '@dejanradmanovic/event-spec-provider-segment';

const segment = new SegmentProvider({
  apiKey: process.env.SEGMENT_WRITE_KEY!,

  // Segment API host: US_HOST or EU_HOST
  host: US_HOST,

  // Proxy through your domain to bypass ad-blockers (default: direct)
  proxyUrl: 'https://analytics.yourcompany.com/segment',
  proxyMode: 'reverse_proxy',

  // Batching
  batchSize: 100,
  flushIntervalMs: 10_000,
  maxQueueSize: 10_000,
  overflowPolicy: 'drop_oldest',

  // Retry
  retryConfig: { maxRetries: 3, initialBackoffMs: 100, maxBackoffMs: 30_000 },

  // Rate limiting
  rateLimitConfig: { requestsPerSecond: 30 },

  timeoutMs: 30_000,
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
import io.eventspec.analytics.segment.SegmentConfig
import io.eventspec.analytics.segment.SegmentProvider

val segment = SegmentProvider(SegmentConfig(
    apiKey = System.getenv("SEGMENT_WRITE_KEY"),

    // Segment API host: SegmentConfig.US_HOST or EU_HOST
    host = SegmentConfig.US_HOST,

    timeoutMs = 30_000,

    providerConfig = ProviderConfig(
        // Proxy through your domain to bypass ad-blockers (default: direct)
        proxyUrl = "https://analytics.yourcompany.com/segment",
        proxyMode = ProxyMode.REVERSE_PROXY,

        // Batching
        batchSize = 100,
        flushIntervalMs = 10_000,
        maxQueueSize = 10_000,
        overflowPolicy = OverflowPolicy.DROP_OLDEST,

        // Retry
        retryConfig = RetryConfig(maxRetries = 3, initialBackoffMs = 100, maxBackoffMs = 30_000),

        // Rate limiting
        rateLimitConfig = RateLimitConfig(requestsPerSecond = 30),
    ),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecSegment
import Foundation

let segment = try SegmentProvider(
    config: SegmentConfig(
        apiKey: ProcessInfo.processInfo.environment["SEGMENT_WRITE_KEY"] ?? "",

        // Segment API host: SegmentConfig.usHost or .euHost
        host: SegmentConfig.usHost,

        providerConfig: ProviderConfig(
            // Proxy through your domain to bypass ad-blockers (default: direct)
            proxyURL: "https://analytics.yourcompany.com/segment",
            proxyMode: .reverseProxy,

            // Batching
            batchSize: 100,
            flushInterval: 10,
            maxQueueSize: 10_000,
            overflowPolicy: .dropOldest,

            // Retry
            retry: RetryConfig(maxRetries: 3, initialBackoff: 0.1, maxBackoff: 30),

            // Rate limiting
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
    ProxyMode,
    RateLimitConfig,
    RetryConfig,
    SecretType,
)
from event_spec_segment import US_HOST, SegmentConfig, SegmentProvider

segment = SegmentProvider(
    SegmentConfig(
        # The write key is read as secret_type says
        api_key="${SEGMENT_WRITE_KEY}",
        secret_type=SecretType.ENV_VAR,
        # Segment API host: US_HOST or EU_HOST
        host=US_HOST,
        provider_config=ProviderConfig(
            # Proxy through your domain to bypass ad-blockers (default: direct)
            proxy_url="https://analytics.yourcompany.com/segment",
            proxy_mode=ProxyMode.REVERSE_PROXY,
            # Batching
            batch_size=100,
            flush_interval=10.0,
            max_queue_size=10_000,
            overflow_policy=OverflowPolicy.DROP_OLDEST,
            # Retry
            retry=RetryConfig(max_retries=3, initial_backoff=0.1, max_backoff=30.0),
            # Rate limiting
            rate_limit=RateLimitConfig(requests_per_second=30),
            timeout=30.0,
        ),
    )
)
```

</TabItem>
</Tabs>

## Hosts and authentication

The provider posts batches to `/v1/batch` on the host, with the write key in an `Authorization: Basic` header, as Segment's own libraries do. The write key isn't a secret in the way a password is: Segment's browser library ships it in every web page. It still never appears in the provider's errors or logs, or when you print its configuration.

The host is the API host for your workspace's region. A write key works only with its own region's host.

| Workspace region | Host |
|------------------|------|
| US (default) | `https://api.segment.io` |
| EU | `https://events.eu1.segmentapis.com` |

A path in the host is kept, so a reverse proxy that serves Segment under a path, such as `https://example.com/segment`, works as a host too. In a web app, a reverse proxy on your own domain also keeps ad-blockers from dropping events.

## How calls map to Segment

Each call becomes one message of the [Segment Spec](https://segment.com/docs/connections/spec/) type of the same name:

| Call | Message | Carries |
|------|---------|---------|
| `track` | `track` | `event` and `properties` |
| `identify` | `identify` | `traits` |
| `group` | `group` | `groupId` and `traits` |
| `page` | `page` | `name`, when the call has one, and `properties` |
| `alias` | `alias` | `previousId`, which Segment links to `userId` |

Every message carries:

| Field | Value |
|-------|-------|
| `messageId` | The call's message ID, which Segment deduplicates by; a random UUID when the call has none |
| `timestamp` | The call's timestamp, in UTC with milliseconds |
| `userId`, `anonymousId` | The call's IDs, when set. `alias` carries only `userId` |
| `context` | The call's context |

Properties and traits are sent as they are, nested objects and lists included, and numbers stay numbers. A call without properties or traits sends an empty object.

Each request also carries `sentAt`, the time it was sent, which Segment uses to correct the timestamps for the clock of the machine that sent them.

The call's context goes into Segment's `context` object under Segment's own names: `library`, `app`, `device`, `os`, `network` and `screen` as they are, then `locale`, `timezone`, `userAgent` and `ip`. Other context attributes are added under their own names, without replacing any of those.

A call Segment would reject fails at once instead of in a later batch:

- `track`, `identify`, `page` and `group` without a user ID or an anonymous ID;
- `group` without a group ID;
- `alias` without a user ID and a previous ID;
- a message larger than 32 KB as JSON, Segment's limit.

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| Write key | required | The source's write key. Where the SDK supports it, read as the secret type says: inline, from an environment variable or from a file |
| Host | `https://api.segment.io` | See [Hosts and authentication](#hosts-and-authentication) |
| Batch size | 100 | Most messages in one request. A request is also kept under 500 KB, Segment's limit, so a batch of large messages is split |
| Flush interval | 10 seconds | How often queued calls are sent |
| Max queue size | 10,000 | Most queued calls before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Retries | 3 | How often a failed request is sent again, with exponential backoff |
| Requests per second | 30 | The rate limit. Segment documents no fixed request limit for its tracking API; this keeps a burst of flushes modest |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes) |

### Responses

| Response | What the provider does |
|----------|------------------------|
| 2xx | Success |
| 429, 500, 502, 503, 504 | Retried with exponential backoff, with the same body |
| 408, 410, 460 | Retried the same way, as Segment's own libraries do |
| 400 | A failure, without retry: Segment found the batch malformed or too large |
| 401, 403 | A failure: Segment rejected the write key, or the host isn't the workspace's region |
| 413 | A failure: the request is too large. Lower the batch size |
| 3xx | A failure. Redirects are not followed, so the write key never goes to another address |
| Anything else | A failure, without retry |

## Destination config (YAML)

On the registry server, declare the destination in YAML. Any string can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/segment.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: segment
provider: segment
config:
  api_key: "${SEGMENT_WRITE_KEY}"
  host: https://events.eu1.segmentapis.com
```

| Config key | Type | Description |
|------------|------|-------------|
| `api_key` | string | Required. The source's write key |
| `host` | string | The API host |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through |

## Supported operations

`track`, `identify`, `group`, `page` and `alias` are all supported. See the [capability matrix](./index.md).
