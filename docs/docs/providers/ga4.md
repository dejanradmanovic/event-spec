---
sidebar_position: 2.48
---

# Google Analytics 4 Provider

The Google Analytics 4 provider sends `track` and `page` calls to a [Google Analytics 4](https://developers.google.com/analytics/devguides/collection/protocol/ga4) data stream through the Measurement Protocol, in batches. It works with web data streams and app (Firebase) data streams, sends to Google's global or EU collection endpoint, and batches, retries and rate-limits like the other providers.

The Measurement Protocol is meant for server-side sending: it authenticates with an API secret, which anyone who has it can use to send data to your property. Keep it out of browser and mobile code.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The GA4 provider is included in the module at `provider/ga4`. It uses only the standard library.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-ga4
```

It needs `@dejanradmanovic/event-spec-api` and sends with `fetch`.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Add to `gradle/libs.versions.toml`:
```toml
[libraries]
event-spec-provider-ga4 = { module = "io.event-spec:kotlin-provider-ga4", version = "@@VERSION@@" }
```

```kotlin title="build.gradle.kts"
dependencies {
    implementation(libs.event.spec.provider.ga4)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

Add the event-spec package and the `EventSpecGA4` library to your target. In Xcode: **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and pick `EventSpecGA4`. Or in `Package.swift`:

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@"),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecGA4", package: "event-spec"),
        ]
    ),
]
```

It sends with `URLSession`, uses no Google SDK and adds no package dependency.

</TabItem>
<TabItem value="python" label="Python">

Install `event-spec-ga4` from PyPI. It requires the `event-spec` runtime of the same version, which it installs too, and uses only the standard library:

```bash
# uv
uv add event-spec-ga4

# pip
pip install event-spec-ga4
```

</TabItem>
</Tabs>

## Basic setup

The provider needs the data stream's Measurement Protocol API secret, and its measurement ID for a web data stream or its Firebase app ID for an app data stream. In Google Analytics, open **Admin → Data streams**, pick the stream, and under **Measurement Protocol API secrets** create a secret. The measurement ID (`G-…`) is at the top of a web stream's page; an app stream's page shows its Firebase app ID.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/ga4"
)

analytics, err := ga4.New(ga4.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "GA4_API_SECRET",
        SecretType: provider.SecretEnvVar,
    },
    MeasurementID: "G-XXXXXXXXXX",
})
```

`New` returns an error if the API secret can't be read or the configuration is invalid.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { GA4Provider } from '@dejanradmanovic/event-spec-provider-ga4';

const ga4 = new GA4Provider({
  apiKey: process.env.GA4_API_SECRET!,
  measurementId: 'G-XXXXXXXXXX',
});
```

The constructor throws if the configuration is invalid.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.ga4.GA4Config
import io.eventspec.analytics.ga4.GA4Provider

val ga4 = GA4Provider(GA4Config(
    apiKey = System.getenv("GA4_API_SECRET"),
    measurementId = "G-XXXXXXXXXX",
))
```

The constructor throws `IllegalArgumentException` if the configuration is invalid.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics
import EventSpecGA4
import Foundation

let ga4 = try GA4Provider(
    config: GA4Config(
        apiKey: ProcessInfo.processInfo.environment["GA4_API_SECRET"] ?? "",
        measurementID: "G-XXXXXXXXXX"
    ))
```

The initializer throws `GA4Error.invalidConfiguration` if the configuration is invalid.

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import SecretType
from event_spec_ga4 import GA4Config, GA4Provider

ga4 = GA4Provider(
    GA4Config(
        api_key="GA4_API_SECRET",
        secret_type=SecretType.ENV_VAR,
        measurement_id="G-XXXXXXXXXX",
    )
)
```

The constructor raises `ConfigError`, a `ValueError`, if the configuration is invalid, and `SecretError` if the API secret can't be read.

</TabItem>
</Tabs>

## Full configuration

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/ga4"
)

analytics, err := ga4.New(ga4.Config{
    // A web data stream's measurement ID, or FirebaseAppID for an app data stream
    MeasurementID: "G-XXXXXXXXXX",
    // ga4.RegionGlobal (default) or ga4.RegionEU, to collect the data in the EU
    Region: ga4.RegionEU,
    // Send to the validation server and fail on what it reports (default: false)
    Debug: false,
    // A GA4 360 property: a value sent as JSON may be 500 characters (default: false)
    Analytics360: false,
    // Make identify fail as unsupported instead of keeping traits (default: false)
    DisableIdentifyUserProperties: false,

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "GA4_API_SECRET",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/ga4",
        ProxyMode: provider.ProxyReverseProxy,

        // Batching
        BatchSize:      25,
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
import { GA4Provider } from '@dejanradmanovic/event-spec-provider-ga4';

const ga4 = new GA4Provider({
  apiKey: process.env.GA4_API_SECRET!,

  // A web data stream's measurement ID, or firebaseAppId for an app data stream
  measurementId: 'G-XXXXXXXXXX',
  // 'global' (default) or 'eu', to collect the data in the EU
  region: 'eu',
  // Send to the validation server and fail on what it reports (default: false)
  debug: false,
  // A GA4 360 property: a value sent as JSON may be 500 characters (default: false)
  analytics360: false,
  // Make identify fail as unsupported instead of keeping traits (default: false)
  disableIdentifyUserProperties: false,

  // Proxy through your domain (default: direct)
  proxyUrl: 'https://analytics.yourcompany.com/ga4',
  proxyMode: 'reverse_proxy',

  // Batching
  batchSize: 25,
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
import io.eventspec.analytics.ga4.GA4Config
import io.eventspec.analytics.ga4.GA4Provider
import io.eventspec.analytics.ga4.Region

val ga4 = GA4Provider(GA4Config(
    apiKey = System.getenv("GA4_API_SECRET"),

    // A web data stream's measurement ID, or firebaseAppId for an app data stream
    measurementId = "G-XXXXXXXXXX",
    // Region.GLOBAL (default) or Region.EU, to collect the data in the EU
    region = Region.EU,
    // Send to the validation server and fail on what it reports (default: false)
    debug = false,
    // A GA4 360 property: a value sent as JSON may be 500 characters (default: false)
    analytics360 = false,
    // Make identify fail as unsupported instead of keeping traits (default: false)
    disableIdentifyUserProperties = false,

    timeoutMs = 30_000,

    providerConfig = ProviderConfig(
        // Proxy through your domain (default: direct)
        proxyUrl = "https://analytics.yourcompany.com/ga4",
        proxyMode = ProxyMode.REVERSE_PROXY,

        // Batching
        batchSize = 25,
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
import EventSpecGA4
import Foundation

let ga4 = try GA4Provider(
    config: GA4Config(
        apiKey: ProcessInfo.processInfo.environment["GA4_API_SECRET"] ?? "",

        // A web data stream's measurement ID, or firebaseAppID for an app data stream
        measurementID: "G-XXXXXXXXXX",
        // .global (default) or .eu, to collect the data in the EU
        region: .eu,
        // Send to the validation server and fail on what it reports (default: false)
        debug: false,
        // A GA4 360 property: a value sent as JSON may be 500 characters (default: false)
        analytics360: false,
        // Make identify fail as unsupported instead of keeping traits (default: false)
        disableIdentifyUserProperties: false,

        providerConfig: ProviderConfig(
            // Proxy through your domain (default: direct)
            proxyURL: "https://analytics.yourcompany.com/ga4",
            proxyMode: .reverseProxy,

            // Batching
            batchSize: 25,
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
from event_spec_ga4 import GA4Config, GA4Provider, Region

ga4 = GA4Provider(
    GA4Config(
        # The API secret is read as secret_type says
        api_key="GA4_API_SECRET",
        secret_type=SecretType.ENV_VAR,
        # A web data stream's measurement ID, or firebase_app_id for an app data stream
        measurement_id="G-XXXXXXXXXX",
        # Region.GLOBAL (default) or Region.EU, to collect the data in the EU
        region=Region.EU,
        # Send to the validation server and fail on what it reports (default: False)
        debug=False,
        # A GA4 360 property: a value sent as JSON may be 500 characters (default: False)
        analytics_360=False,
        # Make identify fail as unsupported instead of keeping traits (default: False)
        disable_identify_user_properties=False,
        provider_config=ProviderConfig(
            # Proxy through your domain (default: direct)
            proxy_url="https://analytics.yourcompany.com/ga4",
            proxy_mode=ProxyMode.REVERSE_PROXY,
            # Batching
            batch_size=25,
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

## How calls are sent

| Call | What GA4 gets |
|------|---------------|
| `track` | An event with the call's event name, its properties as event parameters and its time as `timestamp_micros` |
| `page` | A `page_view` event. The page name is its `page_title`, and the `url`, `referrer` and `title` properties are sent as `page_location`, `page_referrer` and `page_title` |
| `identify` | Nothing at once. See [User properties](#user-properties) |
| `group`, `alias` | Not supported: the call fails with the unsupported-operation error |

Each event's anonymous ID is its `client_id` on a web data stream, or its `app_instance_id` on an app data stream, the ID the Firebase SDK gives the app installation. GA4 requires it, so a call without an anonymous ID fails. The user ID, when there is one, is sent as `user_id`, and the context's IP address as `ip_override`.

The provider doesn't make up a `session_id` or an `engagement_time_msec`; Google advises against generating a session on the server. To have events count toward sessions and engagement in GA4's reports, include those two parameters, with the values the client's Google tag or Firebase SDK reports.

### Event and parameter names

GA4 accepts a request with names it can't use and drops that data without an error, so the provider checks each call when it is made and fails a call GA4 would drop:

- An event name, a parameter name and an item parameter name: at most 40 characters, a letter followed by letters, digits and underscores.
- An event name GA4 reserves, such as `session_start`, `first_visit` or `user_engagement`. On a web data stream, also `ad_impression`, `in_app_purchase` and `screen_view`, which GA4 allows only for app data streams.
- A parameter name that starts with `firebase_`, `ga_` or `google_`, or is `firebase_conversion`.
- More than 25 parameters on one event.
- A parameter value GA4 can't take. GA4 takes strings, numbers and booleans, and `items`, a list of objects for ecommerce events. A null value is left out. See [Nested properties](#nested-properties) for objects and arrays.

An event spec's [`provider_overrides`](../concepts/providers.md#provider-overrides) renames events and properties for GA4 alone, for example `Product Viewed` to GA4's recommended `view_item` and `product_id` to `item_id`, while the other providers keep the spec's names:

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
event_name: Product Viewed
provider_overrides:
  ga4:
    event_name: view_item
    property_map:
      product_id: item_id
      product_name: item_name
```

### Nested properties

GA4 has no parameter type for an object or a list, so the provider sends a property whose value is an object, or an array other than `items`, as one parameter under its own name, with its JSON as the value. Its keys are sorted, so the same object always gives the same string:

```text
shipping_address: {city: Belgrade, zip: "11000"}
→ shipping_address: "{\"city\":\"Belgrade\",\"zip\":\"11000\"}"
```

A nested value inside an item of `items` is sent the same way. GA4 takes a parameter value of at most 100 characters, or 500 on a Google Analytics 360 property, which the GA4 360 setting selects. A longer JSON value fails the call.

To filter on a field in GA4's reports, or to send an object too large for one parameter, send its fields as parameters of their own: a [`provider_overrides`](../spec-reference/event.md#provider-overrides) key with a dot names a field inside an object property and the name GA4 gets for it.

```yaml title="specs/ecommerce/checkout_completed/2-1-0.yaml"
provider_overrides:
  ga4:
    event_name: purchase
    property_map:
      order_id: transaction_id
      shipping_address.city: ship_city
      shipping_address.country: ship_country
```

GA4 then gets `ship_city` and `ship_country` as parameters, and the rest of `shipping_address` as its JSON.

### User properties

The Measurement Protocol has no call that only sets user properties: they travel with events. So `identify` keeps the user's traits, and the provider sends them as `user_properties` with that user's later `track` and `page` events. A later `identify` adds to them, a trait replacing one of the same name. Only events after the `identify` call get the traits.

- A user is matched by user ID, or by anonymous ID when the `identify` call has no user ID.
- The traits are kept in memory, for the 10,000 users identified or seen most recently. They are lost when the process restarts, and traits never reach GA4 for a user who sends no later event.
- `identify` fails on what GA4 would drop: a name longer than 24 characters or not a letter followed by letters, digits and underscores, a reserved name such as `user_id` or `first_open_time`, a name starting with `firebase_`, `ga_` or `google_`, a value longer than 36 characters, and more than 25 traits. GA4 takes only strings and numbers as user property values, so a boolean trait is sent as `"true"` or `"false"`, and an object or array trait as its JSON.

To have `identify` fail with the unsupported-operation error instead, turn the identify user properties setting off (`identify_user_properties: false` in YAML).

### Batching

A request carries the events of one user: GA4 applies a request's `client_id`, `user_id` and `user_properties` to every event in it. A flush groups the queued events by user, keeping each user's events in call order, and sends each group in requests of up to 25 events, GA4's limit, kept under 130 kB. A batch size above 25 is lowered to 25.

### Validation server

GA4's collection endpoint answers `204 No Content` even when it drops a request's data. With the debug option, the provider sends to the validation server, `/debug/mp/collect`, instead, and a request it reports a problem in fails with GA4's messages. Events sent there don't appear in reports, so use it while setting up, not in production.

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| API secret | required | The data stream's Measurement Protocol API secret. Where the SDK supports it, read as the secret type says: inline, from an environment variable or from a file |
| Measurement ID | | A web data stream's measurement ID, `G-…`. Set it or the Firebase app ID, not both |
| Firebase app ID | | An app data stream's Firebase app ID |
| Region | global | `global` sends to `www.google-analytics.com`, `eu` to `region1.google-analytics.com`, which collects the data in the EU |
| Debug | off | Send to the validation server and fail on what it reports |
| GA4 360 | off | A Google Analytics 360 property: a value sent as JSON may be 500 characters instead of 100 |
| Identify user properties | on | Keep `identify` traits and send them as `user_properties`; off makes `identify` fail as unsupported |
| Batch size | 25 | Most events in one request, at most 25. A request is also kept under 130 kB |
| Flush interval | 10 seconds | How often queued calls are sent |
| Max queue size | 10,000 | Most queued calls before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Retries | 3 | How often a failed request is sent again, with exponential backoff |
| Requests per second | 30 | The rate limit. GA4 takes up to 100 million requests an hour for a standard property and ignores the rest for the hour without an error; this keeps a burst of flushes modest |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes). Requests keep the stream's query parameters |

### Responses

| Response | What the provider does |
|----------|------------------------|
| 2xx | Success. With the debug option, a failure if the validation server reports a problem |
| 429, 500, 502, 503, 504 | Retried with exponential backoff, with the same body |
| 3xx | A failure. Redirects are not followed, so the API secret never goes to another address |
| Anything else | A failure, without retry |

The API secret travels in the request URL, as GA4 requires. It never appears in the provider's errors or in a printed configuration.

## Destination config (YAML)

On the registry server, declare the destination in YAML. Any string can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/ga4.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: ga4
provider: ga4
config:
  api_key: "${GA4_API_SECRET}"
  measurement_id: G-XXXXXXXXXX
```

| Config key | Type | Description |
|------------|------|-------------|
| `api_key` | string | Required. The data stream's Measurement Protocol API secret |
| `measurement_id` | string | A web data stream's measurement ID |
| `firebase_app_id` | string | An app data stream's Firebase app ID. Set it or `measurement_id`, not both |
| `region` | string | `global` (default) or `eu` |
| `debug` | boolean | Send to the validation server. Default: `false` |
| `analytics_360` | boolean | A Google Analytics 360 property, whose JSON values may be 500 characters. Default: `false` |
| `identify_user_properties` | boolean | Keep `identify` traits as user properties. Default: `true` |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through |

## Supported operations

`track`, `page` and `identify` are supported; `group` and `alias` fail with the unsupported-operation error. See the [capability matrix](./index.md).
