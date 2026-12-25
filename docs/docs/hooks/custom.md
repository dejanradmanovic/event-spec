---
sidebar_position: 5
---

# Custom Hooks

Custom hooks let you inject logic at any point in the event lifecycle without modifying providers or generated wrappers.

## Common use cases

- **Consent / privacy** — drop events for users who have not given consent
- **PII stripping** — remove or hash sensitive property values before dispatch
- **Enrichment** — add server-side properties (e.g. experiment assignments, feature flags)
- **Logging / observability** — emit structured logs or spans
- **A/B test tagging** — annotate events with active experiment variants

## Writing a custom hook

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "context"
    "github.com/dejanradmanovic/event-spec/hooks"
)

type ConsentHook struct {
    hooks.UnimplementedHook
    consentStore ConsentStore
}

// Before runs once before any provider receives the event.
// Return hooks.Drop to drop it; any other error cancels it with that error.
func (h *ConsentHook) Before(
    ctx context.Context,
    hc hooks.HookContext,
    hints hooks.HookHints,
) (*hooks.EventEnvelope, error) {
    if hc.Context.UserID == "" {
        return nil, nil // anonymous users always pass
    }
    if !h.consentStore.HasConsent(hc.Context.UserID, "analytics") {
        return nil, hooks.Drop("no analytics consent")
    }
    return nil, nil // pass through unchanged
}

// Finally runs after every provider result (success or failure).
func (h *ConsentHook) Finally(
    ctx context.Context,
    hc hooks.HookContext,
    result hooks.HookResult,
    hints hooks.HookHints,
) {
    log.Printf("event=%s provider=%s delivered=%t", hc.EventName, hc.Provider, result.Delivered)
}
```

Register it:

```go
client := analytics.NewClient(
    analytics.WithProviders(amp),
    analytics.WithHooks(&ConsentHook{consentStore: store}),
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import {
    EventDroppedError,
    UnimplementedHook,
    type HookContext,
    type HookHints,
    type HookResult,
    type EventEnvelope,
} from '@dejanradmanovic/event-spec-api';

class ConsentHook extends UnimplementedHook {
    constructor(private consentStore: ConsentStore) {
        super();
    }

    async before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null> {
        if (!hc.context?.userId) return null; // anonymous users pass through
        const hasConsent = await this.consentStore.hasConsent(hc.context.userId, 'analytics');
        // Throw EventDroppedError to drop it; any other error cancels it with that error.
        if (!hasConsent) throw new EventDroppedError('no analytics consent');
        return null; // pass through unchanged
    }

    finally(hc: HookContext, result: HookResult, hints?: HookHints): void {
        console.log(`event=${hc.eventName} delivered=${result.delivered}`);
    }
}

const client = new Client({
    providers: [amp],
    hooks: [new ConsentHook(store)],
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.*

class ConsentHook(private val consentStore: ConsentStore) : UnimplementedHook() {

    // before runs once before any provider receives the event.
    // Throw EventDroppedError to drop it; any other exception cancels it with that exception.
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
        if (hc.context.userId.isEmpty()) return null // anonymous users always pass
        if (!consentStore.hasConsent(hc.context.userId, "analytics")) {
            throw EventDroppedError("no analytics consent")
        }
        return null // pass through unchanged
    }

    // finally runs after every provider result (success or failure).
    override fun finally(hc: HookContext, result: HookResult, hints: HookHints) {
        println("event=${hc.eventName} delivered=${result.delivered}")
    }
}

val client = Client(ClientOptions(
    providers = listOf(amp),
    hooks = listOf(ConsentHook(store)),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics

struct ConsentHook: Hook {
    let consentStore: ConsentStore

    // before runs once before any provider receives the event.
    // Throw EventDroppedError to drop it; any other error cancels it with that error.
    func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
        if hc.context.userId.isEmpty { return nil }  // anonymous users always pass
        guard await consentStore.hasConsent(hc.context.userId, for: "analytics") else {
            throw EventDroppedError(reason: "no analytics consent")
        }
        return nil  // pass through unchanged
    }

    // finally runs after every provider result (success or failure).
    func finally(_ hc: HookContext, result: HookResult, hints: HookHints) {
        print("event=\(hc.eventName) delivered=\(result.delivered)")
    }
}

let client = Client(providers: [amplitude], hooks: [ConsentHook(consentStore: store)])
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import (
    BaseHook,
    Client,
    EventDroppedError,
    EventEnvelope,
    HookContext,
    HookHints,
    HookResult,
)


class ConsentHook(BaseHook):
    def __init__(self, consent_store: ConsentStore) -> None:
        self.consent_store = consent_store

    # before runs once before any provider receives the event.
    # Raise EventDroppedError to drop it quietly; any other exception cancels it with an error.
    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        if not hc.context.user_id:
            return None  # anonymous users always pass
        if not self.consent_store.has_consent(hc.context.user_id, "analytics"):
            raise EventDroppedError("no analytics consent")
        return None  # pass through unchanged

    # finally_ runs after every provider result (success or failure).
    def finally_(self, hc: HookContext, result: HookResult, hints: HookHints) -> None:
        print(f"event={hc.event_name} delivered={result.delivered}")


client = Client([amplitude], hooks=[ConsentHook(store)])
```

</TabItem>
</Tabs>

## Dropping an event

A hook that filters events, such as one for consent, bot traffic, internal users or test accounts, drops them on purpose. Nothing has gone wrong, so the call doesn't fail. Return or throw the drop result from `before`, as the consent hook above does:

| Language | Drop the event |
|---|---|
| Go | `return nil, hooks.Drop("reason")` |
| TypeScript | `throw new EventDroppedError('reason')` |
| Kotlin | `throw EventDroppedError("reason")` |
| Swift | `throw EventDroppedError(reason: "reason")` |
| Python | `raise EventDroppedError("reason")` |

The event is then dropped:

- No provider gets it, and the later hooks' `before` doesn't run.
- The call (`track`, `identify`, …) returns normally. Its detailed variant reports the event as dropped, with the hook's reason.
- The hooks that already ran see the drop when the call ends, so the [logging hook](logging.md) writes a dropped line with a `drop_reason` field, and the [OpenTelemetry hook](otel.md) marks the call span as dropped with `analytics.drop_reason`. Neither records it as an error.
- Through the registry server's [relay](../server/relay.md), a dropped event is answered with `202 Accepted`, like one that was sent.

[Sampling](sampling.md) drops events the same way, and its own error is a kind of drop result, so checks for it keep working.

Any other error from `before` still cancels the call with that error: use it when something is wrong, such as an event that fails [validation](validation.md).

The consent state itself comes from your app's consent tool, or wherever you record it: the hook only asks it, and event-spec doesn't keep consent categories or state.

## Mutating the envelope

Hooks can add, remove, or modify properties in the `EventEnvelope.Properties` map. Changes affect what all providers receive:

<Tabs>
<TabItem value="go" label="Go">

```go
func (h *EnrichmentHook) Before(ctx context.Context, hc hooks.HookContext, hints hooks.HookHints) (*hooks.EventEnvelope, error) {
    hc.Envelope.Properties["server_timestamp"] = time.Now().UTC().Unix()
    hc.Envelope.Properties["region"] = h.region
    // Remove PII
    delete(hc.Envelope.Properties, "email")
    return hc.Envelope, nil
}
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
async before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null> {
    const msg = hc.message as EventEnvelope;
    const { email, ...rest } = msg.properties; // strip PII
    return {
        ...msg,
        properties: {
            ...rest,
            server_timestamp: Date.now(),
            region: this.region,
        },
    };
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
    val env = hc.message as? EventEnvelope ?: return null
    val stripped = env.properties.filterKeys { it != "email" } // strip PII
    return env.copy(properties = stripped + mapOf(
        "server_timestamp" to System.currentTimeMillis(),
        "region" to region,
    ))
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
    var envelope = hc.message
    envelope.properties["email"] = nil  // strip PII
    envelope.properties["server_timestamp"] = Int(Date().timeIntervalSince1970 * 1000)
    envelope.properties["region"] = region
    return envelope
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
import dataclasses
import time

from event_spec import BaseHook, EventEnvelope, HookContext, HookHints


class EnrichHook(BaseHook):
    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        properties = {k: v for k, v in hc.message.properties.items() if k != "email"}  # strip PII
        properties["server_timestamp"] = int(time.time() * 1000)
        properties["region"] = region
        return dataclasses.replace(hc.message, properties=properties)
```

</TabItem>
</Tabs>

## Running the call in your own context

Tracing needs two things the basic stages don't give: running the rest of the call inside a context the hook creates, such as an active span, and knowing when the call is over. Hooks in every SDK can opt into both. A hook that doesn't works exactly as before.

- **The call's context.** The rest of the call runs inside a context the hook creates: later hooks, every provider and every later stage. A per-provider context covers one provider's call and its stages.
- **Completion.** A `complete` stage runs once per call, after every provider's `finally`. If a hook's `before` cancels the call, for example when sampling drops the event, `complete` runs straight away with that error, for every hook whose `before` had run.

<Tabs>
<TabItem value="go" label="Go">

Two optional interfaces in the `hooks` package:

- **`hooks.ContextHook`** adds `BeforeContext`, which the client calls *instead of* `Before`, and which also returns the context for the rest of the call. Its `ProviderContext` runs once per provider, just before that provider is called, and returns the context for that provider's call and stages.
- **`hooks.CompleteHook`** adds `Complete`.

```go
type spanHook struct{ hooks.UnimplementedHook }

func (spanHook) BeforeContext(ctx context.Context, hc hooks.HookContext, _ hooks.HookHints) (context.Context, *hooks.EventEnvelope, error) {
    ctx, _ = tracer.Start(ctx, "analytics "+hc.Operation)
    return ctx, nil, nil // providers now run inside the span
}

func (spanHook) ProviderContext(ctx context.Context, _ hooks.HookContext) context.Context {
    return ctx
}

func (spanHook) Complete(ctx context.Context, _ hooks.HookContext, err error) {
    trace.SpanFromContext(ctx).End() // also when a later hook dropped the event
}
```

Because `BeforeContext` replaces `Before`, a hook that implements it does its `Before` work there.

</TabItem>
<TabItem value="ts" label="TypeScript">

Three optional methods of `Hook`:

- **`withCall(hc, run)`** is called right after the hook's `before`. The client runs the rest of the call inside `run`.
- **`withProvider(hc, run)`** wraps one provider's call and its `after`, `error` and `finally`; `hc.provider` is set.
- **`complete(hc, err?)`** runs once per call.

`withCall` and `withProvider` must call `run` once and return its result.

```typescript
import { context, trace } from '@opentelemetry/api';
import { UnimplementedHook, type HookContext } from '@dejanradmanovic/event-spec-api';

class SpanHook extends UnimplementedHook {
    withCall<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
        const span = tracer.startSpan(`analytics ${hc.operation}`);
        // Providers, and the fetch calls they make, now run inside the span.
        return context.with(trace.setSpan(context.active(), span), run);
    }

    complete(_hc: HookContext, _err?: Error): void {
        trace.getActiveSpan()?.end(); // also when a later hook dropped the event
    }
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

Three optional members of `Hook`, with defaults that do nothing:

- **`withCall(hc, block)`** is called right after the hook's `before`. The client runs the rest of the call inside `block`, so a hook can run it in its own coroutine context.
- **`withProvider(hc, block)`** wraps one provider's call and its `after`, `error` and `finally`; `hc.provider` is set.
- **`complete(hc, error)`** runs once per call; `error` is `null` unless a `before` cancelled the call.

`withCall` and `withProvider` must call `block` once and return its result.

```kotlin
import io.opentelemetry.api.trace.Span
import io.opentelemetry.context.Context
import io.opentelemetry.extension.kotlin.asContextElement
import kotlinx.coroutines.withContext

class SpanHook : UnimplementedHook() {
    override suspend fun <T> withCall(hc: HookContext, block: suspend () -> T): T {
        val span = tracer.spanBuilder("analytics ${hc.operation}").startSpan()
        // Providers, and the requests they make, now run inside the span.
        return withContext(Context.current().with(span).asContextElement()) { block() }
    }

    override fun complete(hc: HookContext, error: Throwable?) {
        Span.current().end() // also when a later hook dropped the event
    }
}
```

`ProviderConfig.requestHeaders` adds headers to every request a provider makes, retries included. It is called in the coroutine that makes the request, so it sees the context your hook set up.

</TabItem>
<TabItem value="swift" label="Swift">

Conform to **`ContextHook`**, which refines `Hook`. Both of its requirements have default implementations that just run `body`:

- **`withCall(_:_:)`** is called right after the hook's `before`. The client runs the rest of the call inside `body`, so a hook can bind task-local values, such as `ServiceContext.current`, for all of it.
- **`withProvider(_:_:)`** wraps one provider's call and its `after`, `error` and `finally`; `hc.provider` is set.

Every `Hook` also has an optional **`complete(_:error:)`**, which runs once per call; `error` is `nil` unless a `before` cancelled the call.

`withCall` and `withProvider` must call `body` once and return its result.

```swift
import EventSpecAnalytics
import Tracing

struct SpanHook: ContextHook {
  func withCall<T>(_ hc: HookContext, _ body: () async throws -> T) async throws -> T {
    let span = startSpan("analytics \(hc.operation.rawValue)")
    // Ends after every provider, also when a later hook dropped the event.
    defer { span.end() }
    // Providers, and the requests they make, now run with the span's context.
    return try await ServiceContext.withValue(span.context) { try await body() }
  }
}
```

A provider's transport runs in the provider's task, so a transport that wraps the default one sees the context your hook bound.

</TabItem>
<TabItem value="python" label="Python">

Define either or both of two methods, each returning a context manager (`ContextHook` is the protocol they make up):

- **`call_scope(hc)`** is entered right after the hook's `before`. The rest of the call runs inside it: later hooks, every provider and every later stage.
- **`provider_scope(hc)`** is entered for one provider's call and its `after`, `error` and `finally_`; `hc.provider` is set.

Either may return `None` when it has nothing to enter for a call.

There is no separate completion stage: the call scope is left once the call is over. If a later `before` drops the event (`EventDroppedError`, which sampling raises) or cancels it (a validation error), the scope is left with that exception, which the context manager sees, before the client returns or raises.

```python
from opentelemetry import trace
from event_spec import BaseHook, HookContext

tracer = trace.get_tracer(__name__)


class SpanHook(BaseHook):
    def call_scope(self, hc: HookContext):
        # Providers, and the requests they make, now run inside the span. The span ends
        # after every provider, also when a later hook dropped the event, which isn't
        # recorded as an error.
        return tracer.start_as_current_span(
            f"analytics {hc.operation}", record_exception=False, set_status_on_exception=False
        )
```

`ProviderConfig.request_headers` adds headers to every request a provider makes, retries included. It is called in the thread that sends the request, so it sees the context your hook made current.

</TabItem>
</Tabs>

## Hook registration scopes

| Scope | How | Runs for |
|-------|-----|---------|
| Global | `analytics.AddGlobalHook(h)` | All clients |
| Client | `analytics.WithHooks(h)` | This client only |
| Provider | `Provider.Hooks()` return value | This provider's events only |

Execution order within a scope follows registration order. Between scopes: API → Client → Provider in `Before`; reversed in `After`/`Error`/`Finally`.
