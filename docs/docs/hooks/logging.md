---
sidebar_position: 4
---

# Logging Hook

The logging hook writes a structured log line for every analytics call and for each provider's outcome, so you can see what was sent, where it went, how long it took and what failed.

It is a separate package: add it only if you want it. It is available in Go, where it logs through the standard library's `log/slog`, in TypeScript, where it logs to `console` or any logger you pass it, in Kotlin, where it logs through SLF4J, in Swift, where it logs through [swift-log](https://github.com/apple/swift-log), and in Python, where it logs through the standard library's `logging`.

## Setup

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "log/slog"
    "os"

    "github.com/dejanradmanovic/event-spec/analytics"
    "github.com/dejanradmanovic/event-spec/hooks/logging"
)

logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

client := analytics.NewClient(
    analytics.WithProviders(amplitudeProvider),
    analytics.WithHooks(logging.New(logger)),
)
```

`logging.New(nil)` logs to `slog.Default()`. The hook only needs the standard library, so it adds no dependency to your module.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-hooks-logging
```

```typescript
import { Client } from '@dejanradmanovic/event-spec-api';
import { LoggingHook } from '@dejanradmanovic/event-spec-hooks-logging';

const client = new Client({
    providers: [amplitudeProvider],
    hooks: [new LoggingHook({ logger: console })],
});
```

`logger` is anything with `debug`, `info`, `warn` and `error` methods that take a message and an object of fields, such as `console` (the default) or a winston logger. The package has no dependencies of its own.

[pino](https://getpino.io) takes the fields first, so pass it through a small adapter:

```typescript
import pino from 'pino';

const log = pino();
const hook = new LoggingHook({
    logger: {
        debug: (msg, fields) => log.debug(fields, msg),
        info: (msg, fields) => log.info(fields, msg),
        warn: (msg, fields) => log.warn(fields, msg),
        error: (msg, fields) => log.error(fields, msg),
    },
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```toml title="gradle/libs.versions.toml"
[libraries]
event-spec-hooks-logging = { module = "io.event-spec:kotlin-hooks-logging", version.ref = "event-spec" }
```

```kotlin
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.logging.LoggingHook
import org.slf4j.LoggerFactory

val client = Client(
    ClientOptions(
        providers = listOf(amplitudeProvider),
        hooks = listOf(LoggingHook(LoggerFactory.getLogger("analytics"))),
    )
)
```

The fields are SLF4J 2 key-values, so a structured backend writes them as fields: Logback with a JSON encoder (for example `logstash-logback-encoder`), or Log4j 2 with `JsonTemplateLayout`. With a plain pattern layout, add `%kvp` to the pattern to see them. The module depends only on `slf4j-api`; your application picks the backend. `LoggingHook()` with no logger uses one named after the class.

</TabItem>
<TabItem value="swift" label="Swift">

The hook needs swift-log, so it is behind the package's `SwiftLog` trait: enable the trait and add the `EventSpecLogging` library. Apps that leave the trait off never download swift-log.

```swift title="Package.swift"
dependencies: [
    .package(url: "https://github.com/dejanradmanovic/event-spec", from: "@@VERSION@@", traits: ["SwiftLog"]),
],
targets: [
    .target(
        name: "MyApp",
        dependencies: [
            .product(name: "EventSpecAnalytics", package: "event-spec"),
            .product(name: "EventSpecLogging", package: "event-spec"),
        ]
    ),
]
```

```swift
import EventSpecAnalytics
import EventSpecLogging
import Logging

let client = Client(
    providers: [amplitudeProvider],
    hooks: [LoggingHook(logger: Logger(label: "analytics"))]
)
```

The fields are logger metadata, so a structured `LogHandler` writes them as fields; swift-log's default handler prints them after the message. `LoggingHook()` with no logger uses one labelled `event-spec.analytics`, which writes wherever `LoggingSystem.bootstrap` sends logs.

Package traits need Swift 6.1 (Xcode 16.3) or later. Traits are set in a package manifest: in an Xcode app project, depend on event-spec from a local Swift package that enables the trait, if your Xcode version does not let you set traits on a package dependency.

</TabItem>
<TabItem value="python" label="Python">

```bash
uv add event-spec-logging   # or: pip install event-spec-logging
```

```python
import logging

from event_spec import Client
from event_spec_logging import LoggingHook

client = Client([amplitude_provider], hooks=[LoggingHook(logging.getLogger("analytics"))])
```

The fields are passed as `extra`, so they are attributes of each log record and a structured formatter writes them as fields, for example [python-json-logger](https://github.com/nhairs/python-json-logger) or structlog's `ProcessorFormatter`. A plain `logging.Formatter` shows only the message. `LoggingHook()` with no logger uses the `event_spec.analytics` logger. As with any Python logger, `INFO` lines appear only once logging is configured for them, for example with `logging.basicConfig(level=logging.INFO)`. The package depends only on `event-spec`.

</TabItem>
</Tabs>

## What it logs

One `track` sent to two providers, one of which fails, writes three lines:

```json
{"level":"INFO","msg":"analytics event","event":"Product Viewed","operation":"track","user_id":"user-1","anonymous_id":"anon-1","properties":["category","product_id"],"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"}
{"level":"INFO","msg":"analytics event delivered","event":"Product Viewed","operation":"track","provider":"amplitude","outcome":"delivered","latency_ms":12.48,"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736"}
{"level":"ERROR","msg":"analytics event failed","event":"Product Viewed","operation":"track","provider":"event-spec","outcome":"failed","latency_ms":30001.2,"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","error":"..."}
```

| Field | Line | Meaning |
|-------|------|---------|
| `event` | all | Event name; `$identify`, `$group`, `$page` or `$alias` for the other operations |
| `operation` | all | `track`, `identify`, `group`, `page` or `alias` |
| `user_id`, `anonymous_id` | dispatch | Identity from the merged [context](../concepts/context.md) |
| `properties` | dispatch | Property (or trait) names, sorted. Values only when [enabled](#property-values-are-not-logged-by-default) |
| `provider` | provider | The provider's name |
| `outcome` | provider | `delivered`, `dropped` or `failed` |
| `latency_ms` | provider | Milliseconds from dispatch to this provider's result |
| `trace_id` | all | The same on every line of one call |
| `error` | failed | The provider's error |

These field names are the same in every event-spec SDK, so logs from services in different languages can be queried together.

### Property values are not logged by default

Analytics properties often carry personal data, so only property names are logged. To log values as well, for example in development:

<Tabs>
<TabItem value="go" label="Go">

```go
logging.New(logger, logging.WithPropertyValues())
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
new LoggingHook({ logger, propertyValues: true });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
LoggingHook(logger, propertyValues = true)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
LoggingHook(logger: logger, propertyValues: true)
```

</TabItem>
<TabItem value="python" label="Python">

```python
LoggingHook(logger, property_values=True)
```

</TabItem>
</Tabs>

## Options

<Tabs>
<TabItem value="go" label="Go">

```go
logging.New(logger,
    logging.WithLevel(slog.LevelDebug), // level of the dispatch, delivered and dropped lines (default Info)
    logging.WithPropertyValues(),       // log property values, not only names
    logging.WithTraceID(traceIDFromContext),
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
new LoggingHook({
    logger,                  // default console
    level: 'debug',          // 'debug' | 'info' | 'warn': dispatch, delivered and dropped lines (default 'info')
    propertyValues: true,    // log property values, not only names
    traceId: () => currentTraceId(),
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
LoggingHook(
    logger,                       // default: a logger named after the class
    level = Level.DEBUG,          // org.slf4j.event.Level of the dispatch, delivered and dropped lines (default INFO)
    propertyValues = true,        // log property values, not only names
    traceId = { currentTraceId() },
)
```

From Java, the constructor has overloads for the leading parameters: `new LoggingHook(logger)`, `new LoggingHook(logger, Level.DEBUG)`.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
LoggingHook(
    logger: logger,        // default: Logger(label: "event-spec.analytics")
    level: .debug,         // Logger.Level of the dispatch, delivered and dropped lines (default .info)
    propertyValues: true,  // log property values, not only names
    traceId: { _ in currentTraceID() }
)
```

</TabItem>
<TabItem value="python" label="Python">

```python
LoggingHook(
    logger,                       # default: the event_spec.analytics logger
    level=logging.DEBUG,          # level of the dispatch, delivered and dropped lines (default INFO)
    property_values=True,         # log property values, not only names
    trace_id=lambda hc: current_trace_id(),
)
```

</TabItem>
</Tabs>

Failures are always logged at error level, whatever the level is set to. Setting it to debug keeps successful calls out of production logs while still reporting failures.

## Trace IDs

Every line of a call carries the same `trace_id`. By default it is a random ID in the W3C format (32 hex characters), new for each call.

If your service already traces requests, use the active trace's ID instead, so analytics lines join the rest of the request's logs. With OpenTelemetry:

<Tabs>
<TabItem value="go" label="Go">

```go
import "go.opentelemetry.io/otel/trace"

hook := logging.New(logger, logging.WithTraceID(func(ctx context.Context) string {
    if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
        return sc.TraceID().String()
    }
    return "" // no active trace: generate one
}))
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { trace } from '@opentelemetry/api';

const hook = new LoggingHook({
    traceId: () => trace.getActiveSpan()?.spanContext().traceId, // undefined: generate one
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.opentelemetry.api.trace.Span

val hook = LoggingHook(logger, traceId = {
    Span.current().spanContext.takeIf { it.isValid }?.traceId // null: generate one
})
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import OpenTelemetryApi

let hook = LoggingHook(logger: logger, traceId: { _ in
    OpenTelemetry.instance.contextProvider.activeSpan?.context.traceId.hexString // nil: generate one
})
```

</TabItem>
<TabItem value="python" label="Python">

```python
from opentelemetry import trace


def active_trace_id(hc):
    ctx = trace.get_current_span().get_span_context()
    return trace.format_trace_id(ctx.trace_id) if ctx.is_valid else None  # None: generate one


hook = LoggingHook(logger, trace_id=active_trace_id)
```

</TabItem>
</Tabs>

In Go the function receives the context passed to `Track` (or `Identify`, …); in TypeScript, Kotlin, Swift and Python it receives the hook context and reads the active trace itself. When it returns nothing, the hook generates an ID.

## Order with other hooks

Hooks run in the order they are registered. A hook that drops an event, such as [sampling](./sampling.md), stops the hooks after it:

- **Logging after sampling** logs only the events that are sent. A sampled-out event leaves no line.
- **Logging before sampling** also logs events that sampling then drops: their dispatch line, then an `analytics event dropped` line with `outcome: dropped` and a `drop_reason` field, instead of provider lines. Any hook that [drops an event](custom.md#dropping-an-event) after the logging hook is logged the same way, with its own reason.

Neither case logs a dropped event as a failure.

<Tabs>
<TabItem value="go" label="Go">

```go
analytics.WithHooks(
    validation.New(lookup),
    sampling.New(lookup),
    logging.New(logger), // logs what passed validation and sampling
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
new Client({
    hooks: [
        new ValidationHook(schemaLookup),
        new SamplingHook(samplingLookup),
        new LoggingHook({ logger }), // logs what passed validation and sampling
    ],
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
ClientOptions(
    hooks = listOf(
        ValidationHook(validator),
        SamplingHook(samplingLookup),
        LoggingHook(logger), // logs what passed validation and sampling
    ),
)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
Client(
    providers: [amplitudeProvider],
    hooks: [
        ValidationHook(lookup: schemaLookup),
        SamplingHook(lookup: samplingLookup),
        LoggingHook(logger: logger), // logs what passed validation and sampling
    ]
)
```

</TabItem>
<TabItem value="python" label="Python">

```python
Client(
    [amplitude_provider],
    hooks=[
        ValidationHook(schema_lookup),
        SamplingHook(sampling_lookup),
        LoggingHook(logger),  # logs what passed validation and sampling
    ],
)
```

</TabItem>
</Tabs>
