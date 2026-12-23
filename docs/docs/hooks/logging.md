---
sidebar_position: 4
---

# Logging Hook

The logging hook writes a structured log line for every analytics call and for each provider's outcome, so you can see what was sent, where it went, how long it took and what failed.

It is a separate package: add it only if you want it. It is available in Go, where it logs through the standard library's `log/slog`; packages for TypeScript, Kotlin, Swift and Python are planned.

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
| `properties` | dispatch | Property (or trait) names, sorted. Values only with `WithPropertyValues` |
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
</Tabs>

Failures are always logged at error level, whatever `WithLevel` is set to. Setting it to `Debug` keeps successful calls out of production logs while still reporting failures.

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
</Tabs>

The function receives the context passed to `Track` (or `Identify`, …). When it returns `""`, the hook generates an ID.

## Order with other hooks

Hooks run in the order they are registered. A hook that drops an event, such as [sampling](./sampling.md), stops the hooks after it:

- **Logging after sampling** logs only the events that are sent. A sampled-out event leaves no line.
- **Logging before sampling** also logs the dispatch line of events that sampling then drops, with no provider line after it.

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
</Tabs>
