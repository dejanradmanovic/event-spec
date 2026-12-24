---
sidebar_position: 1
---

# Hooks Overview

Hooks are the middleware layer for event-spec's event pipeline. They execute at four lifecycle stages around provider dispatch, enabling cross-cutting concerns like validation, sampling, consent, PII stripping, and observability without touching provider code.

## Execution order

```mermaid
flowchart TD
    A["Track('Product Viewed', {...})"]
    subgraph Before ["Before — api → client → call → provider order"]
        B1["1. ValidationHook.Before"]
        B2["2. SamplingHook.Before"]
        B3["3. CustomHook.Before — may mutate envelope"]
        B1 --> B2 --> B3
    end
    Dropped["Event Dropped"]
    Dispatch["Dispatch providers concurrently"]
    P1["Amplitude.Track()"]
    P2["PostHog.Track()"]
    subgraph After ["Per-provider — provider → call → client → api order"]
        R["After(result)  OR  Error(err)\nFinally(result) — always runs"]
    end

    A --> Before
    B1 -->|"may drop"| Dropped
    B2 -->|"may drop"| Dropped
    B3 --> Dispatch
    Dispatch --> P1 & P2
    P1 & P2 --> After
```

`Before` runs **once** for all providers. A non-nil error return from any `Before` hook cancels the entire dispatch and marks the event as `Dropped`.

`After`, `Error`, and `Finally` run **once per provider result** in reverse registration order.

Besides the API and client levels below, hooks can be passed for a single call, in its track options. They run after the client's hooks and before provider hooks. See [Registering hooks](../concepts/hooks.md#registering-hooks).

## Base type

Use `UnimplementedHook` as a base to get no-op implementations of all four stages, then override only the ones you need:

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
type MyHook struct {
    hooks.UnimplementedHook
}
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
class MyHook extends UnimplementedHook {
  // override only the stages you need
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
class MyHook : UnimplementedHook() {
    // override only the stages you need
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
struct MyHook: Hook {
    // implement only the stages you need
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import BaseHook


class MyHook(BaseHook):
    # override only the stages you need
    pass
```

</TabItem>
</Tabs>

## Registering hooks

<Tabs>
<TabItem value="go" label="Go">

```go
// Client-level hooks
client := analytics.NewClient(
    analytics.WithHooks(
        validation.New(lookup),
        sampling.New(cfg),
    ),
)

// API-level (applies to all clients)
analytics.AddGlobalHook(myCustomHook)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
// Client-level hooks
const client = new Client({
  hooks: [new ValidationHook(lookup), new SamplingHook(cfg)],
});

// API-level (applies to all clients)
addGlobalHooks(myCustomHook);
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
// Client-level hooks
val client = Client(ClientOptions(
    hooks = listOf(ValidationHook(validator), SamplingHook(lookup)),
))

// API-level (applies to all clients)
addGlobalHooks(myCustomHook)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
// Client-level hooks
let client = Client(
    providers: [amplitude],
    hooks: [ValidationHook(lookup: schemaLookup), SamplingHook(lookup: samplingLookup)]
)

// API-level (applies to all clients)
addGlobalHooks(myCustomHook)
```

</TabItem>
<TabItem value="python" label="Python">

```python
import event_spec
from event_spec import Client, SamplingHook, ValidationHook

# Client-level hooks
client = Client(
    [amplitude],
    hooks=[ValidationHook(schema_lookup), SamplingHook(sampling_lookup)],
)

# API-level (applies to all clients)
event_spec.add_global_hooks(my_custom_hook)
```

</TabItem>
</Tabs>

## Built-in hooks

| Hook | Package | Status |
|------|---------|--------|
| [Sampling](./sampling.md) | `hooks/sampling` | ✅ Available |
| [Validation](./validation.md) | `hooks/validation` | ✅ Available |
| [Logging](./logging.md) | `hooks/logging` | ✅ Available |
| [OpenTelemetry](./otel.md) | `hooks/otel` | ✅ Available |

## Custom hooks

See [Custom Hooks](./custom.md) for a full walkthrough of writing and registering your own hook.
