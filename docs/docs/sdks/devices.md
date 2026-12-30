---
sidebar_position: 6
---

# Browsers and mobile apps

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

An app that runs for one person, in a browser or on their phone, needs a few things that a server doesn't:

- **An anonymous ID**, so that someone who isn't signed in is the same person on the next visit.
- **A session ID**, so that the events of one visit belong together.
- **A queue for events that can't be sent**, so that they aren't lost without a network or when the app closes.

Each of these platforms has a package of its own for that. You add it, and nothing is stored until you turn it on.

| Platform | Package | Class |
|----------|---------|-------|
| Browsers | `@event-spec/browser` on npm | `BrowserDevice` |
| Android 8 (API level 26) or later | `io.event-spec:kotlin-android` | `AndroidDevice` |
| iOS, iPadOS, macOS, tvOS, watchOS | the library `EventSpecApple` in the Swift package | `AppleDevice` |

:::warning Not for servers
A server works for many people at once, and they must not share an anonymous ID or a session. Don't use these packages in one, also not in a Kotlin or Swift server such as Ktor or Vapor. There, [take the IDs from the request](../concepts/context.md#http-middleware-transaction-context). The other packages of the SDKs do none of this, and don't depend on these.

`AndroidDevice` can't be made without Android, `AppleDevice` doesn't exist on Linux, and `BrowserDevice` does nothing where there is no page. So code that runs both on a server and in the browser, as in Next.js, can use it.
:::

## Setup

<Tabs>
<TabItem value="browser" label="Browser">

```bash
npm install @event-spec/api @event-spec/provider-event-spec @event-spec/browser
```

```typescript
import { Client } from '@event-spec/api';
import { BrowserDevice } from '@event-spec/browser';
import { EventSpecProvider } from '@event-spec/provider-event-spec';

export const device = new BrowserDevice();

export const client = new Client({
    providers: [
        new EventSpecProvider({
            baseURL: 'https://events.example.com',
            apiKey: 'your-key',
            source: 'web-app',
            eventStore: device.eventStore(),
        }),
    ],
    hooks: [device.hook],
});

// When the visitor agrees, and on each later page while they do.
device.enable();
```

A browser only sends events to another origin if that allows it, with CORS. event-spec Cloud does. A [server](../server/index.md) of your own doesn't, so put it behind the same origin as your site, or behind a proxy that adds the CORS headers.

</TabItem>
<TabItem value="android" label="Android">

```kotlin title="build.gradle.kts"
dependencies {
    implementation("io.event-spec:kotlin-api:@@VERSION@@")
    implementation("io.event-spec:kotlin-provider-event-spec:@@VERSION@@")
    implementation("io.event-spec:kotlin-android:@@VERSION@@")
}
```

```xml title="AndroidManifest.xml"
<uses-permission android:name="android.permission.INTERNET" />
<!-- To send events as soon as the network is back. Without it they are tried again after a while. -->
<uses-permission android:name="android.permission.ACCESS_NETWORK_STATE" />
```

```kotlin
import android.app.Application
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.android.AndroidDevice
import io.eventspec.analytics.eventspec.EventSpecConfig
import io.eventspec.analytics.eventspec.EventSpecProvider

class MyApp : Application() {
    lateinit var device: AndroidDevice
    lateinit var client: Client

    override fun onCreate() {
        super.onCreate()
        device = AndroidDevice(this)
        val provider = EventSpecProvider(EventSpecConfig(
            baseUrl = "https://events.example.com",
            apiKey = "your-key",
            source = "android-app",
            eventStore = device.eventStore(),
        ))
        client = Client(ClientOptions(providers = listOf(provider), hooks = listOf(device.hook)))

        // When the person agrees, and on each later start while they do.
        device.enable()
    }
}
```

</TabItem>
<TabItem value="apple" label="iOS, macOS, tvOS, watchOS">

Add the libraries `EventSpecAnalytics`, `EventSpecServerProvider` and `EventSpecApple` of the [Swift package](./swift.md#installation) to your app.

```swift
import EventSpecAnalytics
import EventSpecApple
import EventSpecServerProvider

// Make them when the app starts, and keep them as long as it runs.
let device = AppleDevice()
let provider = try EventSpecProvider(config: EventSpecConfig(
    baseURL: "https://events.example.com",
    apiKey: "your-key",
    source: "ios-app",
    eventStore: device.eventStore()
))
let client = Client(providers: [provider], hooks: [device.hook])

// When the person agrees, and on each later start while they do.
device.enable()
```

The library has a privacy manifest for its use of `UserDefaults`. What you collect with it, such as an ID, belongs into your app's own privacy details.

</TabItem>
</Tabs>

If you use the [validation hook](../hooks/validation.md), put `device.hook` before it, so that it sees the IDs.

The hook works with every provider. The queue for events that can't be sent works with the [event-spec server provider](../providers/event-spec.md), which is also the one that keeps your vendors' keys out of the app.

## Consent

In the EU, storing an ID on someone's device usually needs their consent, and other places have rules like that too. So nothing is stored or read, and no ID is made, before you call `enable()`.

- **Call `enable()` each time the app or page starts**, if the person has agreed. That they did isn't remembered: your consent tool knows it.
- **Before that, events are sent without an anonymous ID and a session ID**, unless you set them yourself. Events that can't be sent are only kept in memory. If you may not send events without consent either, don't send them.
- **`disable()` deletes everything that is stored** and stops storing. In a browser, that goes for the other open tabs too. Events that still wait are deleted as well. To send them, call `flush()` first.

## What is stored

| What | Browser | Android | Apple platforms |
|------|---------|---------|-----------------|
| The anonymous ID, a random UUID | `localStorage`: `event-spec.anonymous-id` | `SharedPreferences`: `event-spec` | `UserDefaults`: `event-spec.anonymous-id` |
| The session ID, and the time of the last event | `localStorage`: `event-spec.session` | `SharedPreferences`: `event-spec` | `UserDefaults`: `event-spec.session` |
| Events that couldn't be sent, with their properties and context | `localStorage`: `event-spec.queue.…` | the folder `event-spec` in the app's `no_backup` folder | the folder `event-spec` in Application Support, or in Caches on tvOS. Not in backups |

`SharedPreferences` and `UserDefaults` are part of a phone's backup, and so is the anonymous ID.

Storage that is full or blocked, as in some private windows, breaks nothing: IDs and events are then kept in memory, until the page or app closes.

## Anonymous ID

It is made when it's first needed, and is in the context of every event as `anonymous_id`. If your app sets an anonymous ID itself, that one is used. `device.anonymousId` reads it.

Call `reset()` when someone signs out, so that the next person on the same device gets a new anonymous ID and a new session. Remove the signed-in user from the client's context as well:

<Tabs>
<TabItem value="browser" label="Browser">

```typescript
device.reset();
client.setContext({});
```

</TabItem>
<TabItem value="android" label="Android">

```kotlin
device.reset()
client.setContext(AnalyticsContext())
```

</TabItem>
<TabItem value="apple" label="iOS, macOS, tvOS, watchOS">

```swift
device.reset()
client.setContext(AnalyticsContext())
```

</TabItem>
</Tabs>

## Sessions

Every event has the attribute `session_id` in its context. The first event after 30 minutes without one starts a new session. In a browser, all tabs share it.

It is also there if an event spec's [`context_properties`](../concepts/context.md#context-properties) don't list it. If your app sets a `session_id` itself, that one is used.

## Events that can't be sent

An event that finds no network, or a server that is down, is stored and tried again: when the network is back, when the app or page is opened again, together with the next event that gets through, and otherwise after a while. It keeps its `message_id`, and its `timestamp` says when it happened.

At most 1000 events and about 1 MB are stored, for 7 days. When there are too many, the oldest are dropped. An event that the server refuses, for example because of a wrong key, isn't stored.

**When someone leaves**, the events that still wait are sent right away:

- **Browser:** when the page is hidden or closed, in one request that the browser finishes on its own. Browsers allow about 64 KB for it. The rest is stored, and sent on the next visit. This works before `enable()` too, but then the rest is lost.
- **Android and Apple platforms:** when the app goes to the background. The events are stored first, as the system can end the app at any moment.

A page or app that crashes loses the events that it hasn't sent or stored yet, which are those of the last seconds.

**The same event can arrive twice** if the server got it, but its answer got lost. It has the same `message_id` both times. How long that is noticed depends on who gets the event: event-spec Cloud notices it for 10 minutes, and [some destinations](../server/relay.md#sending-an-event-again) for days.

## Options

<Tabs>
<TabItem value="browser" label="Browser">

```typescript
const device = new BrowserDevice({
    sessionTimeoutMs: 30 * 60 * 1000,
    maxStoredEvents: 1000,
    maxStoredAgeMs: 7 * 24 * 60 * 60 * 1000,
});
```

</TabItem>
<TabItem value="android" label="Android">

```kotlin
val device = AndroidDevice(
    context = this,
    sessionTimeoutMs = 30 * 60 * 1000L,
    maxStoredEvents = 1000,
    maxStoredAgeMs = 7 * 24 * 60 * 60 * 1000L,
)
```

</TabItem>
<TabItem value="apple" label="iOS, macOS, tvOS, watchOS">

```swift
let device = AppleDevice(
    sessionTimeout: 30 * 60,  // seconds
    maxStoredEvents: 1000,
    maxStoredAge: 7 * 24 * 60 * 60
)
```

</TabItem>
</Tabs>

If you have more than one event-spec server provider, give each a store of its own: `device.eventStore('eu')`, in Swift `device.eventStore("eu")`.
