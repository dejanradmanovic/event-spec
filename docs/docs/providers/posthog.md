---
sidebar_position: 2.3
---

# PostHog Provider

The PostHog provider sends events to [PostHog](https://posthog.com) through its capture API, on PostHog Cloud (US or EU) or a self-hosted PostHog. It batches, retries and rate-limits like the other providers.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The PostHog provider is included in the module at `provider/posthog`. It uses only the standard library.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-posthog
```

It needs `@dejanradmanovic/event-spec-api` and sends with `fetch`, in Node and in browsers.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-posthog = { module = "io.event-spec:kotlin-provider-posthog", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.posthog)
}
```

It needs `io.event-spec:kotlin-api` and uses no PostHog SDK.

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecPostHog` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecPostHog`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecPostHog", package: "event-spec"),
        ]
    ),
]
```

It sends with `URLSession` and adds no package dependency.

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-posthog` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too, and uses only the standard library:

```bash
# uv
uv add event-spec-posthog

# pip
pip install event-spec-posthog
```

</TabItem>
</Tabs>

## Basic setup

The provider needs your project API key, which PostHog shows in the project settings. It starts with `phc_`.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/posthog"
)

ph, err := posthog.New(posthog.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${POSTHOG_API_KEY}",
        SecretType: provider.SecretEnvVar,
    },
    Host: posthog.EUHost, // for a project in PostHog's EU cloud
})
```

`New` returns an error if the API key can't be read or the configuration is invalid.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { EU_HOST, PostHogProvider } from '@dejanradmanovic/event-spec-provider-posthog';

const posthog = new PostHogProvider({
  apiKey: 'phc_YOUR_PROJECT_API_KEY',
  host: EU_HOST, // for a project in PostHog's EU cloud
});
```

The constructor throws if the configuration is invalid.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.posthog.PostHogConfig
import io.eventspec.analytics.posthog.PostHogProvider

val posthog = PostHogProvider(PostHogConfig(
    apiKey = "phc_YOUR_PROJECT_API_KEY",
    host = PostHogConfig.EU_HOST, // for a project in PostHog's EU cloud
))
```

The constructor throws `IllegalArgumentException` if the configuration is invalid.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecPostHog

let posthog = try PostHogProvider(
    config: PostHogConfig(
        apiKey: "phc_YOUR_PROJECT_API_KEY",
        host: PostHogConfig.euHost  // for a project in PostHog's EU cloud
    ))
```

The initializer throws `PostHogError.invalidConfiguration` if the configuration is invalid.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import SecretType
from event_spec_posthog import EU_HOST, PostHogConfig, PostHogProvider

posthog = PostHogProvider(
    PostHogConfig(
        api_key="${POSTHOG_API_KEY}",
        secret_type=SecretType.ENV_VAR,
        host=EU_HOST,  # for a project in PostHog's EU cloud
    )
)
```

The constructor raises `ConfigError`, a `ValueError`, if the configuration is invalid, and `SecretError` if the API key can't be read.

</TabItem>
</Tabs>

Calls are queued and return without waiting for the network. A background worker sends them in batches, in the order they were made.

## Full configuration

Every option below is optional except the API key. The values shown are the defaults unless noted.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/posthog"
)

ph, err := posthog.New(posthog.Config{
    // PostHog ingestion host: posthog.USHost, posthog.EUHost or your own PostHog's URL
    Host: posthog.USHost,

    // posthog.APICaptureV1, or posthog.APIBatch for an older self-hosted PostHog
    API: posthog.APICaptureV1,

    // The group type that group calls identify
    GroupType: "company",

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${POSTHOG_API_KEY}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain to bypass ad-blockers (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/ingest",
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
import { PostHogProvider, US_HOST } from '@dejanradmanovic/event-spec-provider-posthog';

const posthog = new PostHogProvider({
  apiKey: 'phc_YOUR_PROJECT_API_KEY',

  // PostHog ingestion host: US_HOST, EU_HOST or your own PostHog's URL
  host: US_HOST,

  // 'capture_v1', or 'batch' for an older self-hosted PostHog
  api: 'capture_v1',

  // The group type that group calls identify
  groupType: 'company',

  // Proxy through your domain to bypass ad-blockers (default: direct)
  proxyUrl: 'https://analytics.yourcompany.com/ingest',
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
import io.eventspec.analytics.posthog.PostHogApi
import io.eventspec.analytics.posthog.PostHogConfig
import io.eventspec.analytics.posthog.PostHogProvider

val posthog = PostHogProvider(PostHogConfig(
    apiKey = "phc_YOUR_PROJECT_API_KEY",

    // PostHog ingestion host: PostHogConfig.US_HOST, PostHogConfig.EU_HOST or your own PostHog's URL
    host = PostHogConfig.US_HOST,

    // PostHogApi.CAPTURE_V1, or PostHogApi.BATCH for an older self-hosted PostHog
    api = PostHogApi.CAPTURE_V1,

    // The group type that group calls identify
    groupType = "company",

    timeoutMs = 30_000,

    providerConfig = ProviderConfig(
        // Proxy through your domain to bypass ad-blockers (default: direct)
        proxyUrl = "https://analytics.yourcompany.com/ingest",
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
import EventSpecPostHog

let posthog = try PostHogProvider(
    config: PostHogConfig(
        apiKey: "phc_YOUR_PROJECT_API_KEY",

        // PostHog ingestion host: PostHogConfig.usHost, .euHost or your own PostHog's URL
        host: PostHogConfig.usHost,

        // .captureV1, or .batch for an older self-hosted PostHog
        api: .captureV1,

        // The group type that group calls identify
        groupType: "company",

        providerConfig: ProviderConfig(
            // Proxy through your domain to bypass ad-blockers (default: direct)
            proxyURL: "https://analytics.yourcompany.com/ingest",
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
from event_spec_posthog import US_HOST, PostHogApi, PostHogConfig, PostHogProvider

posthog = PostHogProvider(
    PostHogConfig(
        api_key="${POSTHOG_API_KEY}",
        secret_type=SecretType.ENV_VAR,
        # PostHog ingestion host: US_HOST, EU_HOST or your own PostHog's URL
        host=US_HOST,
        # PostHogApi.CAPTURE_V1, or PostHogApi.BATCH for an older self-hosted PostHog
        api=PostHogApi.CAPTURE_V1,
        # The group type that group calls identify
        group_type="company",
        provider_config=ProviderConfig(
            # Proxy through your domain to bypass ad-blockers (default: direct)
            proxy_url="https://analytics.yourcompany.com/ingest",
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

## Hosts and APIs

The host is where your PostHog project lives:

| Project | Host |
|---------|------|
| PostHog Cloud, US (default) | `https://us.i.posthog.com` |
| PostHog Cloud, EU | `https://eu.i.posthog.com` |
| Self-hosted | Your PostHog's URL, such as `https://posthog.example.com` |

A path in the host is kept, so a reverse proxy that serves PostHog under a path, such as `https://example.com/ingest`, works as a host too.

The provider can send to either of PostHog's ingestion APIs:

- **Capture v1** (the default) sends to `/i/v1/analytics/events`, with the API key in the `Authorization` header. PostHog reports a result for every event. The provider sends again only the events PostHog asks it to retry, and reports the events PostHog drops, for example over a billing quota, as a failure. Self-hosted PostHog serves capture v1 from its October 2026 releases onward.
- **Batch** sends to the legacy `/batch/` endpoint, with the API key in the body. Use it for a self-hosted PostHog that is older than capture v1: there, capture v1 answers `404`.

## How calls map to PostHog

| Call | PostHog event | `distinct_id` | Properties |
|------|---------------|---------------|------------|
| `track` | The event's name | The user ID, else the anonymous ID | The event's properties |
| `identify` | `$identify` | The user ID | The traits under `$set`, and the anonymous ID as `$anon_distinct_id`, which merges the anonymous person into the identified one |
| `group` | `$groupidentify` | The user ID, else the anonymous ID, else `$<group type>_<group ID>` | `$group_type` (the configured group type), `$group_key` (the group ID) and the traits under `$group_set` |
| `page` | `$pageview` | The user ID, else the anonymous ID | The page's properties. A `url` property also becomes `$current_url`, a `path` property `$pathname`, and the page's name `name` |
| `alias` | `$create_alias` | The user ID | `alias`: the previous ID, which PostHog attaches to the user |

Every event carries the call's message ID as its `uuid`, which PostHog deduplicates by. A message ID that isn't a UUID becomes a UUID derived from it, the same one every time, so a retried event keeps its `uuid`.

A call PostHog would drop for lack of an ID fails at once instead: `track` and `page` without a user ID or anonymous ID, `identify` without a user ID, `group` without a group ID, and `alias` without both IDs.

The call's context is added to the properties under PostHog's standard names:

| Context | Property |
|---------|----------|
| Library name and version | `$lib`, `$lib_version` |
| App name, version, build and namespace | `$app_name`, `$app_version`, `$app_build`, `$app_namespace` |
| Device manufacturer, model, name and type | `$device_manufacturer`, `$device_model`, `$device_name`, `$device_type` |
| OS name and version | `$os_name`, `$os_version` |
| Screen width and height | `$screen_width`, `$screen_height` |
| Network Wi-Fi, cellular and carrier | `$network_wifi`, `$network_cellular`, `$network_carrier` |
| Locale, timezone and user agent | `$locale`, `$timezone`, `$raw_user_agent` |
| IP address | `$ip` |
| Other context attributes | Under their own names |

An event property with the same name as a context property keeps its own value.

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| API key | required | The project API key. Where the SDK supports it, read as the secret type says: inline, from an environment variable or from a file |
| Host | `https://us.i.posthog.com` | See [Hosts and APIs](#hosts-and-apis) |
| API | capture v1 | Capture v1 or batch; see [Hosts and APIs](#hosts-and-apis) |
| Group type | `company` | The PostHog group type that `group` calls identify. A group call carries only the group's ID, so its type is set here |
| Batch size | 100 | Most events in one request |
| Flush interval | 10 seconds | How often queued events are sent |
| Max queue size | 10,000 | Most queued events before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Retries | 3 | How often a failed request, or an event PostHog asks to retry, is sent again, with exponential backoff |
| Requests per second | 30 | The rate limit. PostHog sets none for capture, so this keeps a burst of flushes from flooding it |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes) |

The API key never appears in the provider's errors or logs, or when you print its configuration.

### Responses

| Response | What the provider does |
|----------|------------------------|
| 2xx | Success. With capture v1, the events PostHog asks to retry are sent again, and dropped events are reported as a failure |
| 404, 408, 429, 500, 502, 503, 504 | Retried with exponential backoff, with the same events. With the batch API, 404 and 408 are not retried |
| 401 | A failure: PostHog rejected the API key |
| 402 | A failure: the project is over its billing quota |
| 413 | A failure: the request is too large. Lower the batch size |
| 3xx | A failure. Redirects are not followed, so the API key never goes to another address |
| Anything else | A failure, without retry |

## Destination config (YAML)

On the registry server, declare the destination in YAML. Any string can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/product-analytics.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: product-analytics
provider: posthog
config:
  api_key: "${POSTHOG_API_KEY}"
  host: https://eu.i.posthog.com
  group_type: company
```

| Config key | Type | Description |
|------------|------|-------------|
| `api_key` | string | Required. The project API key |
| `host` | string | The ingestion host |
| `api` | string | `capture_v1` or `batch` |
| `group_type` | string | The group type for `group` calls |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through |

## Supported operations

`track`, `identify`, `group`, `page` and `alias` are all supported. See the [capability matrix](./index.md).
