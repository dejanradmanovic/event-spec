---
sidebar_position: 5
---

# OpenTelemetry Hook

The OpenTelemetry hook traces every analytics call: a span for the call, a child span for each provider it is sent to, and the W3C trace context (`traceparent`, `tracestate`) on the providers' HTTP requests. Analytics calls then show up inside the traces of the requests that made them, with each provider's latency and failures.

It is a separate package: add it only if you want it. It is available in Go. Packages for TypeScript, Kotlin, Swift and Python are planned.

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
</Tabs>

## What it traces

One `track` sent to two providers, one of which fails, records three spans:

```
request                                  (your span, if one is active)
└── analytics track                      event: Product Viewed
    ├── analytics track amplitude        outcome: delivered
    └── analytics track event-spec       outcome: failed, status Error, exception event
```

The call span is a child of the span active in the context passed to `Track` (or `Identify`, …), or the root of a new trace when there is none. It ends after the last provider. Each provider span covers that provider's call, so its duration is the provider's latency.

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
</Tabs>

### The user ID is not recorded by default

A user ID is personal data, and traces are often kept longer and seen by more people than analytics data. To record it as `user.id` on the call span:

<Tabs>
<TabItem value="go" label="Go">

```go
analyticsotel.New(analyticsotel.WithUserID())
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
</Tabs>

Requests made during a call carry that call's provider span. A provider that batches events sends them later, in a request of its own that is not part of any one call's trace. Amplitude batches `track` calls, while its `identify`, `group` and `alias` calls are sent straight away and carry the trace context.

## Without an OpenTelemetry SDK

If your application doesn't set up an OpenTelemetry SDK, the global tracer provider is a no-op: the hook creates no spans, sends no headers and changes nothing about delivery. Its cost per call is a few small allocations.
