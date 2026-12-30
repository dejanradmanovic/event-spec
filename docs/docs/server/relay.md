---
sidebar_position: 2
---

# Analytics Relay

The relay is the server's most powerful feature. Applications send raw events over HTTP; the server validates them against the registered event spec, applies per-event sampling rules, and forwards to all configured providers. **No provider SDKs, no provider API keys, and no provider knowledge are needed in the application.**

```mermaid
flowchart LR
    app["Your App\n(any HTTP client)"]

    subgraph srv["Registry Server"]
        validate["Validate schema"]
        sample["Apply sampling"]
        route["Route to destinations"]
        validate --> sample --> route
    end

    app -->|"POST /v1/track · Bearer api-key"| validate
    route --> amp["Amplitude"]
    route --> seg["Segment"]
```

Changing providers or credentials requires no application redeployment — update a destination config on the server and all apps pick it up immediately.

## Setup

**1. Register a source (app)**

Create a source definition declaring which destinations receive its events:

```yaml title="apps/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
platform: web
language: typescript
events:
  - ecommerce/**
destinations:
  - amplitude-prod
  - segment-prod
```

```bash
event-spec admin apps create apps/web-app.yaml
```

**2. Register destinations**

Configure provider credentials on the server — never in the application:

```yaml title="destinations/amplitude-prod.yaml"
$schema: "https://event-spec.io/schemas/destination/v1"
name: amplitude-prod
provider: amplitude
config:
  api_key: "${AMPLITUDE_API_KEY}"
```

```bash
event-spec admin destinations create destinations/amplitude-prod.yaml
```

**3. Create an API key for the app**

```bash
event-spec admin keys create --role publisher --name "web-app-prod"
```

The key value is printed once — store it in the app's environment.

**4. Send events**

The app needs only an HTTP client and the API key:

```http
POST https://relay.example.com/v1/track
Authorization: Bearer <api-key>
Content-Type: application/json

{
  "source": "web-app",
  "event_name": "Product Viewed",
  "properties": { "product_id": "SKU-123", "price": 49.99 },
  "context": { "user_id": "user-456" }
}
```

`event_name` is the spec's `event_name` (`Product Viewed`), not its `name` (`product_viewed`): it is the name the event is sent under, and the one the relay looks specs up by.

See [API Reference — Analytics relay](./api-reference.md#analytics-relay) for full endpoint and request schema documentation.

## Context object

The `context` field is common to all relay endpoints:

| Field | Type | Description |
|-------|------|-------------|
| `user_id` | string | Authenticated user identifier |
| `anonymous_id` | string | Pre-authentication device/session identifier |
| `attributes` | object | Freeform key-value context (app version, locale, etc.) |

### Automatic enrichment

The server fills in missing context attributes from the HTTP request when the client omits them:

| Attribute | Source |
|-----------|--------|
| `user_agent` | `User-Agent` header |
| `ip_address` | `X-Forwarded-For`, then `RemoteAddr` |

Client-supplied values always win over server-extracted values. Thin clients (browser, mobile) can omit these attributes and the server captures them automatically.

## Server-side hooks

Two hooks run on every inbound event before it reaches providers:

**Validation** — finds the spec whose `event_name` matches the request's, and checks the properties against it. Events with missing required fields, wrong types, or `status: deleted` are rejected with `400 Bad Request`. In a [batch](./api-reference.md#post-v1batch), which is how the SDKs send, only the event itself is rejected: the answer names it, and the server logs a warning.

**Sampling** — applies the spec's `hooks.sampling` policy. Sampled-out events are [dropped](../hooks/custom.md#dropping-an-event): they return `202 Accepted` and are discarded without reaching providers.

An event whose name matches no spec's `event_name` passes through both hooks unchecked and is sent. The server logs a warning the first time each source sends such a name, so a misspelled name, or a spec's `name` sent instead of its `event_name`, shows in the server log.

Both hooks are toggled by the [`hooks_enabled`](./configuration.md#hooks_enabled) config flag.

## Source → destination routing

Each source lists its destination names. When an event arrives:

1. The server looks up the source by the `source` field in the request body.
2. It retrieves the source's `destinations` list from the database.
3. It builds (or retrieves from cache) an analytics client with one provider per destination.
4. The event is dispatched to all providers.

Changing or deleting a source or a destination takes effect on the next event: the server drops the cached clients built from it. Events it accepted before the change are still sent where they were going. With several servers on one database, only the one that made the change notices it, so restart the others.

## When an event happened

A request's `timestamp` says when the event happened, and destinations get that time. Every SDK's event-spec server provider sends it, so an event that waited on a device keeps its own time. Without a `timestamp`, the event has the time the server received it.

## Sending an event again

When the answer to a request gets lost, an SDK sends the event again, though the server may have it already. Every SDK's event-spec server provider sends a `message_id` with each event, which stays the same on a retry. The server passes it on to every destination, and those that know message IDs, such as Amplitude, Mixpanel, PostHog and Segment, count the event once. The server itself doesn't compare IDs, so a destination that doesn't either gets the event twice. Without a `message_id`, the server makes up a new one for each request.

Most repeats come within seconds. An app that [stores events while it's offline](../sdks/devices.md#events-that-cant-be-sent) can repeat one up to 7 days later, which not every destination still notices.

If you call the API yourself, use a random UUID for each event.

## Restarting the server

Destinations send events in batches, so the server holds accepted events in memory for a moment. On `SIGINT` and `SIGTERM` it stops taking requests and sends what it still holds, for up to 30 seconds in all. Events it holds when it is killed or crashes are lost.
