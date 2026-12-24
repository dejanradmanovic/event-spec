---
sidebar_position: 4
---

# Hooks

**Hooks** are the middleware layer for the event pipeline. They execute before and after provider dispatch, enabling cross-cutting concerns like schema validation, sampling, consent checking, PII stripping, and logging — without modifying provider code.

## Lifecycle

`Before` runs **once** and gates all providers. `After`, `Error`, and `Finally` fire **once per provider result**. The registration order is `api → client → call → provider` for `Before` and reversed for `After`/`Error`/`Finally`.

```mermaid
flowchart TD
    A["Track('Product Viewed', ...)"]
    subgraph Before ["Before hooks — api → client → call → provider order"]
        B["validation → sampling → custom"]
    end
    Dropped["Event Dropped"]
    Dispatch["Dispatch providers concurrently"]
    P1["Amplitude.Track()"]
    P2["PostHog.Track()"]
    R["After / Error / Finally\n(provider → call → client → api order)"]

    A --> Before
    Before -->|"any hook returns error"| Dropped
    Before -->|"all pass"| Dispatch
    Dispatch --> P1 & P2
    P1 & P2 --> R
```

## The Hook interface

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
type Hook interface {
    Before(ctx context.Context, hc HookContext, hints HookHints) (*EventEnvelope, error)
    After(ctx context.Context, hc HookContext, result HookResult, hints HookHints) error
    Error(ctx context.Context, hc HookContext, err error, hints HookHints)
    Finally(ctx context.Context, hc HookContext, result HookResult, hints HookHints)
}
```

Use `hooks.UnimplementedHook` as a base and override only the stages you need:

```go
type MyHook struct {
    hooks.UnimplementedHook
}

func (h *MyHook) Before(ctx context.Context, hc hooks.HookContext, hints hooks.HookHints) (*hooks.EventEnvelope, error) {
    // Inspect or mutate the event before dispatch
    if hc.EventName == "Product Viewed" {
        hc.Envelope.Properties["hook_applied"] = true
    }
    return hc.Envelope, nil
}
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
interface Hook {
  // Return a new EventEnvelope to replace the event, null to pass through, throw to drop.
  before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null>;
  after(hc: HookContext, result: HookResult, hints?: HookHints): Promise<void>;
  error(hc: HookContext, err: Error, hints?: HookHints): void;
  finally(hc: HookContext, result: HookResult, hints?: HookHints): void;
}
```

Extend `UnimplementedHook` and override only the stages you need:

```typescript
class MyHook extends UnimplementedHook {
  async before(hc: HookContext, hints?: HookHints): Promise<EventEnvelope | null> {
    // Inspect or mutate the event before dispatch
    if (hc.eventName === 'Product Viewed') {
      return { ...hc.message as EventEnvelope, properties: { ...(hc.message as EventEnvelope).properties, hook_applied: true } };
    }
    return null; // pass through unchanged
  }
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
interface Hook {
  // Return a non-null EventEnvelope to replace the event; throw to cancel.
  suspend fun before(hc: HookContext, hints: HookHints = emptyMap()): EventEnvelope? = null
  suspend fun after(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {}
  fun error(hc: HookContext, err: Throwable, hints: HookHints = emptyMap()) {}
  fun finally(hc: HookContext, result: HookResult, hints: HookHints = emptyMap()) {}
}
```

Extend `UnimplementedHook` and override only the stages you need:

```kotlin
class MyHook : UnimplementedHook() {
    override suspend fun before(hc: HookContext, hints: HookHints): EventEnvelope? {
        // Inspect or mutate the event before dispatch
        if (hc.eventName == "Product Viewed") {
            return EventEnvelope(
                eventName = hc.eventName,
                properties = hc.message.let { (it as? EventEnvelope)?.properties ?: emptyMap() } + mapOf("hook_applied" to true),
                context = hc.context,
            )
        }
        return null // pass through unchanged
    }
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
public protocol Hook: Sendable {
    // Return an EventEnvelope to replace the event, nil to leave it as is; throw to cancel.
    func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope?
    func after(_ hc: HookContext, result: HookResult, hints: HookHints) async throws
    func error(_ hc: HookContext, error: any Error, hints: HookHints)
    func finally(_ hc: HookContext, result: HookResult, hints: HookHints)
}
```

Every stage has a default implementation that does nothing, so a hook implements only the stages it needs:

```swift
struct MyHook: Hook {
    func before(_ hc: HookContext, hints: HookHints) async throws -> EventEnvelope? {
        // Inspect or change the event before dispatch
        guard hc.eventName == "Product Viewed" else { return nil }  // pass through unchanged
        var envelope = hc.message
        envelope.properties["hook_applied"] = true
        return envelope
    }
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
class Hook(Protocol):
    # Return an EventEnvelope to replace the event, None to leave it as is; raise to cancel.
    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None: ...
    def after(self, hc: HookContext, result: HookResult, hints: HookHints) -> None: ...
    def error(self, hc: HookContext, err: Exception, hints: HookHints) -> None: ...
    def finally_(self, hc: HookContext, result: HookResult, hints: HookHints) -> None: ...
```

`finally_` has a trailing underscore because `finally` is a keyword. Subclass `BaseHook`, whose stages do nothing, to implement only the stages you need:

```python
import dataclasses

from event_spec import BaseHook, EventEnvelope, HookContext, HookHints


class MyHook(BaseHook):
    def before(self, hc: HookContext, hints: HookHints) -> EventEnvelope | None:
        # Inspect or change the event before dispatch
        if hc.event_name != "Product Viewed":
            return None  # pass through unchanged
        return dataclasses.replace(
            hc.message, properties={**hc.message.properties, "hook_applied": True}
        )
```

</TabItem>
</Tabs>

## HookContext

`HookContext` is passed to every hook stage:

| Field | Type | Description |
|-------|------|-------------|
| `Operation` | `string` | `"track"`, `"identify"`, etc. |
| `EventName` | `string` | The event name |
| `Context` | `AnalyticsContext` | Merged context chain at time of call |
| `Envelope` | `*EventEnvelope` | Mutable event (Before only) |
| `Provider` | `ProviderMetadata` | Which provider this result is for (After/Error/Finally) |

## EventEnvelope

`EventEnvelope` is the mutable event representation passed through `Before` hooks. Modifying it affects what all providers receive:

<Tabs>
<TabItem value="go" label="Go">

```go
type EventEnvelope struct {
    Name       string
    Properties map[string]any
    // ... identity fields
}
```

Returning an error from `Before` cancels dispatch entirely and marks the event as `Dropped`.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
interface EventEnvelope {
  eventName: string;
  properties: Record<string, unknown>;
  context: AnalyticsContext;
  metadata?: Record<string, unknown>;
}
```

Throwing from `before()` cancels dispatch entirely and marks the event as `Dropped`. Return `null` to pass through unchanged, or return a new `EventEnvelope` to replace the event for all subsequent hooks and providers.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
data class EventEnvelope(
    val eventName: String,
    val properties: Map<String, Any?>,
    val context: AnalyticsContext,
    val metadata: Map<String, Any?> = emptyMap(),
)
```

Throwing from `before()` cancels dispatch entirely and marks the event as `Dropped`. Return `null` to pass through unchanged, or return a new `EventEnvelope` to replace the event.

</TabItem>
<TabItem value="swift" label="Swift">

```swift
public struct EventEnvelope {
    public var eventName: String
    public var properties: [String: Any?]
    public var context: AnalyticsContext
    public var metadata: [String: Any?]
}
```

Throwing from `before` cancels dispatch for every provider, and the call (`track`, `identify`, …) throws that error. Return `nil` to pass through unchanged, or return a modified copy of `hc.message` to replace the event for all later hooks and providers.

</TabItem>
<TabItem value="python" label="Python">

```python
@dataclass(frozen=True)
class EventEnvelope:
    event_name: str
    properties: Mapping[str, object]
    context: AnalyticsContext
    metadata: Mapping[str, object]
```

Raising from `before` cancels dispatch for every provider, and the call (`track`, `identify`, …) raises that error. Raise `EventDroppedError` instead to drop the event quietly: the call returns normally, and `track_detailed` reports it as dropped. Return `None` to pass through unchanged, or a modified copy of `hc.message` (`dataclasses.replace(...)`) to replace the event for all later hooks and providers.

</TabItem>
</Tabs>

## Registering hooks

Hooks can be registered at four scopes. Call-level hooks apply to one call only: they run after the client's hooks and before provider hooks. Generated code uses them to validate events when a source sets [`client_validation`](../spec-reference/source.md).

<Tabs>
<TabItem value="go" label="Go">

```go
// API-level (applies to all clients)
analytics.AddGlobalHook(myHook)

// Client-level
client := analytics.NewClient(
    analytics.WithHooks(validation.New(lookup), sampling.New(samplingHook)),
)

// Call-level (this call only)
client.Track(ctx, event, analytics.WithInvocationHooks(myHook))

// Provider-level (from Provider.Hooks())
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
// API-level (applies to all clients)
addGlobalHooks(myHook);

// Client-level
const client = new Client({
  hooks: [new ValidationHook(lookup), new SamplingHook(samplingHook)],
});

// Call-level (this call only)
await client.track(event, { hooks: [myHook] });

// Provider-level (from provider.hooks())
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
// API-level (applies to all clients)
addGlobalHooks(myHook)

// Client-level
val client = Client(ClientOptions(
    hooks = listOf(ValidationHook(validator), SamplingHook(lookup)),
))

// Call-level (this call only)
client.track(event, TrackOptions(hooks = listOf(myHook)))

// Provider-level (from provider.hooks())
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
// API-level (applies to all clients)
addGlobalHooks(MyHook())

// Client-level
let client = Client(
    providers: [amplitude],
    hooks: [ValidationHook(lookup: schemaLookup), SamplingHook(lookup: samplingLookup)]
)

// Call-level (this call only)
try await client.track(event, options: TrackOptions(hooks: [MyHook()]))

// Provider-level (from the provider's `hooks` property)
```

</TabItem>
<TabItem value="python" label="Python">

```python
import event_spec
from event_spec import Client, SamplingHook, ValidationHook

# API-level (applies to all clients)
event_spec.add_global_hooks(MyHook())

# Client-level
client = Client(
    [amplitude],
    hooks=[ValidationHook(schema_lookup), SamplingHook(sampling_lookup)],
)

# Call-level (this call only)
client.track(event, TrackOptions(hooks=(MyHook(),)))

# Provider-level (from the provider's `hooks()` method)
```

</TabItem>
</Tabs>

## Built-in hooks

| Hook | Package | Status |
|------|---------|--------|
| [Schema validation](../hooks/validation.md) | `hooks/validation` | ✅ Available |
| [Sampling](../hooks/sampling.md) | `hooks/sampling` | ✅ Available |
| [Structured logging](../hooks/logging.md) | `hooks/logging` | ✅ Available |
| [OpenTelemetry spans](../hooks/otel.md) | `hooks/otel` | ✅ Available |

## Writing a custom hook

See [Hooks — Custom](../hooks/custom.md).
