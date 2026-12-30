---
sidebar_position: 5
---

# OpenTelemetry Hook

The OpenTelemetry hook traces every analytics call: a span for the call, a child span for each provider it is sent to, and the W3C trace context (`traceparent`, `tracestate`) on the providers' HTTP requests. Analytics calls then show up inside the traces of the requests that made them, with each provider's latency and failures.

It is a separate package: add it only if you want it.

## Setup

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

The hook is its own Go module, so its OpenTelemetry dependencies stay out of your module unless you add it:

```bash
go get github.com/dejanradmanovic/event-spec/hooks/otel@v@@VERSION@@
```

```go
import (
    "github.com/dejanradmanovic/event-spec/analytics"
    analyticsotel "github.com/dejanradmanovic/event-spec/hooks/otel"
)

client := analytics.NewClient(
    analytics.WithProviders(amplitudeProvider),
    analytics.WithHooks(analyticsotel.New()),
)
```

The package is named `otel`, like OpenTelemetry's own `go.opentelemetry.io/otel`, so import it under another name, such as `analyticsotel`, when you use both. `New()` uses the global tracer provider, `otel.GetTracerProvider()`. Pass `analyticsotel.WithTracerProvider(tp)` to use another one.

Use the same version for the hook module and `github.com/dejanradmanovic/event-spec`: they are released together.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @event-spec/hooks-otel @opentelemetry/api
```

```typescript
import { Client } from '@event-spec/api';
import { OtelHook } from '@event-spec/hooks-otel';

const client = new Client({
    providers: [amplitudeProvider],
    hooks: [new OtelHook()],
});
```

`@opentelemetry/api` is a peer dependency, so the hook uses your application's OpenTelemetry setup; the package never brings in an OpenTelemetry SDK. `new OtelHook()` uses the global tracer provider. Pass `{ tracerProvider }` to use another one.

Spans follow the active OpenTelemetry context, so register a context manager as part of your SDK setup (the Node SDK does this for you). Without one, every call span is the root of its own trace.

In a browser, set up `@opentelemetry/sdk-trace` with its `StackContextManager`:

```bash
npm install @opentelemetry/sdk-trace @opentelemetry/exporter-trace-otlp-http
```

```typescript
import { context, trace } from '@opentelemetry/api';
import {
    BatchSpanProcessor,
    StackContextManager,
    TracerProvider,
} from '@opentelemetry/sdk-trace';
import { OTLPTraceExporter } from '@opentelemetry/exporter-trace-otlp-http';

context.setGlobalContextManager(new StackContextManager().enable());
trace.setGlobalTracerProvider(
    new TracerProvider({
        spanProcessors: [
            new BatchSpanProcessor({ exporter: new OTLPTraceExporter({ url: '/v1/traces' }) }),
        ],
    }),
);
```

`StackContextManager` doesn't keep the active span across an `await`. A call's span is a child of the span that is active when you make the call, so make it before your code awaits anything inside that span. The hook's own spans don't depend on this: each call's span and its provider spans end and are exported, with their outcomes, under any context manager.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```toml title="gradle/libs.versions.toml"
[libraries]
event-spec-hooks-otel = { module = "io.event-spec:kotlin-hooks-otel", version.ref = "event-spec" }
```

```kotlin
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.otel.OtelHook

val client = Client(
    ClientOptions(
        providers = listOf(amplitudeProvider),
        hooks = listOf(OtelHook()),
    ),
)
```

The package depends on the OpenTelemetry API (`io.opentelemetry:opentelemetry-api`), never on an SDK: the hook uses your application's OpenTelemetry setup. `OtelHook()` uses the tracer provider of the global `OpenTelemetry`, looked up on each call, so it can be created before your SDK is registered. Pass `OtelHook(tracerProvider)` to use another one.

The call span is a child of the span current when `track` is called. In coroutines, make your span current with `withContext(span.asContextElement())` from `opentelemetry-extension-kotlin`, as with any OpenTelemetry code; the hook carries the context across the coroutines and threads a call runs on.

</TabItem>
<TabItem value="swift" label="Swift">

The Swift hook is built on [swift-distributed-tracing](https://github.com/apple/swift-distributed-tracing), Swift's tracing API, so it depends on no tracing backend. Export the spans to OpenTelemetry by bootstrapping [swift-otel](https://github.com/swift-otel/swift-otel), or any other tracer.

The hook is behind the package's `DistributedTracing` trait: enable the trait and add the `EventSpecTracing` library. Apps that leave the trait off never download swift-distributed-tracing.

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@", traits: ["DistributedTracing"]),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecTracing", package: "event-spec"),
        ]
    ),
]
```

To use the logging hook as well, enable both traits: `traits: ["SwiftLog", "DistributedTracing"]`.

```swift
import EventSpecAnalytics
import EventSpecTracing

let client = Client(
    providers: [amplitudeProvider],
    hooks: [TracingHook()]
)
```

`TracingHook()` uses `InstrumentationSystem.tracer`, looked up when the hook is created, so call `InstrumentationSystem.bootstrap` first. Pass `TracingHook(tracer:)` to use another tracer. The call span is a child of the span in `ServiceContext.current`, which `withSpan` and the other swift-distributed-tracing APIs set.

Package traits need Swift 6.1 (Xcode 16.3) or later.

</TabItem>
<TabItem value="python" label="Python">

```bash
uv add event-spec-otel   # or: pip install event-spec-otel
```

```python
from event_spec import Client
from event_spec_otel import OtelHook

client = Client([amplitude_provider], hooks=[OtelHook()])
```

The package depends on `opentelemetry-api` only, never on `opentelemetry-sdk`: the hook uses your application's OpenTelemetry setup. `OtelHook()` uses the global tracer provider, so it can be created before your SDK setup runs. Pass `OtelHook(tracer_provider)` to use another one.

</TabItem>
</Tabs>

## What it traces

One `track` sent to two providers, one of which fails, records three spans:

```
request                                  (your span, if one is active)
└── analytics track                      event: Product Viewed
    ├── analytics track amplitude        outcome: delivered
    └── analytics track event-spec       outcome: failed, status Error, exception event
```

The call span is a child of the active span: in Go, the one in the context passed to `Track` (or `Identify`, …); in TypeScript, Kotlin and Python, the one current in OpenTelemetry's context when `track` is called; in Swift, the one in `ServiceContext.current`. With none, it is the root of a new trace. It ends after the last provider. Each provider span covers that provider's call, so its duration is the provider's latency.

| Attribute | Span | Meaning |
|-----------|------|---------|
| `analytics.event.name` | call, provider | Event name; `$identify`, `$group`, `$page` or `$alias` for the other operations |
| `analytics.operation` | call, provider | `track`, `identify`, `group`, `page` or `alias` |
| `analytics.provider` | provider | The provider's name |
| `analytics.outcome` | provider; call if dropped | `delivered`, `failed` or `dropped` |
| `analytics.drop_reason` | call | Why a hook dropped the event |
| `error.type` | provider | The type of the provider's error |
| `user.id` | call | The user ID, only when [enabled](#the-user-id-is-not-recorded-by-default) |

A failed provider span also has an error status and the error recorded as an exception event.

These attribute names are the same in every event-spec SDK, so traces from services in different languages can be queried together.

### Dropped events

A hook that drops an event, such as [sampling](./sampling.md) or [validation](./validation.md), stops the call before any provider:

- **Tracing before sampling** records the call span, ended as soon as the event is dropped, with `analytics.outcome` `dropped` and the reason in `analytics.drop_reason`. It has no provider spans. A dropped event is not an error, so the span's status is left unset.
- **Tracing after sampling** records only the events that are sent.

<Tabs>
<TabItem value="go" label="Go">

```go
analytics.WithHooks(
    analyticsotel.New(), // traces every call, including the ones sampling drops
    validation.New(lookup, logger),
    sampling.New(lookup),
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
new Client({
    hooks: [
        new OtelHook(), // traces every call, including the ones sampling drops
        new ValidationHook(schemaLookup),
        new SamplingHook(samplingLookup),
    ],
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
ClientOptions(
    hooks = listOf(
        OtelHook(), // traces every call, including the ones sampling drops
        ValidationHook(schemaValidator),
        SamplingHook(samplingLookup),
    ),
)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
Client(
    hooks: [
        TracingHook(), // traces every call, including the ones sampling drops
        ValidationHook(lookup: schemaLookup),
        SamplingHook(lookup: samplingLookup),
    ]
)
```

</TabItem>
<TabItem value="python" label="Python">

```python
Client(
    providers,
    hooks=[
        OtelHook(),  # traces every call, including the ones sampling drops
        ValidationHook(schema_lookup),
        SamplingHook(sampling_lookup),
    ],
)
```

</TabItem>
</Tabs>

### The user ID is not recorded by default

A user ID is personal data, and traces are often kept longer and seen by more people than analytics data. To record it as `user.id` on the call span:

<Tabs>
<TabItem value="go" label="Go">

```go
analyticsotel.New(analyticsotel.WithUserID())
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
new OtelHook({ userId: true });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
OtelHook(recordUserId = true)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
TracingHook(recordUserId: true)
```

</TabItem>
<TabItem value="python" label="Python">

```python
OtelHook(record_user_id=True)
```

</TabItem>
</Tabs>

## Trace context on provider requests

Provider calls run inside their provider span. To send the trace context with the providers' HTTP requests, so the receiving service can continue the trace, wrap each provider's HTTP transport:

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "go.opentelemetry.io/otel"
    "go.opentelemetry.io/otel/propagation"

    analyticsotel "github.com/dejanradmanovic/event-spec/hooks/otel"
    eventspec "github.com/dejanradmanovic/event-spec/provider/event-spec"
)

// Once, at startup: the propagator decides which headers are sent.
otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
    propagation.TraceContext{}, propagation.Baggage{},
))

cfg := eventspec.Config{BaseURL: "https://events.internal", APIKey: apiKey, Source: "api"}
cfg.WrapTransport = analyticsotel.Transport
serverProvider, err := eventspec.New(cfg)
```

`analyticsotel.Transport` only adds the headers. For an HTTP client span per request as well, use `otelhttp.NewTransport` from `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` instead:

```go
cfg.WrapTransport = func(next http.RoundTripper) http.RoundTripper {
    return otelhttp.NewTransport(next)
}
```

`WrapTransport` is a field of every Go provider's `ProviderConfig`, and each retry attempt goes through it.

</TabItem>
<TabItem value="ts" label="TypeScript">

Providers make their requests with `fetch` inside their provider span, so if your application already instruments `fetch`, with `@opentelemetry/instrumentation-undici` in Node or `@opentelemetry/instrumentation-fetch` in browsers, the headers are added with no further setup, along with an HTTP client span per request.

Without that instrumentation, give each provider `traceContextFetch()`, which adds the headers using the global propagator:

```typescript
import { traceContextFetch } from '@event-spec/hooks-otel';

const serverProvider = new EventSpecProvider({
    baseURL: 'https://events.internal',
    apiKey,
    source: 'api',
    fetch: traceContextFetch(),
});
```

`fetch` is a field of every TypeScript provider's config, and each retry attempt goes through it. `traceContextFetch(myFetch)` wraps a fetch of your own instead of the global one.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Providers make their requests with their provider span current. If your application runs the OpenTelemetry Java agent, it instruments those requests and adds the headers with no further setup, along with an HTTP client span per request.

Without the agent, give each provider `traceContextHeaders()`, which adds the headers using the global propagator:

```kotlin
import io.eventspec.analytics.otel.traceContextHeaders

val serverProvider = EventSpecProvider(
    EventSpecConfig(
        baseUrl = "https://events.internal",
        apiKey = apiKey,
        source = "api",
        providerConfig = ProviderConfig(requestHeaders = traceContextHeaders()),
    ),
)
```

`requestHeaders` is a field of every Kotlin provider's `ProviderConfig`, and each retry attempt calls it. `traceContextHeaders(propagator)` uses a propagator of your own instead of the global one.

</TabItem>
<TabItem value="swift" label="Swift">

Providers send their requests with their provider span's context bound in `ServiceContext.current`. Give each provider a `TraceContextTransport`, which adds the headers through the bootstrapped instrument (for swift-otel, the W3C propagator) and then sends the request with the default transport:

```swift
import EventSpecServerProvider
import EventSpecTracing

let serverProvider = try EventSpecProvider(
    config: EventSpecConfig(baseURL: "https://events.internal", apiKey: apiKey, source: "ios"),
    transport: TraceContextTransport()
)
```

`TraceContextTransport(wrapping:)` wraps a transport of your own instead of `URLSessionTransport()`. Each retry attempt goes through it.

</TabItem>
<TabItem value="python" label="Python">

Providers send their requests with their provider span current. If your application runs `opentelemetry-instrumentation-urllib`, it instruments those requests and adds the headers with no further setup, along with an HTTP client span per request.

Without it, give each provider `trace_context_headers()`, which adds the headers using the global propagator:

```python
from event_spec import ProviderConfig
from event_spec_otel import trace_context_headers
from event_spec_provider import EventSpecConfig, EventSpecProvider

server_provider = EventSpecProvider(
    EventSpecConfig(
        base_url="https://events.internal",
        api_key=api_key,
        source="api",
        provider_config=ProviderConfig(request_headers=trace_context_headers()),
    )
)
```

`request_headers` is a field of every Python provider's `ProviderConfig`, and each retry attempt calls it. `trace_context_headers(propagator)` uses a propagator of your own instead of the global one.

</TabItem>
</Tabs>

Requests made during a call carry that call's provider span. A provider that batches events sends them later, in a request of its own that is not part of any one call's trace; a request made by `flush()` carries the span around the flush. The event-spec server provider batches every call. Amplitude batches `track` calls, while its `identify`, `group` and `alias` calls are sent straight away and carry the trace context.

## Without an OpenTelemetry SDK

If your application doesn't set up an OpenTelemetry SDK, the global tracer provider is a no-op: the hook creates no spans, sends no headers and changes nothing about delivery. Its cost is a couple of microseconds per call at most.
