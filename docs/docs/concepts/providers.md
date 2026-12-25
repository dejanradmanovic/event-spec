---
sidebar_position: 3
---

# Providers

A **provider** is an adapter that delivers analytics events to a specific backend (Amplitude, Mixpanel, PostHog, etc.). Providers implement a stable interface so your application code never depends on a vendor SDK directly.

## The Provider interface

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
type Provider interface {
    Metadata() ProviderMetadata
    Hooks() []hooks.Hook

    Track(ctx context.Context, event TrackMessage) error
    Identify(ctx context.Context, msg IdentifyMessage) error
    Group(ctx context.Context, msg GroupMessage) error
    Page(ctx context.Context, msg PageMessage) error
    Alias(ctx context.Context, msg AliasMessage) error

    Flush(ctx context.Context) error
    Shutdown(ctx context.Context) error
}
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
interface Provider {
  metadata(): ProviderMetadata;
  hooks(): Hook[];

  track(msg: TrackMessage): Promise<void>;
  identify(msg: IdentifyMessage): Promise<void>;
  group(msg: GroupMessage): Promise<void>;
  page(msg: PageMessage): Promise<void>;
  alias(msg: AliasMessage): Promise<void>;

  flush(): Promise<void>;
  shutdown(): Promise<void>;
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
interface Provider {
  fun metadata(): ProviderMetadata
  fun hooks(): List<Hook>

  suspend fun track(msg: TrackMessage)
  suspend fun identify(msg: IdentifyMessage)
  suspend fun group(msg: GroupMessage)
  suspend fun page(msg: PageMessage)
  suspend fun alias(msg: AliasMessage)

  suspend fun flush()
  suspend fun shutdown()
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
public protocol Provider: Sendable {
    var metadata: ProviderMetadata { get }
    var hooks: [any Hook] { get }  // defaults to []

    func track(_ message: TrackMessage) async throws
    func identify(_ message: IdentifyMessage) async throws
    func group(_ message: GroupMessage) async throws
    func page(_ message: PageMessage) async throws
    func alias(_ message: AliasMessage) async throws

    func flush() async throws
    func shutdown() async throws
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
class Provider(Protocol):
    def metadata(self) -> ProviderMetadata: ...
    def hooks(self) -> Sequence[Hook]: ...

    def track(self, msg: TrackMessage) -> None: ...
    def identify(self, msg: IdentifyMessage) -> None: ...
    def group(self, msg: GroupMessage) -> None: ...
    def page(self, msg: PageMessage) -> None: ...
    def alias(self, msg: AliasMessage) -> None: ...

    def flush(self) -> None: ...
    def shutdown(self) -> None: ...
```

It is a `typing.Protocol`: any class with these methods is a provider, without inheriting from anything. Methods should not wait on the network; buffer with `EventQueue` and send from its background thread.

</TabItem>
</Tabs>

Providers that don't support a given operation return `ErrUnsupportedOperation` rather than silently no-op — preventing silent data loss.

## Message types

Every call to the runtime dispatches a typed message struct to the provider:

| Method | Message type | Key fields |
|--------|-------------|-----------|
| `Track` | `TrackMessage` | `EventName`, `Properties`, `UserId`, `AnonymousId`, `Context` |
| `Identify` | `IdentifyMessage` | `UserId`, `AnonymousId`, `Traits`, `Context` |
| `Group` | `GroupMessage` | `UserId`, `GroupId`, `Traits`, `Context` |
| `Page` | `PageMessage` | `UserId`, `Name`, `Properties`, `Context` |
| `Alias` | `AliasMessage` | `UserId`, `PreviousId` |

`MessageContext` carries structured environment metadata: `UserAgent`, `Locale`, `IP`, `App`, `Device`, `OS`, `Screen`, `Campaign`, and an `Extra` map for custom keys.

## Provider capabilities

<Tabs>
<TabItem value="go" label="Go">

```go
type ProviderCapabilities struct {
    Track    bool
    Identify bool
    Group    bool
    Page     bool
    Alias    bool
}
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
interface ProviderCapabilities {
  track: boolean;
  identify: boolean;
  group: boolean;
  page: boolean;
  alias: boolean;
}
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
data class ProviderCapabilities(
    val track: Boolean = true,
    val identify: Boolean = true,
    val group: Boolean = true,
    val page: Boolean = true,
    val alias: Boolean = true,
)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
public struct ProviderCapabilities {
    public var track: Bool
    public var identify: Bool
    public var group: Bool
    public var page: Bool
    public var alias: Bool
}
```

</TabItem>
<TabItem value="python" label="Python">

```python
@dataclass(frozen=True)
class ProviderCapabilities:
    track: bool = False
    identify: bool = False
    group: bool = False
    page: bool = False
    alias: bool = False
```

</TabItem>
</Tabs>

The runtime checks capabilities before dispatch and records `Dropped` outcomes for unsupported operations.

## Multi-provider dispatch

The client sends events to all registered providers simultaneously:

<Tabs>
<TabItem value="go" label="Go">

```go
client := analytics.NewClient(
    analytics.WithProviders(amplitudeProvider, posthogProvider),
)

// Both providers receive the event concurrently.
// Per-provider outcomes accessible via TrackDetailed:
result, err := client.TrackDetailed(ctx, event)
// result.Success  — providers that succeeded
// result.Failed   — providers that failed (permanent)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
const client = new Client({
  providers: [amplitudeProvider, posthogProvider],
});

// Both providers receive the event concurrently via Promise.allSettled.
// Per-provider outcomes accessible via trackDetailed:
const result = await client.trackDetailed(event);
// result.success  — providers that succeeded
// result.failed   — providers that failed (permanent)
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
val client = Client(ClientOptions(
    providers = listOf(amplitudeProvider, posthogProvider),
))

// Both providers receive the event concurrently via coroutines.
// Per-provider outcomes accessible via trackDetailed:
val result = client.trackDetailed(event)
// result.success  — providers that succeeded
// result.failed   — providers that failed (permanent)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
let client = Client(providers: [amplitudeProvider, eventSpecProvider])

// Both providers receive the event concurrently, in a task group.
// Per-provider outcomes accessible via trackDetailed:
let result = try await client.trackDetailed(event)
// result.success  — providers that succeeded
// result.failed   — providers that failed (permanent)
```

</TabItem>
<TabItem value="python" label="Python">

```python
client = Client([amplitude_provider, event_spec_provider])

# Providers receive the event one after another, in registration order.
# Per-provider outcomes accessible via track_detailed:
result = client.track_detailed(event)
# result.success  — providers that accepted the event
# result.failed   — providers that failed (permanent)
```

</TabItem>
</Tabs>

## Destinations

An event spec's [`destinations`](../spec-reference/event.md) list names where the event goes. Its generated call sends it only to the providers registered under those names; with no list, it goes to every provider.

When the code is generated for a source that lists [`destinations`](../spec-reference/source.md), each call goes to the destinations that both the event and the source list, and an event that lists none goes to all of the source's. The relay applies the same rule, so an event reaches the same destinations from an app and through the relay. Generation fails on an event none of whose destinations its source lists, since it could reach no provider.

A provider's destination name is its type name (`amplitude`, `event-spec`) unless you register it under a name of your own, which tells two providers of the same type apart:

<Tabs>
<TabItem value="go" label="Go">

```go
client := analytics.NewClient(
    analytics.WithProviders(posthogProvider), // matched as "posthog"
    analytics.WithNamedProvider("amplitude-eu", amplitudeEU),
    analytics.WithNamedProvider("amplitude-us", amplitudeUS),
)
client.AddNamedProvider("warehouse", eventSpecProvider)

// Override the spec's list for one call; with no names, every provider.
es.ProductViewed(ctx, props, analytics.WithDestinations("amplitude-us"))
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
const client = new Client({
  providers: [posthogProvider], // matched as 'posthog'
  namedProviders: { 'amplitude-eu': amplitudeEU, 'amplitude-us': amplitudeUS },
});
client.addNamedProvider('warehouse', eventSpecProvider);

// Override the spec's list for one call; an empty list means every provider.
await productViewed(client, props, { destinations: ['amplitude-us'] });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
val client = Client(ClientOptions(
    providers = listOf(posthogProvider), // matched as "posthog"
    namedProviders = mapOf("amplitude-eu" to amplitudeEU, "amplitude-us" to amplitudeUS),
))

// Override the spec's list for one call; an empty list means every provider.
es.productViewed(props, TrackOptions(destinations = listOf("amplitude-us")))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
let client = Client(
    providers: [posthogProvider], // matched as "posthog"
    namedProviders: ["amplitude-eu": amplitudeEU, "amplitude-us": amplitudeUS]
)
client.addNamedProvider("warehouse", eventSpecProvider)

// Override the spec's list for one call; an empty list means every provider.
try await es.productViewed(props, options: TrackOptions(destinations: ["amplitude-us"]))
```

</TabItem>
<TabItem value="python" label="Python">

```python
client = Client(
    [posthog_provider],  # matched as "posthog"
    named_providers={"amplitude-eu": amplitude_eu, "amplitude-us": amplitude_us},
)
client.add_named_provider("warehouse", event_spec_provider)

# Override the spec's list for one call; an empty list means every provider.
es.product_viewed(props, TrackOptions(destinations=["amplitude-us"]))
```

</TabItem>
</Tabs>

### Provider overrides

Some providers expect their own names for an event or its properties: GA4's recommended ecommerce events, for example, are `view_item` with `item_id` and `item_name`. An event spec's [`provider_overrides`](../spec-reference/event.md#provider-overrides) renames them for those providers only, so the rest get the spec's names:

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
event_name: Product Viewed
provider_overrides:
  ga4:
    event_name: view_item
    property_map:
      product_id: item_id
      product_name: item_name
```

Each key is a destination name or a provider type name. A provider takes the override under its destination name when there is one, and otherwise the one under its type name, so `ga4` covers every GA4 provider and `ga4-eu` can give one of them its own. A provider that matches no key gets the event as the spec declares it.

- `event_name` replaces the event name of a `track` event.
- `property_map` renames properties, or the traits of an `identify` or `group` event, from the spec's name to the provider's. A property it doesn't list keeps its name. A key with a dot, such as `shipping_address.city`, moves a field out of an object property into a property of its own, for a provider that can't take objects.

The client applies the override when it calls each provider, after the before hooks and the [property priority](context.md#property-priority), so hooks, validation among them, see the spec's names. A call can pass its own overrides in its track options, which replace the spec's. The registry server's relay applies the same overrides.

### Registering a source's destinations

When you generate code for a source that lists [`destinations`](../spec-reference/source.md), the generated code declares each destination's name and a `Destinations` type with one provider per destination. Registering through it puts each provider under its destination's name, the same name the relay uses. A misnamed destination is a compile error; so is a missing one, except in Go, where `ClientOptions` returns an error naming it.

For a source with destinations `amplitude` and `warehouse`:

<Tabs>
<TabItem value="go" label="Go">

```go
opts, err := events.Destinations{
    Amplitude: amplitudeProvider,
    Warehouse: warehouseProvider,
}.ClientOptions()
if err != nil {
    return err // no provider for destination ...
}
client := analytics.NewClient(opts...)
es := events.New(client)
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { destinationProviders, EventSpec } from './analytics/generated';

const client = new Client({
  namedProviders: destinationProviders({ amplitude: amplitudeProvider, warehouse: warehouseProvider }),
});
const es = new EventSpec(client);
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
val client = Client(ClientOptions(
    namedProviders = Destinations(amplitude = amplitudeProvider, warehouse = warehouseProvider)
        .namedProviders(),
))
val es = EventSpec(client)
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
let client = Client(
    namedProviders: Destinations(amplitude: amplitudeProvider, warehouse: warehouseProvider)
        .namedProviders
)
let es = EventSpec(client: client)
```

</TabItem>
<TabItem value="python" label="Python">

```python
from shop.analytics.generated import Destinations, EventSpec

client = Client(
    named_providers=Destinations(
        amplitude=amplitude_provider, warehouse=warehouse_provider
    ).named_providers()
)
es = EventSpec(client)
```

</TabItem>
</Tabs>

The names are declared too, as `events.DestinationAmplitude` in Go, `Destination.Amplitude` in TypeScript, `Destination.AMPLITUDE` in Kotlin and Python, and `Destination.amplitude` in Swift. Each field is named after its destination in the language's style: `amplitude-eu` becomes `AmplitudeEu` in Go, `amplitudeEu` in TypeScript, Kotlin and Swift, and `amplitude_eu` in Python. Code generated without a source, or for a source with no destinations, declares neither.

A name in the list that no provider is registered under is skipped, and an event none of whose destinations is registered isn't sent to any provider. The first time a client meets such a name, it logs one warning naming the event and the destination; later calls with the same name don't warn again. Where the warning goes:

| SDK | Default | To change it |
|-----|---------|--------------|
| Go | `slog.Default()` | `analytics.WithLogger(logger)` |
| TypeScript | `console` | `logger` in `ClientOptions` |
| Kotlin | `java.util.logging`, logger `io.eventspec.analytics` | `onWarning` in `ClientOptions` |
| Swift | standard error | `onWarning:` in `Client(...)` |
| Python | the `event_spec` logger | the standard `logging` configuration |

The relay doesn't log this warning: there, an event that lists a destination its source doesn't have is not sent there by design. The before hooks, such as validation and sampling, run first and see every event; the list then picks the providers.

The registry server's relay registers each of a source's destinations under its destination name. A track event that lists `destinations` goes only to those of the source's destinations, as in the generated code, whether or not the server's hooks are enabled. Identify, group, page and alias calls sent to the relay name no event spec, so they go to all of the source's destinations.

## Delivery states

| State | Meaning |
|-------|---------|
| `Delivered` | Provider confirmed receipt |
| `Failed` | Permanently rejected after max retries |
| `Dropped` | Discarded by sampling, queue overflow, schema violation, or unsupported operation |

## Built-in providers

| Provider | Language | Status |
|----------|----------|--------|
| [Amplitude](../providers/amplitude.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [Generic HTTP](../providers/generic-http.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [event-spec server](../providers/event-spec.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [Noop](../providers/noop.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [PostHog](../providers/posthog.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [Mixpanel](../providers/mixpanel.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [Segment](../providers/segment.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [RudderStack](../providers/rudderstack.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |
| [GA4](../providers/ga4.md) | Go, TypeScript, Kotlin, Swift, Python | ✅ Available |

## Writing a custom provider

See [Providers — Custom](../providers/custom.md) for a full walkthrough.
