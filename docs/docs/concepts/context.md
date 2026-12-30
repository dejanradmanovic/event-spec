---
sidebar_position: 5
---

# Context Propagation

event-spec uses a **4-level context chain** to propagate identity and metadata through your application without passing arguments everywhere. Each level can override the one below it — higher levels win.

## The four levels

```mermaid
flowchart LR
    G["1 · Global\nSetGlobalContext(...)"]
    T["2 · Transaction\nWithTransaction(txCtx)"]
    C["3 · Client\nNewClient(WithContext(...))"]
    I["4 · Invocation\nTrackOption / WithContextOverride\n(highest priority)"]

    G -->|"overridden by"| T -->|"overridden by"| C -->|"overridden by"| I
```

Non-empty fields override at each level. `Attributes` maps are **merged key-by-key** — a higher-level key wins but doesn't wipe out other keys from lower levels.

## AnalyticsContext fields

```go
type AnalyticsContext struct {
    UserID      string
    AnonymousID string
    Attributes  map[string]any
}
```

## Setting the global context

Set device/locale/app metadata once at startup:

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
analytics.SetGlobalContext(analytics.AnalyticsContext{
    Attributes: map[string]any{
        "locale":     "en-US",
        "user_agent": r.UserAgent(),
        "app": map[string]any{
            "name":    "my-app",
            "version": "2.1.0",
        },
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { setGlobalContext } from '@event-spec/api';

setGlobalContext({
    attributes: {
        locale: navigator.language,
        user_agent: navigator.userAgent,
        app: { name: 'web-app', version: APP_VERSION },
    },
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.setGlobalContext
import io.eventspec.analytics.AnalyticsContext

setGlobalContext(AnalyticsContext(
    attributes = mapOf(
        "locale" to "en-US",
        "app" to mapOf("name" to "my-app", "version" to "2.1.0"),
    ),
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics

setGlobalContext(AnalyticsContext(
    attributes: [
        "locale": Locale.current.identifier,
        "app": ["name": "my-app", "version": "2.1.0"],
    ]
))
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import AnalyticsContext, set_global_context

set_global_context(
    AnalyticsContext(
        attributes={
            "locale": "en-US",
            "app": {"name": "my-app", "version": "2.1.0"},
        }
    )
)
```

</TabItem>
</Tabs>

## HTTP middleware (transaction context)

In server applications, inject user identity per-request using `WithTransaction`:

<Tabs>
<TabItem value="go" label="Go">

```go
func AnalyticsMiddleware(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        txCtx := analytics.TransactionContext{
            UserID:      extractUserID(r),
            AnonymousID: extractSessionID(r),
            Attributes: map[string]any{
                "request_id": r.Header.Get("X-Request-ID"),
                "user_agent": r.UserAgent(),
            },
        }
        ctx := analytics.WithAnalyticsContext(r.Context(), txCtx)
        next.ServeHTTP(w, r.WithContext(ctx))
    })
}
```

Downstream handlers can call `client.Track(ctx, ...)` without knowing the user ID — it's already in `ctx`.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
// Express middleware
app.use((req, res, next) => {
    req.analyticsClient = client.withTransaction({
        userId: req.user?.id,
        anonymousId: req.session.id,
        attributes: { request_id: req.headers['x-request-id'] },
    });
    next();
});

// In a route handler:
await req.analyticsClient.track('checkout_started', { cart_value: 149.99 });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
// Ktor or plain coroutine handler
val reqClient = client.withTransaction(AnalyticsContext(
    userId = extractUserId(call),
    anonymousId = call.sessionId,
    attributes = mapOf("request_id" to call.request.header("X-Request-ID")),
))

// In a route handler:
reqClient.track(Event(name = "Checkout Started", properties = mapOf("cart_value" to 149.99)))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
// Per request in a server app (for example a Vapor route), or per signed-in session in an app
let reqClient = client.withTransaction(AnalyticsContext(
    userId: currentUser.id,
    anonymousId: sessionId,
    attributes: ["request_id": requestId]
))

// Later, anywhere that has reqClient:
try await reqClient.track(Event(name: "Checkout Started", properties: ["cart_value": 149.99]))
```

</TabItem>
<TabItem value="python" label="Python">

```python
from collections.abc import Iterable
from wsgiref.types import StartResponse, WSGIApplication, WSGIEnvironment

import event_spec
from event_spec import AnalyticsContext, Event


# WSGI middleware; the same `with` block works in Django, Flask or FastAPI middleware.
class AnalyticsMiddleware:
    def __init__(self, app: WSGIApplication) -> None:
        self.app = app

    def __call__(self, environ: WSGIEnvironment, start_response: StartResponse) -> Iterable[bytes]:
        tx = AnalyticsContext(
            user_id=extract_user_id(environ),
            attributes={"request_id": environ.get("HTTP_X_REQUEST_ID", "")},
        )
        with event_spec.transaction(tx):
            return self.app(environ, start_response)


# In a request handler, with no client argument or user id to pass along:
client.track(Event("Checkout Started", {"cart_value": 149.99}))
```

`event_spec.transaction` keeps the context in a `contextvars` variable, so it follows the request across threads and asyncio tasks. To bind it to a client object instead, use `client.with_transaction(tx)`, which returns a copy.

</TabItem>
</Tabs>

## Context properties

An event spec's [`context_properties`](../spec-reference/event.md) lists the context properties the event carries. `user_id` and `anonymous_id` name the context's identity fields; any other name is a key of its attributes.

```yaml title="specs/core/session_started/1-0-0.yaml"
context_properties:
  - user_id
  - session_id
```

A listed property does two things:

- **Only listed attributes are attached.** The event's generated call drops every other attribute from the merged context before hooks and providers see it. The user and anonymous IDs are always kept, listed or not. So is the `session_id` that the packages for [browsers and mobile apps](../sdks/devices.md) add.
- **Listed properties are required.** The [validation hook](../hooks/validation.md) reports each one the context doesn't carry. Like any other violation, this follows the event's `hooks.validation.mode`: in `strict` the call fails and the event isn't sent, and in `warn` the event is sent and the violation is reported.

With no `context_properties`, every attribute is attached and none is required.

A call can pass its own list in its track options (`WithContextProperties` in Go, `contextProperties` in TypeScript, Kotlin and Swift, `context_properties` in Python), which replaces the spec's. The registry server's relay applies a track event's list too, whether or not its hooks are enabled. It reports missing properties only while they are.

## Property priority

When an event property and a context attribute share a name, the event spec's [`property_priority`](../spec-reference/event.md) decides which value providers get:

| `property_priority` | The property providers get |
|---------------------|----------------------------|
| `event_wins` (default) | The event's value. |
| `context_wins` | The context's value. |
| `merge` | Two objects merged key by key, recursively, the event's values winning where both set a key. When either value isn't an object, the event's value wins. |

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
property_priority: merge
```

With `merge`, an event property `device: {model: "Pixel 8"}` and a context attribute `device: {model: "unknown", os: "android"}` reach providers as `device: {model: "Pixel 8", os: "android"}`.

The client resolves collisions after the before hooks and before calling the providers, so every provider gets the same properties. Hooks, validation among them, see the event's own properties. The context attribute itself is unchanged.

A call can pass its own priority in its track options (`WithPropertyPriority` in Go, `propertyPriority` in TypeScript, Kotlin and Swift, `property_priority` in Python), which replaces the spec's. The registry server's relay applies a track event's priority too.

## MessageContext

When an event is dispatched, `AnalyticsContext.Attributes` are promoted into a typed `MessageContext` struct. Well-known keys map to specific fields:

| Attribute key | MessageContext field |
|--------------|---------------------|
| `ip_address` or `ip` | `IPAddress` (a string) |
| `user_agent` | `UserAgent` (a string) |
| `locale` | `Locale` (a string) |
| `timezone` | `Timezone` (a string) |
| `library` | `Library` (an object: name, version) |
| `app` | `App` (an object: name, version, build) |
| `device` | `Device` (an object: manufacturer, model, type) |
| `os` | `OS` (an object: name, version) |
| `network` | `Network` (an object) |
| `screen` | `Screen` (an object: width, height, density) |
| unknown keys | `Extra` map |

A well-known key whose value isn't of that type goes to `Extra` under its own name.

## Identify and context separation

`IdentifyMessage` keeps traits and context in separate buckets — they are never mixed:

| Field | What it is | Where it comes from |
|-------|------------|---------------------|
| `traits` | Who the user **is** — email, name, plan, custom properties | The `traits` argument you pass directly |
| `context` | The environment the call was made **from** — device, locale, user agent, IP | `AnalyticsContext.Attributes` from the context chain |

`buildMessageContext` is called internally on every dispatch (`track`, `identify`, `group`, `page`, `alias`) to promote well-known attribute keys (`user_agent`, `locale`, `ip_address`, `app`, `device`, `os`, etc.) into typed `MessageContext` fields. Unknown keys land in `extra` and still flow through to the provider.

### Calling identify

<Tabs>
<TabItem value="go" label="Go">

```go
err := client.Identify(ctx, "user-123", map[string]any{
    "email":      "alice@example.com",
    "name":       "Alice",
    "plan":       "pro",
    "created_at": "2026-01-15T10:00:00Z",
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
await client.identify('user-123', {
    email: 'alice@example.com',
    name: 'Alice',
    plan: 'pro',
    createdAt: '2026-01-15T10:00:00Z',
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
client.identify("user-123", mapOf(
    "email" to "alice@example.com",
    "name" to "Alice",
    "plan" to "pro",
    "created_at" to "2026-01-15T10:00:00Z",
))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
try await client.identify(userId: "user-123", traits: [
    "email": "alice@example.com",
    "name": "Alice",
    "plan": "pro",
    "created_at": "2026-01-15T10:00:00Z",
])
```

</TabItem>
<TabItem value="python" label="Python">

```python
client.identify(
    "user-123",
    {
        "email": "alice@example.com",
        "name": "Alice",
        "plan": "pro",
        "created_at": "2026-01-15T10:00:00Z",
    },
)
```

</TabItem>
</Tabs>

The resulting message sent to every provider separates the two buckets cleanly:

```
IdentifyMessage {
    userId:      "user-123"
    anonymousId: "anon-abc"          // always from the context chain, never passed directly
    traits: {                        // your traits argument (after hooks)
        email:   "alice@example.com"
        plan:    "pro"
    }
    context: {                       // built from AnalyticsContext.Attributes
        locale:    "en-US"
        userAgent: "Mozilla/5.0 ..."
        app:       { name: "web-app", version: "2.1.0" }
    }
}
```

### Identity resolution

The `userId` positional argument is the canonical identity, but the **merged context chain takes precedence**: if a non-empty `UserID` is already present in the context (e.g. injected by `AnalyticsMiddleware` in Go or `withTransaction` in TypeScript), it wins. This means you can call `identify` from inside a middleware-wrapped handler without re-extracting the user ID:

<Tabs>
<TabItem value="go" label="Go">

```go
// AnalyticsMiddleware has already set UserID in ctx — pass "" to let context win
client.Identify(ctx, "", map[string]any{"plan": "enterprise"})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
// withTransaction has already bound userId — pass '' to let context win
const reqClient = client.withTransaction({ userId: req.user.id });
await reqClient.identify('', { plan: 'enterprise' });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
// withTransaction has already bound userId — pass "" to let context win
val reqClient = client.withTransaction(AnalyticsContext(userId = userId))
reqClient.identify("", mapOf("plan" to "enterprise"))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
// withTransaction has already bound userId — pass "" to let context win
let reqClient = client.withTransaction(AnalyticsContext(userId: userId))
try await reqClient.identify(userId: "", traits: ["plan": "enterprise"])
```

</TabItem>
<TabItem value="python" label="Python">

```python
# The middleware's transaction has already bound user_id — pass "" to let context win
client.identify("", {"plan": "enterprise"})
```

</TabItem>
</Tabs>

Traits flow through the full hook chain (Before → providers → After/Error/Finally), so validation, sampling, and custom hooks apply exactly as they do for track events.
