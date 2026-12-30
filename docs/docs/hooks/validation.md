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
    "log/slog"

    "github.com/dejanradmanovic/event-spec/hooks/validation"
    "github.com/dejanradmanovic/event-spec/registry/local"
    "github.com/dejanradmanovic/event-spec/spec"
)

reg, err := local.New(local.Config{SpecsDir: "./specs"})
if err != nil {
    panic(err)
}

lookup := func(name string) (*spec.EventDef, bool) {
    def, err := reg.GetEvent(ctx, namespace, name, "")
    if err != nil {
        return nil, false
    }
    return def, true
}

client := analytics.NewClient(
    analytics.WithProviders(amp),
    // The logger receives deprecation warnings and, for warn-mode events, the violations.
    analytics.WithHooks(validation.New(lookup, slog.Default())),
)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

`event-spec generate` writes each event's schema to `catalog.ts`, exported from the generated package, with a `schemaLookup` for the hook:

```typescript
import { Client, ValidationHook } from '@event-spec/api';
import { schemaLookup } from './analytics'; // the generated code

const client = new Client({
    providers: [amp],
    // The logger receives deprecation warnings and, for warn-mode events, the violations.
    hooks: [new ValidationHook(schemaLookup, console)],
});
```

A lookup can also return schemas you write yourself: an `EventSchema` for an event name, or `undefined` to let the event through unchecked. A violation throws `ValidationError`; an event whose schema has status `deleted` throws `DeletedEventError`.

</TabItem>
<TabItem value="kotlin" label="Kotlin">

`event-spec generate` writes each event's schema to `EventCatalog.kt`. Pass its lookup to `SchemaValidationHook`:

```kotlin
import analytics.EventCatalog // the generated code
import io.eventspec.analytics.SchemaValidationHook

val hook = SchemaValidationHook(
    EventCatalog.schemaLookup,
    onDeprecated = { eventName -> log.warn("deprecated event: $eventName") },
    onWarn = { eventName, violations -> log.warn("$eventName: $violations") },
)

val client = Client(ClientOptions(
    providers = listOf(amp),
    hooks = listOf(hook),
))
```

A violation throws `ValidationError`; an event whose schema has status `DELETED` throws `DeletedEventError`. To validate some other way, `ValidationHook` takes a function that returns an error message, or null when the event is valid.

</TabItem>
<TabItem value="swift" label="Swift">

`event-spec generate` writes each event's schema to `EventCatalog.swift`:

```swift
let hook = ValidationHook(
    lookup: EventCatalog.schemaLookup,
    onDeprecated: { eventName in print("deprecated event: \(eventName)") },
    onWarn: { eventName, violations in print("\(eventName): \(violations)") }
)
```

A lookup can also return schemas you write yourself: the `EventSchema` for an event name, or `nil` to let the event through unchecked.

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

`event-spec generate` writes each event's schema to `catalog.py`, exported from the generated package:

```python
from event_spec import Client, ValidationHook
from myapp.analytics import schema_lookup  # the generated code

client = Client([amplitude], hooks=[ValidationHook(schema_lookup)])
```

A lookup can also return schemas you write yourself: the `EventSchema` for an event name, or `None` to let the event through unchecked.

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
| A `context_properties` entry missing from the context | Dropped + error logged |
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

With `warn`, a missing property or a wrong type is logged and the event is sent. A `deleted` event is still dropped.

The mode reaches the hook through the event's schema: the Go hook reads it from the spec, and in the other languages the generated catalog carries it (`mode` on `EventSchema`). Where the violations go depends on the SDK: the TypeScript hook's logger, the Python hook's logger (WARNING level), or the `onWarn` handler of the Kotlin and Swift hooks.

## What gets validated

- Required properties are present and non-null
- Property types match the spec (string, number, integer, boolean, object, array)
- Enum constraints — value must be one of the declared enum values
- Pattern constraints — string matches the regex pattern
- Minimum / maximum constraints — number is within range
- Context properties — every name in the spec's `context_properties` is in the call's context (see [Context properties](../concepts/context.md#context-properties))
