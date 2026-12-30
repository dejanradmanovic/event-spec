---
sidebar_position: 3
---

# event-spec Server Provider

The event-spec server provider is a **thin client** that forwards analytics events to an [event-spec runtime ingestion server](../server/index.md) over HTTP. The server runs the full hook chain, validation, sampling, batching, and multi-provider dispatch — the client only needs the server URL, an API key, and a source name.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## When to use this provider

| Scenario | Recommendation |
|----------|----------------|
| Web apps where bundle size matters | ✅ Thin client — no vendor SDK in the browser |
| Centralised provider credentials | ✅ API keys live server-side only |
| Dynamic provider routing without client updates | ✅ Change server config, not client code |
| PII filtering or server-side governance hooks | ✅ Applied server-side before reaching any vendor |
| Apps that must keep events while offline | ✅ In browsers, on Android and on Apple platforms, with a [store for events that can't be sent](../sdks/devices.md) |

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The event-spec server provider is included in the module at `provider/event-spec`.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @event-spec/provider-event-spec
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-event-spec = { module = "io.event-spec:kotlin-provider-event-spec", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.event.spec)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecServerProvider` library to your target (requires 0.5.2 or later). In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecServerProvider`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecServerProvider", package: "event-spec"),
        ]
    ),
]
```

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-provider` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too:

```bash
# uv
uv add event-spec-provider

# pip
pip install event-spec-provider
```

</TabItem>
</Tabs>

## Basic setup

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

p, err := eventspec.New(eventspec.Config{
    BaseURL: "https://events.internal",
    APIKey:  "bearer-token",
    Source:  "web-app",
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { EventSpecProvider } from '@event-spec/provider-event-spec';

const p = new EventSpecProvider({
    baseURL: 'https://events.internal',
    apiKey: 'bearer-token',
    source: 'web-app',
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.eventspec.EventSpecConfig
import io.eventspec.analytics.eventspec.EventSpecProvider

val p = EventSpecProvider(EventSpecConfig(
    baseUrl = "https://events.internal",
    apiKey = "bearer-token",
    source = "web-app",
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecServerProvider

let p = try EventSpecProvider(config: EventSpecConfig(
    baseURL: "https://events.internal",
    apiKey: "bearer-token",
    source: "ios-app"
))
```

The initializer throws only if the base URL or proxy URL is malformed.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec_provider import EventSpecConfig, EventSpecProvider

p = EventSpecProvider(
    EventSpecConfig(base_url="https://events.internal", api_key="bearer-token", source="api")
)
```

Calls are queued and sent from a background thread, so they return without waiting for the network. `flush()` and `shutdown()` do wait: in asyncio code, call them through `asyncio.to_thread`.

</TabItem>
</Tabs>

## Full configuration

The base URL, API key and source are required; everything else is optional.

Calls are queued and sent in batches: when a batch is full, and on a timer. A request holds at most 500 events and about 900 KB, whatever the batch size.

| Setting | Default |
|---------|---------|
| Batch size | 100 events |
| Flush interval | 10 seconds |
| Queue size | 10,000 events |
| When the queue is full | The oldest event is dropped |

To send each event during its own call, set the batch size to 1. That is one request per call, and in Go, TypeScript and Python the call still doesn't wait for it.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

p, err := eventspec.New(eventspec.Config{
    BaseURL: "https://events.internal",
    APIKey:  "bearer-token",
    Source:  "web-app",

    ProviderConfig: provider.ProviderConfig{
        // Batching
        BatchSize:      100,
        FlushInterval:  10 * time.Second,
        MaxQueueSize:   10_000,
        OverflowPolicy: provider.OverflowDropOldest,

        // Proxy through your domain to route through a firewall or bypass ad-blockers
        ProxyURL:  "https://analytics.yourcompany.com",
        ProxyMode: provider.ProxyReverseProxy,

        // Retry on transient HTTP errors (429, 500, 502, 503, 504)
        RetryConfig: provider.RetryConfig{
            MaxRetries:     5,
            InitialBackoff: 100 * time.Millisecond,
            MaxBackoff:     30 * time.Second,
            Multiplier:     2.0,
            Jitter:         true,
        },

        // Rate limiting
        RateLimitConfig: provider.RateLimitConfig{
            RequestsPerSecond: 100,
        },

        // Per-request timeout
        Timeout: 30 * time.Second,
    },
})
```

`APIKey` is interpreted according to `SecretType`, as for the [Amplitude provider](./amplitude.md#api-key) — e.g. `APIKey: "${EVENT_SPEC_API_KEY}"` with `SecretType: provider.SecretEnvVar`.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { EventSpecProvider } from '@event-spec/provider-event-spec';

const p = new EventSpecProvider({
    baseURL: 'https://events.internal',
    apiKey: 'bearer-token',
    source: 'web-app',

    // Batching
    batchSize: 100,
    flushIntervalMs: 10_000,
    maxQueueSize: 10_000,
    overflowPolicy: 'drop_oldest',

    // Proxy through your domain to route through a firewall or bypass ad-blockers
    proxyUrl: 'https://analytics.yourcompany.com',
    proxyMode: 'reverse_proxy',

    // Retry on transient HTTP errors (429, 500, 502, 503, 504)
    retryConfig: {
        maxRetries: 5,
        initialBackoffMs: 100,
        maxBackoffMs: 30_000,
        multiplier: 2,
        jitter: true,
    },

    // Rate limiting
    rateLimitConfig: {
        requestsPerSecond: 100,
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
import io.eventspec.analytics.eventspec.EventSpecConfig
import io.eventspec.analytics.eventspec.EventSpecProvider

val p = EventSpecProvider(EventSpecConfig(
    baseUrl = "https://events.internal",
    apiKey = "bearer-token",
    source = "web-app",

    providerConfig = ProviderConfig(
        // Batching
        batchSize = 100,
        flushIntervalMs = 10_000,
        maxQueueSize = 10_000,
        overflowPolicy = OverflowPolicy.DROP_OLDEST,

        // Proxy through your domain to route through a firewall or bypass ad-blockers
        proxyUrl = "https://analytics.yourcompany.com",
        proxyMode = ProxyMode.REVERSE_PROXY,

        // Retry on transient HTTP errors (429, 500, 502, 503, 504)
        retryConfig = RetryConfig(
            maxRetries = 5,
            initialBackoffMs = 100,
            maxBackoffMs = 30_000,
            multiplier = 2.0,
            jitter = true,
        ),

        // Rate limiting
        rateLimitConfig = RateLimitConfig(requestsPerSecond = 100),
    ),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecServerProvider

let p = try EventSpecProvider(config: EventSpecConfig(
    baseURL: "https://events.internal",
    apiKey: "bearer-token",
    source: "ios-app",

    providerConfig: ProviderConfig(
        // Proxy through your domain to route through a firewall or bypass ad-blockers
        proxyURL: "https://analytics.yourcompany.com",
        proxyMode: .reverseProxy,

        // Batching
        batchSize: 100,
        flushInterval: 10,
        maxQueueSize: 10_000,
        overflowPolicy: .dropOldest,

        // Retry on transient HTTP errors (429, 500, 502, 503, 504), in seconds
        retry: RetryConfig(
            maxRetries: 5,
            initialBackoff: 0.1,
            maxBackoff: 30,
            multiplier: 2,
            jitter: true
        ),

        // Rate limiting
        rateLimit: RateLimitConfig(requestsPerSecond: 100),

        // Per-request timeout (seconds)
        timeout: 30
    )
))
```

Errors are reported as `EventSpecError`: `.unexpectedStatus(code)` for a non-2xx answer after retries (for example `401` for a wrong key), `.requestFailed` when the server can't be reached, and `.shutdown` after `shutdown()`. The first two come from `flush()`, `shutdown()`, or the call that fills a batch and so sends it. None of them contains the API key.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import OverflowPolicy, ProviderConfig, ProxyMode, RateLimitConfig, RetryConfig
from event_spec_provider import EventSpecConfig, EventSpecProvider

p = EventSpecProvider(
    EventSpecConfig(
        base_url="https://events.internal",
        api_key="bearer-token",
        source="api",
        provider_config=ProviderConfig(
            # Batching
            batch_size=100,
            flush_interval=10,
            max_queue_size=10_000,
            overflow_policy=OverflowPolicy.DROP_OLDEST,
            # Proxy through your domain to route through a firewall or bypass ad-blockers
            proxy_url="https://analytics.yourcompany.com",
            proxy_mode=ProxyMode.REVERSE_PROXY,
            # Retry on transient HTTP errors (429, 500, 502, 503, 504), in seconds
            retry=RetryConfig(
                max_retries=5,
                initial_backoff=0.1,
                max_backoff=30,
                multiplier=2,
                jitter=True,
            ),
            # Rate limiting
            rate_limit=RateLimitConfig(requests_per_second=100),
            # Per-request timeout (seconds)
            timeout=30,
        ),
    )
)
```

`flush()` and `shutdown()` raise the first failure of what they send. A failure on the background thread is logged by the `event_spec.queue` logger.

- `EventSpecServerError` for a non-2xx answer that isn't retried, with `status` and `path` (for example `401` for a wrong key)
- `TransportError` when retries run out: its `status` is the last HTTP status, or `None` when the server couldn't be reached
- `ProviderShutdownError` for any call after `shutdown()`

None of them contains the API key.

</TabItem>
</Tabs>

Proxy modes, units and the rate-limit and timeout defaults are the same as for the Amplitude provider; see its [configuration reference](./amplitude.md#configuration-reference).

## Wire format

Events of all five kinds share a queue and are sent to `POST /v1/batch` in the order the calls were made.
Every request includes `Authorization: Bearer <api-key>` and `Content-Type: application/json`.

| Method | `type` | Other fields of the event |
|--------|--------|-----------------|
| `track` | `track` | `message_id`, `event_name`, `properties`, `context`, `timestamp` |
| `identify` | `identify` | `message_id`, `user_id`, `traits`, `context`, `timestamp` |
| `group` | `group` | `message_id`, `group_id`, `traits`, `context`, `timestamp` |
| `page` | `page` | `message_id`, `name`, `properties`, `context`, `timestamp` |
| `alias` | `alias` | `message_id`, `user_id`, `previous_id`, `timestamp` |

**Example request body:**

```json
{
  "source": "web-app",
  "events": [
    {
      "type": "track",
      "message_id": "0b5e8f0e-3c1c-4d0c-9a53-6f1f2b7f8a11",
      "event_name": "Product Viewed",
      "properties": { "product_id": "SKU-123" },
      "context": {
        "user_id": "user-456",
        "anonymous_id": "anon-789",
        "attributes": {
          "user_agent": "Mozilla/5.0 ...",
          "ip_address": "1.2.3.4",
          "locale": "en-US",
          "app": { "name": "Shop", "version": "2.1.0" },
          "session_id": "sess-abc"
        }
      },
      "timestamp": "2026-05-21T10:30:00Z"
    }
  ]
}
```

`context` carries `user_id` and `anonymous_id` (identify sends `user_id` at the top level and only
`anonymous_id` in `context`), plus `attributes`. `context.attributes` holds every context
attribute the call was made with, under its own name: the [well-known ones](../concepts/context.md#messagecontext)
(`user_agent`, `ip_address`, `locale`, `timezone`, `library`, `app`, `device`, `os`, `network`,
`screen`) and any others. An IP address set as `ip` is sent as `ip_address`. The relay gives its
providers the same context a provider in the app would get, so moving an app from a vendor's
provider to the relay keeps its context. When `user_agent` or `ip_address` is left out, the
server fills it in from the HTTP request.

`message_id` is unique per call and stays the same when a request is retried, so that
[an event sent again](../server/relay.md#sending-an-event-again) can be told from a new one.

Property and trait values keep their JSON types — numbers stay numbers, nested maps stay objects —
so the server can validate them against the event's schema.

A number JSON cannot represent (`NaN` or infinity) is never sent. Kotlin throws
`UnencodableValueException` and Swift throws `EventSpecError.unencodableValue` from the call, both
naming the offending key, and Python raises `ValueError` from it. Go leaves the event out of its
batch and returns the error from `Flush` or `Shutdown`, if they are what sends it. TypeScript sends
`null` in its place, as `JSON.stringify` does.

## When a request fails

- **Network errors and 429, 500, 502, 503 and 504** are retried with the same events, up to the
  maximum in the retry settings. After that the batch is dropped. In a browser or a mobile app,
  [an event store](../sdks/devices.md#events-that-cant-be-sent) keeps it and sends it later.
- **400 and 413** can be the fault of one event, so the batch is sent again in halves, down to
  that event. Only it is lost.
- **Any other status**, such as 401 for a wrong key, drops the batch.

A failure in the background isn't reported to the call that queued the event. An event that the
server took but [rejected](../server/api-reference.md#post-v1batch), for example because it doesn't
match its spec, isn't a failure of the request: look for it in the server's log. To find such
events while you develop, add the [validation hook](../hooks/validation.md) to the client.

## Flush and shutdown

`Flush` sends every queued event, then `POST /v1/flush`, which makes the server send on what it
holds itself, and waits for the answer. If the events can't be sent, it returns that error and
skips the second step. `Shutdown` does the same and closes the provider; all later calls return an
error.

**Call `Shutdown` before your program ends, or the events still in the queue are lost.** In a
serverless function, call `Flush` before each invocation ends. In a Node.js program the queue's timer keeps the
process running until `shutdown()`. Python sends what is queued when the interpreter exits normally.

## Supported operations

All five analytics operations are supported: `track`, `identify`, `group`, `page`, `alias`.
