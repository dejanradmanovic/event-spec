---
sidebar_position: 5
---

# Python SDK

The Python SDK provides the analytics runtime for Python services, workers and scripts: Django, Flask, FastAPI, Celery tasks and command-line tools. The API is synchronous, the client is thread-safe, and none of the packages has a dependency outside the standard library.

## Packages

| Package | Import | Purpose |
|---------|--------|---------|
| `event-spec` | `event_spec` | Core runtime — `Client`, `Provider` and `Hook` protocols, context, event queue, [`NoopProvider`](../providers/noop.md) |
| `event-spec-amplitude` | `event_spec_amplitude` | [Amplitude](../providers/amplitude.md) batch API adapter |
| `event-spec-provider` | `event_spec_provider` | [event-spec server](../providers/event-spec.md) thin client |
| `event-spec-generic-http` | `event_spec_generic_http` | [Generic HTTP provider](../providers/generic-http.md): JSON to endpoints you configure, with OAuth 2.0 tokens |
| `event-spec-posthog` | `event_spec_posthog` | [PostHog provider](../providers/posthog.md): PostHog's capture API, on PostHog Cloud or self-hosted |
| `event-spec-mixpanel` | `event_spec_mixpanel` | [Mixpanel provider](../providers/mixpanel.md): Mixpanel's track, import and profile APIs, in apps and on servers |
| `event-spec-segment` | `event_spec_segment` | [Segment provider](../providers/segment.md): Segment's HTTP Tracking API, in the US or EU region |
| `event-spec-rudderstack` | `event_spec_rudderstack` | [RudderStack provider](../providers/rudderstack.md): a RudderStack data plane's HTTP API, Cloud or self-hosted |
| `event-spec-ga4` | `event_spec_ga4` | [Google Analytics 4 provider](../providers/ga4.md): GA4's Measurement Protocol, for web and app data streams |
| `event-spec-logging` | `event_spec_logging` | [Logging hook](../hooks/logging.md): structured `logging` lines for every call and provider outcome |
| `event-spec-otel` | `event_spec_otel` | [OpenTelemetry hook](../hooks/otel.md): spans for every call and provider, and trace context on provider requests |

Install `event-spec` and the provider package you use.

## Requirements

- Python 3.11 or later

## Installation

With [uv](https://docs.astral.sh/uv/):

```bash
uv add event-spec event-spec-amplitude
```

With pip:

```bash
pip install event-spec event-spec-amplitude
```

The provider and hook packages are released together with `event-spec` and require the same version, so installing a provider installs the matching runtime.

## Setup

```python
from event_spec import Client
from event_spec_amplitude import AmplitudeConfig, AmplitudeProvider

amplitude = AmplitudeProvider(AmplitudeConfig(api_key="YOUR_AMPLITUDE_API_KEY"))

client = Client([amplitude])
```

Create one client when your application starts and share it; `Client` is safe to use from every thread.

## Tracking events

```python
from event_spec import Event

client.track(
    Event(
        "Product Viewed",
        {
            "product_id": "SKU-123",
            "category": "electronics",
            "price": 29.99,
        },
    )
)
```

Property values must be JSON-compatible: `str`, `int`, `float`, `bool`, `None`, and lists or dicts of those.

### When `track` raises

`track` raises only when a hook rejects the event before any provider sees it, for example a [validation](../hooks/validation.md) failure (`ValidationError`) or an event whose spec is deleted (`DeletedEventError`):

```python
from event_spec import ValidationError

try:
    client.track(Event("Checkout Started", {"cart_value": "not a number"}))
except ValidationError as err:
    for violation in err.violations:
        print(violation.field, violation.message)
```

An event left out by [sampling](../hooks/sampling.md) is not an error: `track` returns normally. A provider failing to deliver does **not** raise from `track` either.

### Per-provider outcomes

Use `track_detailed` for each provider's result:

```python
result = client.track_detailed(Event("Checkout Started"))
# result.success         — providers that accepted the event
# result.failed          — providers that failed; each has `provider_name` and `error`
# result.partial_success — at least one accepted it
# result.dropped         — dropped on purpose before any provider (sampling, draft, noop),
#                          with the reason in `result.drop_reason`
```

## Identify

```python
client.identify("user-123", {"email": "alice@example.com", "plan": "pro"})
```

## Group

```python
client.group("org-456", {"name": "Acme Corp", "plan": "enterprise"})
```

The user is taken from the context (see below).

## Page

```python
client.page("Checkout", {"url": "/checkout"})
```

Not every provider supports it; Amplitude doesn't — see the [capability matrix](../providers/index.md).

## Alias

```python
client.alias("user-123", "anon-abc")
```

## Context propagation

Set process-wide metadata once at startup:

```python
from event_spec import AnalyticsContext, set_global_context

set_global_context(
    AnalyticsContext(
        attributes={
            "app": {"name": "my-service", "version": "2.1.0"},
            "environment": "production",
        }
    )
)
```

Bind the current user for the duration of a request with `event_spec.transaction`, typically in your framework's request middleware. It is kept in a `contextvars` variable, so it is correct across threads and asyncio tasks, and it is restored when the block exits:

```python
import event_spec


def handle_checkout(user_id: str) -> None:
    with event_spec.transaction(AnalyticsContext(user_id=user_id)):
        # Every event tracked in here, by any client, carries this user id.
        client.track(Event("Checkout Started"))
```

To pass the context explicitly instead, bind it to a copy of the client; the original client is unchanged:

```python
req_client = client.with_transaction(AnalyticsContext(user_id="user-123"))
req_client.track(Event("Checkout Started"))
```

Set a client's own context with `client.set_context(...)`, and override it for a single call with `TrackOptions`:

```python
from event_spec import TrackOptions

client.track(
    Event("Shared Link"),
    TrackOptions(context=AnalyticsContext(attributes={"campaign": "spring"})),
)
```

See [Context propagation](../concepts/context.md) for how the four levels merge.

## Using generated wrappers

Generate a package inside your project:

```bash
event-spec generate --lang python --out ./myapp/analytics
```

```python
from myapp.analytics import EventSpec

es = EventSpec(client)

es.product_viewed({"category": "electronics", "product_id": "SKU-123"})
```

Properties are a `TypedDict`, so mypy, pyright and your editor report a misspelled or missing property, and enum values that aren't in the spec. See [Code generation](../concepts/codegen.md#python) for the generated files.

### Draft events

Events whose spec has `status: draft` are dropped by default. To send them, for example in development:

```python
client = Client([amplitude], allow_draft_dispatch=True)
```

## Built-in hooks

```python
from event_spec import SamplingHook, ValidationHook
from myapp.analytics import sampling_lookup, schema_lookup

sampling_hook = SamplingHook(sampling_lookup)
validation_hook = ValidationHook(schema_lookup)

client = Client([amplitude], hooks=[validation_hook, sampling_hook])
```

The lookups come from the [event catalog](../concepts/codegen.md#event-catalog) that `event-spec generate` writes, so each hook applies the spec's `hooks.sampling` and `hooks.validation` settings.

The [logging hook](../hooks/logging.md) is a separate package, `event-spec-logging`, and so is the [OpenTelemetry hook](../hooks/otel.md), `event-spec-otel`.

See [Validation](../hooks/validation.md), [Sampling](../hooks/sampling.md), and [Custom hooks](../hooks/custom.md).

## Global API

For scripts and small services, the module-level functions use a process-wide set of providers instead of a `Client` you pass around:

```python
import event_spec

event_spec.set_global_providers(amplitude)
event_spec.track(Event("Job Finished", {"rows": 1200}))
event_spec.shutdown()
```

## Threads and asyncio

The API is synchronous, so it can be called from any framework without an event loop.

- **Queued providers** return without waiting for the network. The Amplitude provider buffers events and sends them in batches from a background thread, in the order the calls were made. A call costs the hooks plus an enqueue.
- **The event-spec server provider** sends each call as one request and returns once the server has accepted it. In asyncio code, run it off the event loop:

  ```python
  import asyncio

  await asyncio.to_thread(client.track, Event("Checkout Started"))
  ```

## Flush and shutdown

Queued providers send what is still buffered when the interpreter exits normally, the end of a script included. To send it at a point of your choosing, for example before a worker process is recycled:

```python
client.flush()
```

When you are done with a client:

```python
client.shutdown()
```

Both raise an `ExceptionGroup` with one exception per provider that failed. Nothing is sent after `os._exit()`, a fatal signal or `SIGKILL`; call `flush()` yourself where that matters.

## Writing your own provider

Implement the `Provider` protocol; see [Custom Provider](../providers/custom.md#implementing-the-interface-python).
