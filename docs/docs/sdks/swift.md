---
sidebar_position: 4
---

# Swift SDK

The Swift SDK provides the analytics runtime for iOS, iPadOS, macOS, tvOS, watchOS and server-side Swift on Linux. It is built for Swift concurrency: every call is `async`, and the client is safe to share across tasks.

## Libraries

The package `event-spec` provides these libraries:

| Library | Purpose |
|---------|---------|
| `EventSpecAnalytics` | Core runtime — `Client`, `Provider` protocol, hooks, context, [`NoopProvider`](../providers/noop.md) |
| `EventSpecAmplitude` | [Amplitude](../providers/amplitude.md) HTTP API adapter |
| `EventSpecServerProvider` | [event-spec server](../providers/event-spec.md) thin client |
| `EventSpecGenericHTTP` | [Generic HTTP provider](../providers/generic-http.md): JSON to endpoints you configure, with OAuth 2.0 tokens |
| `EventSpecPostHog` | [PostHog provider](../providers/posthog.md): PostHog's capture API, on PostHog Cloud or self-hosted |
| `EventSpecMixpanel` | [Mixpanel provider](../providers/mixpanel.md): Mixpanel's track, import and profile APIs, in apps and on servers |
| `EventSpecSegment` | [Segment provider](../providers/segment.md): Segment's HTTP Tracking API, in the US or EU region |
| `EventSpecRudderStack` | [RudderStack provider](../providers/rudderstack.md): a RudderStack data plane's HTTP API, Cloud or self-hosted |
| `EventSpecGA4` | [Google Analytics 4 provider](../providers/ga4.md): GA4's Measurement Protocol, for web and app data streams |
| `EventSpecApple` | [For apps on Apple platforms](./devices.md): anonymous ID, sessions, and a queue for events that can't be sent. Not for servers |
| `EventSpecLogging` | [Logging hook](../hooks/logging.md) through swift-log; needs the `SwiftLog` package trait |
| `EventSpecTracing` | [OpenTelemetry hook](../hooks/otel.md) through swift-distributed-tracing; needs the `DistributedTracing` package trait |

Add `EventSpecAnalytics` and the provider library you use.

## Requirements

- Swift 6.1 toolchain (Xcode 16.3 or later)
- iOS / iPadOS 13, macOS 10.15, tvOS 13, watchOS 6, or Linux

## Installation

**Xcode:** choose **File → Add Package Dependencies…**, enter `https://github.com/dejanradmanovic/event-spec`, and add `EventSpecAnalytics` plus a provider library to your app target.

**Swift Package Manager:** add the package and the libraries to `Package.swift`:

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

## Setup

```swift
import EventSpecAmplitude
import EventSpecAnalytics

let amplitude = try AmplitudeProvider(config: AmplitudeConfig(apiKey: "YOUR_AMPLITUDE_API_KEY"))

let client = Client(providers: [amplitude])
```

Create one client when your app starts and share it; `Client` is `Sendable`.

:::tip Keep vendor keys off the device
Any API key compiled into an app can be extracted from it. To keep the Amplitude key on your servers, use the [event-spec server provider](../providers/event-spec.md) in the app instead and configure Amplitude on the server.
:::

## Tracking events

```swift
try await client.track(Event(
    name: "Product Viewed",
    properties: [
        "product_id": "SKU-123",
        "category": "electronics",
        "price": 29.99,
    ]
))
```

Property values must be JSON-compatible value types: `String`, numbers, `Bool`, `Date` (sent as an ISO 8601 string), `nil`, and arrays or dictionaries of those.

### When `track` throws

`track` throws only when a hook cancels the event before any provider sees it, for example a [validation](../hooks/validation.md) failure. An event a hook [drops](../hooks/custom.md#dropping-an-event) on purpose, such as one [sampling](../hooks/sampling.md) leaves out, doesn't throw: `track` returns normally.

A provider failing to deliver does **not** throw from `track` either.

### Per-provider outcomes

Use `trackDetailed` for each provider's result:

```swift
let result = try await client.trackDetailed(event)
// result.success        — providers that succeeded
// result.failed         — providers that failed permanently; each has `providerName` and `error`
// result.partialSuccess — at least one succeeded
```

`identify`, `group`, `page` and `alias` return the same `DispatchResult`; ignore it if you don't need it.

## Identify

```swift
try await client.identify(userId: "user-123", traits: [
    "email": "alice@example.com",
    "plan": "pro",
])
```

## Group

```swift
try await client.group(groupId: "org-456", traits: [
    "name": "Acme Corp",
    "plan": "enterprise",
])
```

The user is taken from the context (see below).

## Page

```swift
try await client.page(name: "Checkout", properties: ["url": "/checkout"])
```

For apps, use it for screen views. Not every provider supports it; Amplitude doesn't — see the [capability matrix](../providers/index.md).

## Alias

```swift
try await client.alias(userId: "user-123", previousId: "anon-abc")
```

## Context propagation

Set startup metadata once globally:

```swift
setGlobalContext(AnalyticsContext(
    attributes: [
        "locale": Locale.current.identifier,
        "app": ["name": "my-app", "version": "2.1.0"],
    ]
))
```

Set the signed-in user on the client, or bind it to a copy with `withTransaction`:

```swift
// After sign-in
client.setContext(AnalyticsContext(userId: "user-123", anonymousId: installId))

// Or a per-request / per-session copy; the original client is unchanged
let reqClient = client.withTransaction(AnalyticsContext(userId: "user-123"))
try await reqClient.track(Event(name: "Checkout Started"))
```

Override for a single call with `TrackOptions`:

```swift
try await client.track(
    Event(name: "Shared Link"),
    options: TrackOptions(contextOverride: AnalyticsContext(attributes: ["campaign": "spring"]))
)
```

See [Context propagation](../concepts/context.md) for how the four levels merge.

## Using generated wrappers

```bash
event-spec generate --lang swift --out ./Sources/MyApp/Analytics
```

```swift
let es = EventSpec(client: client)

try await es.productViewed(ProductViewedProperties(
    category: .electronics,
    productId: "SKU-123"
))
```

See [Code generation](../concepts/codegen.md#swift) for the generated files.

### Draft events

Events whose spec has `status: draft` are dropped by default. To send them, for example in a debug build:

```swift
let client = Client(providers: [amplitude], allowDraftDispatch: true)
```

## Built-in hooks

```swift
import EventSpecAnalytics

let samplingHook = SamplingHook(lookup: EventCatalog.samplingLookup)

let validationHook = ValidationHook(lookup: EventCatalog.schemaLookup)

let client = Client(
    providers: [amplitude],
    hooks: [validationHook, samplingHook]
)
```

The lookups come from the [event catalog](../concepts/codegen.md#event-catalog) that `event-spec generate` writes, so each hook applies the spec's `hooks.sampling` and `hooks.validation` settings.

The [logging hook](../hooks/logging.md) is a separate library, `EventSpecLogging`, behind the package's `SwiftLog` trait, and the [OpenTelemetry hook](../hooks/otel.md) is `EventSpecTracing`, behind the `DistributedTracing` trait.

See [Validation](../hooks/validation.md), [Sampling](../hooks/sampling.md), and [Custom hooks](../hooks/custom.md).

## Flush and shutdown

Providers batch events in memory. Send what is queued before your app is suspended or exits:

```swift
try await client.flush()
```

On iOS, call it when the app moves to the background (for example from `sceneDidEnterBackground(_:)`, or when SwiftUI's `scenePhase` becomes `.background`). With `AppleDevice` from [`EventSpecApple`](./devices.md), that happens by itself.

When you are done with a client:

```swift
try await client.shutdown()
```

## Writing your own provider

Conform to `Provider`; see [Custom Provider](../providers/custom.md#implementing-the-interface-swift).
