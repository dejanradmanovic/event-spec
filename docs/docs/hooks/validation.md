---
sidebar_position: 3
---

# Validation Hook

The validation hook enforces event schema contracts at runtime. When an event is dispatched, the hook fetches its spec from the registry and validates all properties against the JSON Schema — before any provider receives the event.

## Setup

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/hooks/validation"
    "github.com/dejanradmanovic/event-spec/registry/local"
    "github.com/dejanradmanovic/event-spec/spec"
)

reg, _ := local.New(local.Config{SpecsDir: "./specs"})

lookup := func(name string) (*spec.EventDef, bool) {
    def, err := reg.GetEvent(ctx, namespace, name, "")
    if err != nil {
        return nil, false
    }
    return def, true
}

client := analytics.NewClient(
    analytics.WithProviders(amp),
    analytics.WithHooks(validation.New(lookup)),
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { ValidationHook } from '@dejanradmanovic/event-spec-api';

const hook = new ValidationHook({
    lookup: async (name) => {
        const def = await registry.getEvent('ecommerce', name, '');
        return def ?? null;
    },
});

const client = new Client({
    providers: [amp],
    hooks: [hook],
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.ValidationHook

val hook = ValidationHook { eventName, properties ->
    // Return an error message string, or null if valid.
    val schema = schemaRegistry[eventName] ?: return@ValidationHook null
    schema.validate(properties)
}

val client = Client(ClientOptions(
    providers = listOf(amp),
    hooks = listOf(hook),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

The Swift hook validates against schemas you supply: return the `EventSchema` for an event name, or `nil` to let the event through unchecked.

```swift
import EventSpecAnalytics

let schemas: [String: EventSchema] = [
    "Product Viewed": EventSchema(
        eventName: "Product Viewed",
        properties: [
            "product_id": PropertySchema(type: .string, required: true),
            "category": PropertySchema(
                type: .string, required: true, enumValues: ["clothing", "electronics", "other"]),
            "price": PropertySchema(type: .number, minimum: 0),
        ]
    ),
]

let hook = ValidationHook(
    lookup: { eventName in schemas[eventName] },
    onDeprecated: { eventName in print("deprecated event: \(eventName)") }
)

let client = Client(providers: [amplitude], hooks: [hook])
```

A violation throws `ValidationError` from the call, listing every failing field in `violations`. An event whose schema has status `.deleted` throws `DeletedEventError`.

</TabItem>
<TabItem value="python" label="Python">

The Python hook validates against schemas you supply: return the `EventSchema` for an event name, or `None` to let the event through unchecked.

```python
from event_spec import Client, EventSchema, PropertySchema, PropertyType, ValidationHook

schemas = {
    "Product Viewed": EventSchema(
        "Product Viewed",
        {
            "product_id": PropertySchema(PropertyType.STRING, required=True),
            "category": PropertySchema(
                PropertyType.STRING, required=True, enum=("clothing", "electronics", "other")
            ),
            "price": PropertySchema(PropertyType.NUMBER, minimum=0),
        },
    ),
}

hook = ValidationHook(schemas.get)

client = Client([amplitude], hooks=[hook])
```

A violation raises `ValidationError` from the call, listing every failing field in `violations`. An event whose schema has status `EventStatus.DELETED` raises `DeletedEventError`. A deprecated event is logged as a warning on the `event_spec.validation` logger; pass `logger=` to use your own.

</TabItem>
</Tabs>

## Behavior

| Scenario | Outcome |
|----------|---------|
| Event matches spec | Passes through to providers |
| Missing required property | Dropped + error logged |
| Wrong type (e.g. integer for string) | Dropped + error logged |
| Unknown event name (no spec found) | Configurable: pass or drop |
| `status: deprecated` event | Warning logged, event passes |
| `status: deleted` event | Dropped |

### Per-event mode

An event spec can let failing events through with a warning instead of dropping them:

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
hooks:
  validation:
    mode: warn    # strict (default) | warn
```

With `warn`, a missing property or a wrong type is logged and the event is sent. A `deleted` event is still dropped. The [registry server's relay](../server/relay.md) and the Go hook apply the mode, since they read the event's spec; the other SDKs' hooks always use `strict`.

## What gets validated

- Required properties are present and non-null
- Property types match the spec (string, number, integer, boolean, object, array)
- Enum constraints — value must be one of the declared enum values
- Pattern constraints — string matches the regex pattern
- Minimum / maximum constraints — number is within range
