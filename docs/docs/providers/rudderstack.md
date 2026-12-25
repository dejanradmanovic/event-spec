---
sidebar_position: 2.47
---

# RudderStack Provider

The RudderStack provider sends every call to a [RudderStack](https://www.rudderstack.com) data plane through its HTTP API, in batches. RudderStack then forwards the data to the destinations connected to the source. It works with RudderStack Cloud and with a self-hosted data plane, and batches, retries and rate-limits like the other providers.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The RudderStack provider is included in the module at `provider/rudderstack`. It uses only the standard library.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-rudderstack
```

It needs `@dejanradmanovic/event-spec-api` and sends with `fetch`.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-rudderstack = { module = "io.event-spec:kotlin-provider-rudderstack", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.rudderstack)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecRudderStack` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecRudderStack`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecRudderStack", package: "event-spec"),
        ]
    ),
]
```

It sends with `URLSession`, uses no RudderStack SDK and adds no package dependency.

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-rudderstack` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too, and uses only the standard library:

```bash
# uv
uv add event-spec-rudderstack

# pip
pip install event-spec-rudderstack
```

</TabItem>
</Tabs>

## Basic setup

The provider needs the write key of a RudderStack source and the URL of your data plane. Create an HTTP source in RudderStack, copy its write key from the source's settings, and copy the data plane URL from the **Connections** page.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/rudderstack"
)

rs, err := rudderstack.New(rudderstack.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${RUDDERSTACK_WRITE_KEY}",
        SecretType: provider.SecretEnvVar,
    },
    DataPlaneURL: "https://yourcompany.dataplane.rudderstack.com",
})
```

`New` returns an error if the write key can't be read or the configuration is invalid.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { RudderStackProvider } from '@dejanradmanovic/event-spec-provider-rudderstack';

const rudderstack = new RudderStackProvider({
  apiKey: 'YOUR_WRITE_KEY',
  dataPlaneUrl: 'https://yourcompany.dataplane.rudderstack.com',
});
```

The constructor throws if the configuration is invalid.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.rudderstack.RudderStackConfig
import io.eventspec.analytics.rudderstack.RudderStackProvider

val rudderstack = RudderStackProvider(RudderStackConfig(
    apiKey = "YOUR_WRITE_KEY",
    dataPlaneUrl = "https://yourcompany.dataplane.rudderstack.com",
))
```

The constructor throws `IllegalArgumentException` if the configuration is invalid.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecRudderStack

let rudderstack = try RudderStackProvider(
    config: RudderStackConfig(
        apiKey: "YOUR_WRITE_KEY",
        dataPlaneURL: "https://yourcompany.dataplane.rudderstack.com"
    ))
```

The initializer throws `RudderStackError.invalidConfiguration` if the configuration is invalid.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec_rudderstack import RudderStackConfig, RudderStackProvider

rudderstack = RudderStackProvider(
    RudderStackConfig(
        api_key="YOUR_WRITE_KEY",
        data_plane_url="https://yourcompany.dataplane.rudderstack.com",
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
    "github.com/dejanradmanovic/event-spec/provider/rudderstack"
)

rs, err := rudderstack.New(rudderstack.Config{
    // The workspace's data plane, or your self-hosted rudder-server (required)
    DataPlaneURL: "https://yourcompany.dataplane.rudderstack.com",

    // The channel every message carries (default: rudderstack.DefaultChannel, "server")
    Channel: "server",

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${RUDDERSTACK_WRITE_KEY}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/rudderstack",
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
import { RudderStackProvider } from '@dejanradmanovic/event-spec-provider-rudderstack';

const rudderstack = new RudderStackProvider({
  apiKey: process.env.RUDDERSTACK_WRITE_KEY!,

  // The workspace's data plane, or your self-hosted rudder-server (required)
  dataPlaneUrl: 'https://yourcompany.dataplane.rudderstack.com',

  // The channel every message carries (default: DEFAULT_CHANNEL, 'server')
  channel: 'server',

  // Proxy through your domain (default: direct)
  proxyUrl: 'https://analytics.yourcompany.com/rudderstack',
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
import io.eventspec.analytics.rudderstack.RudderStackConfig
import io.eventspec.analytics.rudderstack.RudderStackProvider

val rudderstack = RudderStackProvider(RudderStackConfig(
    apiKey = System.getenv("RUDDERSTACK_WRITE_KEY"),

    // The workspace's data plane, or your self-hosted rudder-server (required)
    dataPlaneUrl = "https://yourcompany.dataplane.rudderstack.com",

    // The channel every message carries (default: RudderStackConfig.DEFAULT_CHANNEL, "server")
    channel = "server",

    timeoutMs = 30_000,

    providerConfig = ProviderConfig(
        // Proxy through your domain (default: direct)
        proxyUrl = "https://analytics.yourcompany.com/rudderstack",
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
import EventSpecRudderStack
import Foundation

let rudderstack = try RudderStackProvider(
    config: RudderStackConfig(
        apiKey: ProcessInfo.processInfo.environment["RUDDERSTACK_WRITE_KEY"] ?? "",

        // The workspace's data plane, or your self-hosted rudder-server (required)
        dataPlaneURL: "https://yourcompany.dataplane.rudderstack.com",

        // The channel every message carries (default: RudderStackConfig.defaultChannel, "server")
        channel: "server",

        providerConfig: ProviderConfig(
            // Proxy through your domain (default: direct)
            proxyURL: "https://analytics.yourcompany.com/rudderstack",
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
from event_spec_rudderstack import RudderStackConfig, RudderStackProvider

rudderstack = RudderStackProvider(
    RudderStackConfig(
        # The write key is read as secret_type says
        api_key="${RUDDERSTACK_WRITE_KEY}",
        secret_type=SecretType.ENV_VAR,
        # The workspace's data plane, or your self-hosted rudder-server (required)
        data_plane_url="https://yourcompany.dataplane.rudderstack.com",
        # The channel every message carries (default: DEFAULT_CHANNEL, "server")
        channel="server",
        provider_config=ProviderConfig(
            # Proxy through your domain (default: direct)
            proxy_url="https://analytics.yourcompany.com/rudderstack",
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

## Data plane and authentication

The provider posts batches to `/v1/batch` on the data plane URL, with the write key in an `Authorization: Basic` header, as RudderStack's own SDKs do. The write key never appears in the provider's errors or logs, or when you print its configuration.

The data plane URL is required: RudderStack Cloud gives each workspace its own, and a self-hosted rudder-server has the URL you deployed it at. A write key works only with its own workspace's data plane. A path in the URL is kept, so a reverse proxy that serves RudderStack under a path, such as `https://example.com/rudderstack`, works too.

## How calls map to RudderStack

Each call becomes one message of the [event spec](https://www.rudderstack.com/docs/event-spec/standard-events/) type of the same name:

| Call | Message | Carries |
|------|---------|---------|
| `track` | `track` | `event` and `properties` |
| `identify` | `identify` | `traits` |
| `group` | `group` | `groupId` and `traits` |
| `page` | `page` | `name`, when the call has one, and `properties` |
| `alias` | `alias` | `previousId`, which RudderStack links to `userId` |

Every message carries:

| Field | Value |
|-------|-------|
| `messageId` | The call's message ID; a random UUID when the call has none |
| `channel` | `server`, unless the channel setting says otherwise |
| `originalTimestamp` | The call's timestamp, in UTC with milliseconds |
| `sentAt` | When the batch was sent. RudderStack sets the event's `timestamp` from it and `originalTimestamp`, which corrects for the clock of the machine that sent it |
| `userId`, `anonymousId` | The call's IDs, when set. `alias` carries only `userId` |
| `context` | The call's context |

Properties and traits are sent as they are, nested objects and lists included, and numbers stay numbers. A call without properties or traits sends an empty object.

The call's context goes into RudderStack's `context` object under its own names: `library`, `app`, `device`, `os`, `network` and `screen` as they are, then `locale`, `timezone`, `userAgent` and `ip`. Other context attributes are added under their own names, without replacing any of those.

A call RudderStack would reject fails at once instead of in a later batch:

- `track`, `identify`, `page` and `group` without a user ID or an anonymous ID;
- `group` without a group ID;
- `alias` without a user ID and a previous ID;
- a message larger than 32 KB (32,768 bytes) as JSON, the limit RudderStack's own SDKs keep to.

RudderStack deduplicates by `messageId` only when deduplication is enabled on the data plane, so don't rely on it to drop a call sent twice.

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| Write key | required | The source's write key. Where the SDK supports it, read as the secret type says: inline, from an environment variable or from a file |
| Data plane URL | required | See [Data plane and authentication](#data-plane-and-authentication) |
| Channel | `server` | The `channel` every message carries, such as `server`, `web` or `mobile` |
| Batch size | 100 | Most messages in one request. A request is also kept under 500 KB (512,000 bytes), the limit RudderStack's own SDKs keep to, so a batch of large messages is split |
| Flush interval | 10 seconds | How often queued calls are sent |
| Max queue size | 10,000 | Most queued calls before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Retries | 3 | How often a failed request is sent again, with exponential backoff |
| Requests per second | 30 | The rate limit. RudderStack documents no fixed request limit for its HTTP API; this keeps a burst of flushes modest |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes) |

### Responses

| Response | What the provider does |
|----------|------------------------|
| 2xx | Success |
| 429, 500, 502, 503, 504 | Retried with exponential backoff, with the same body |
| 400 | A failure, without retry: RudderStack found the batch malformed |
| 401 | A failure: RudderStack rejected the write key, or it belongs to another workspace's data plane |
| 404 | A failure: the source is disabled, or the URL isn't a RudderStack data plane |
| 413 | A failure: the request is too large. Lower the batch size |
| 3xx | A failure. Redirects are not followed, so the write key never goes to another address |
| Anything else | A failure, without retry |

## Destination config (YAML)

On the registry server, declare the destination in YAML. Any string can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/rudderstack.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: rudderstack
provider: rudderstack
config:
  api_key: "${RUDDERSTACK_WRITE_KEY}"
  data_plane_url: https://yourcompany.dataplane.rudderstack.com
```

| Config key | Type | Description |
|------------|------|-------------|
| `api_key` | string | Required. The source's write key |
| `data_plane_url` | string | Required. The data plane URL |
| `channel` | string | The channel every message carries. Default: `server` |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through |

## Supported operations

`track`, `identify`, `group`, `page` and `alias` are all supported. See the [capability matrix](./index.md).
