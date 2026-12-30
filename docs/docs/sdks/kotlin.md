---
sidebar_position: 3
---

# Kotlin SDK

The Kotlin SDK provides the analytics runtime for JVM and Android applications.

## Modules

| Module | Maven coordinates | Purpose |
|--------|-------------------|---------|
| `api` | `io.event-spec:kotlin-api` | Core runtime — Client, Provider interface, Hook system, context, [`NoopProvider`](../providers/noop.md) |
| `provider-amplitude` | `io.event-spec:kotlin-provider-amplitude` | Amplitude HTTP API adapter |
| `provider-event-spec` | `io.event-spec:kotlin-provider-event-spec` | Forwards events to an event-spec runtime server |
| `provider-generic-http` | `io.event-spec:kotlin-provider-generic-http` | [Generic HTTP provider](../providers/generic-http.md): JSON to endpoints you configure, with OAuth 2.0 tokens |
| `provider-posthog` | `io.event-spec:kotlin-provider-posthog` | [PostHog provider](../providers/posthog.md): PostHog's capture API, on PostHog Cloud or self-hosted |
| `provider-mixpanel` | `io.event-spec:kotlin-provider-mixpanel` | [Mixpanel provider](../providers/mixpanel.md): Mixpanel's track, import and profile APIs, in apps and on servers |
| `provider-segment` | `io.event-spec:kotlin-provider-segment` | [Segment provider](../providers/segment.md): Segment's HTTP Tracking API, in apps and on servers |
| `provider-rudderstack` | `io.event-spec:kotlin-provider-rudderstack` | [RudderStack provider](../providers/rudderstack.md): a RudderStack data plane's HTTP API, Cloud or self-hosted |
| `provider-ga4` | `io.event-spec:kotlin-provider-ga4` | [Google Analytics 4 provider](../providers/ga4.md): GA4's Measurement Protocol, for web and app data streams |
| `android` | `io.event-spec:kotlin-android` | [For Android apps](./devices.md): anonymous ID, sessions, and a queue for events that can't be sent. Not for servers |
| `hooks-logging` | `io.event-spec:kotlin-hooks-logging` | [Logging hook](../hooks/logging.md): SLF4J lines for every call and provider outcome |
| `hooks-otel` | `io.event-spec:kotlin-hooks-otel` | [OpenTelemetry hook](../hooks/otel.md): spans for every call and provider, and trace context on provider requests |

## Installation

The artifacts are published to GitHub Packages. All modules share one version. Declare them in your `libs.versions.toml`:

```toml title="gradle/libs.versions.toml"
[versions]
event-spec = "@@VERSION@@"

[libraries]
event-spec-api = { module = "io.event-spec:kotlin-api", version.ref = "event-spec" }
event-spec-provider-amplitude = { module = "io.event-spec:kotlin-provider-amplitude", version.ref = "event-spec" }
```

Then add the repository. GitHub Packages requires authentication even for public packages:

- **In GitHub Actions**, use `GITHUB_ACTOR` and the workflow's `GITHUB_TOKEN`, as below.
- **Locally**, use your GitHub username and a personal access token (classic) with the `read:packages` scope, for example in `~/.gradle/gradle.properties` rather than in the build file.

```kotlin title="build.gradle.kts"
repositories {
    maven {
        url = uri("https://maven.pkg.github.com/dejanradmanovic/event-spec")
        credentials {
            username = System.getenv("GITHUB_ACTOR")
            password = System.getenv("GITHUB_TOKEN")
        }
    }
}

dependencies {
    implementation(libs.event.spec.api)
    implementation(libs.event.spec.provider.amplitude)
}
```

## Setup

```kotlin
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.amplitude.AmplitudeConfig
import io.eventspec.analytics.amplitude.AmplitudeProvider

val amp = AmplitudeProvider(
    AmplitudeConfig(apiKey = System.getenv("AMPLITUDE_API_KEY")!!)
)

val client = Client(ClientOptions(providers = listOf(amp)))
```

## Tracking events

```kotlin
client.track(Event(
    name = "Product Viewed",
    properties = mapOf(
        "product_id" to "SKU-123",
        "category" to "electronics",
    ),
))
```

### Draft events

An event with `status = EventStatus.DRAFT` is dropped before any hook or provider runs, so a draft spec can ship in code before it goes live. Generated wrappers for draft events set it, and pass it to `identify`, `group`, `page` and `alias` through `TrackOptions(status = EventStatus.DRAFT)`. To send drafts, for example in a staging build, create the client with `allowDraftDispatch = true`:

```kotlin
val client = Client(ClientOptions(providers = listOf(amp), allowDraftDispatch = true))
```

`TrackOptions(noop = true)` drops any call, draft or not, even with `allowDraftDispatch`.

### Per-provider outcomes

`track` throws on pre-dispatch failures. Use `trackDetailed` for per-provider results:

```kotlin
val result = client.trackDetailed(event)
// result.success  — providers that succeeded
// result.failed   — providers that failed permanently
// result.partialSuccess — at least one succeeded
```

## Identify

```kotlin
client.identify("user-123", mapOf(
    "email" to "alice@example.com",
    "plan" to "pro",
))
```

## Group

```kotlin
client.group("user-123", "org-456", mapOf(
    "name" to "Acme Corp",
    "plan" to "enterprise",
))
```

## Page

```kotlin
client.page("user-123", "Checkout", mapOf("url" to "/checkout"))
```

## Alias

```kotlin
client.alias("user-123", "anon-abc")
```

## Context propagation

Set startup metadata once globally:

```kotlin
import io.eventspec.analytics.setGlobalContext
import io.eventspec.analytics.AnalyticsContext

setGlobalContext(AnalyticsContext(
    attributes = mapOf(
        "locale" to "en-US",
        "app" to mapOf("name" to "my-app", "version" to "2.1.0"),
    ),
))
```

Per-request identity via `withTransaction`:

```kotlin
val reqClient = client.withTransaction(AnalyticsContext(
    userId = "user-123",
    anonymousId = sessionId,
))
reqClient.track(Event(name = "Checkout Started"))
```

## Using generated wrappers

```kotlin
import analytics.EventSpec
import analytics.ProductViewedProperties
import analytics.ProductViewedCategory

val es = EventSpec(client)

es.productViewed(ProductViewedProperties(
    category = ProductViewedCategory.ELECTRONICS,
    productId = "SKU-123",
))
```

## Built-in hooks

```kotlin
import analytics.EventCatalog
import io.eventspec.analytics.SamplingHook
import io.eventspec.analytics.SchemaValidationHook

val samplingHook = SamplingHook(EventCatalog.samplingLookup)

val validationHook = SchemaValidationHook(EventCatalog.schemaLookup)

val client = Client(ClientOptions(
    providers = listOf(amp),
    hooks = listOf(validationHook, samplingHook),
))
```

The lookups come from the [event catalog](../concepts/codegen.md#event-catalog) that `event-spec generate` writes, so each hook applies the spec's `hooks.sampling` and `hooks.validation` settings.

## Coroutines

All dispatch methods (`track`, `identify`, `group`, `page`, `alias`) are `suspend` functions. Call them from a coroutine scope:

```kotlin
import kotlinx.coroutines.runBlocking

runBlocking {
    client.track(Event(name = "App Started"))
}
```

## Shutdown

```kotlin
client.shutdown()
```
