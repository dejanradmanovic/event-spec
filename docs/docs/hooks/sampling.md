---
sidebar_position: 2
---

# Sampling Hook

The sampling hook drops events before they reach any provider, reducing analytics costs while preserving statistical validity.

## Strategies

### `user_id_hash` (recommended)

Deterministically assigns users to the sampled fraction using a consistent hash of the user ID. A user is **always** sampled or **never** sampled — ensuring full user journeys survive in the data set:

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/hooks/sampling"
    "github.com/dejanradmanovic/event-spec/spec"
)

hook := sampling.New(func(eventName string) (*spec.EventDef, bool) {
    return &spec.EventDef{Hooks: &spec.HookConfig{Sampling: &spec.SamplingConfig{
        Strategy: spec.SamplingUserIDHash,
        Rate:     0.1, // 10% of users
    }}}, true
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { SamplingHook } from '@event-spec/api';

// 10% of users
const hook = new SamplingHook((eventName) => ({ strategy: 'user_id_hash', rate: 0.1 }));
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.SamplingHook
import io.eventspec.analytics.SamplingPolicy
import io.eventspec.analytics.SamplingStrategy

val hook = SamplingHook { eventName ->
    SamplingPolicy(strategy = SamplingStrategy.USER_ID_HASH, rate = 0.1)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics

let hook = SamplingHook { eventName in
    SamplingPolicy(strategy: .userIdHash, rate: 0.1)
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import SamplingHook, SamplingPolicy, SamplingStrategy

hook = SamplingHook(lambda event_name: SamplingPolicy(SamplingStrategy.USER_ID_HASH, 0.1))
```

</TabItem>
</Tabs>

A sampled-out event is [dropped](custom.md#dropping-an-event), not failed: no provider gets it, the call returns normally, and its detailed variant reports it as dropped, with the reason `sampling policy`.

### `random`

Randomly samples each event independently. Good for high-cardinality events where per-user consistency is not required:

<Tabs>
<TabItem value="go" label="Go">

```go
hook := sampling.New(func(eventName string) (*spec.EventDef, bool) {
    return &spec.EventDef{Hooks: &spec.HookConfig{Sampling: &spec.SamplingConfig{
        Strategy: spec.SamplingRandom,
        Rate:     0.05, // 5% of events
    }}}, true
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
// 5% of events
const hook = new SamplingHook((eventName) => ({ strategy: 'random', rate: 0.05 }));
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
val hook = SamplingHook { eventName ->
    SamplingPolicy(strategy = SamplingStrategy.RANDOM, rate = 0.05)
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
let hook = SamplingHook { eventName in
    SamplingPolicy(strategy: .random, rate: 0.05)
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
hook = SamplingHook(lambda event_name: SamplingPolicy(SamplingStrategy.RANDOM, 0.05))
```

</TabItem>
</Tabs>

## Per-event config in the spec

You can declare sampling config inside the event YAML so it is enforced automatically by the hook:

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
hooks:
  sampling:
    strategy: user_id_hash
    rate: 0.5
```

The Go hook takes a function that finds an event's spec, for example [in the registry](validation.md). In the other languages, `event-spec generate` writes each event's policy to the generated catalog, so the hook needs only its lookup:

| Language | Hook |
|----------|------|
| TypeScript | `new SamplingHook(samplingLookup)`, from the generated package |
| Kotlin | `SamplingHook(EventCatalog.samplingLookup)` |
| Swift | `SamplingHook(lookup: EventCatalog.samplingLookup)` |
| Python | `SamplingHook(sampling_lookup)`, from the generated package |

The catalog lists track events, which the hooks look up by event name. Identify, group, page and alias calls aren't sampled or validated from it.

## Rate values

| Rate | Meaning |
|------|---------|
| `1.0` | All events pass (no sampling) |
| `0.5` | 50% of users / events |
| `0.1` | 10% |
| `0.0` | All events dropped |

## Outcome

A sampled-out event is [dropped](custom.md#dropping-an-event): no provider gets it, so no `After`, `Error` or `Finally` stage runs for it. The call returns normally and reports it as dropped, and the hooks that ran before sampling see the drop when the call ends.

