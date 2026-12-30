---
sidebar_position: 4
---

# API Reference

Base URL: `http(s)://<server-host>:<port>`

All endpoints except `GET /v1/health` and `POST /v1/admin/keys` (bootstrap only) require:

```http
Authorization: Bearer <api-key>
```

Responses are JSON. Errors follow the shape:

```json
{ "error": "description of what went wrong" }
```

### Spec bodies

Event specs, sources and destinations use the same key names over the API as in their YAML files (`event_name`, `display_name`, `version_pinning`, …); see the [event](../spec-reference/event.md), [source](../spec-reference/source.md) and [destination](../spec-reference/destination.md) references. Responses and webhook payloads use those keys too.

Requests that create or update one of them accept either form:

- **JSON** — the default, with `Content-Type: application/json`
- **YAML** — with `Content-Type: application/yaml`, so a spec file can be sent as it is

A body with a key the spec doesn't define, or with more than one object or YAML document, is rejected with `400` and an error naming the problem. Nothing is stored.

---

## Health

### GET /v1/health

Returns server status and uptime. No authentication required.

**Response `200`**

```json
{ "status": "ok", "uptime": "3h42m10s" }
```

---

## Event specs

### GET /v1/events

List all published event specs. Requires `viewer`.

**Query parameters**

| Parameter | Description |
|-----------|-------------|
| `namespace` | Filter by namespace |
| `status` | Filter by status: `active`, `deprecated`, `deleted` |

**Response `200`** — array of event spec objects.

---

### GET /v1/events/\{namespace\}/\{name\}

Get the latest version of an event spec. Requires `viewer`.

**Response `200`** — event spec object. `404` if not found.

---

### GET /v1/events/\{namespace\}/\{name\}/\{version\}

Get a specific version of an event spec. Requires `viewer`.

Version format: `MAJOR-MINOR-PATCH` (e.g. `1-0-0`).

**Response `200`** — event spec object. `404` if not found.

---

### POST /v1/events

Publish a new event spec version. Requires `publisher`.

**Request body** — an event spec, as JSON or YAML (see [Spec bodies](#spec-bodies)). `status` defaults to `draft` when omitted.

```json
{
  "namespace": "ecommerce",
  "name": "product_viewed",
  "version": "1-0-0",
  "status": "active",
  "type": "track",
  "event_name": "Product Viewed",
  "message_id": "0b5e8f0e-3c1c-4d0c-9a53-6f1f2b7f8a11",
  "properties": {
    "product_id": { "type": "string", "required": true },
    "qty": { "type": "integer" }
  }
}
```

To publish a spec file directly:

```bash
curl -X POST "$SERVER/v1/events" \
  -H "Authorization: Bearer $API_KEY" \
  -H "Content-Type: application/yaml" \
  --data-binary @specs/ecommerce/product_viewed/1-0-0.yaml
```

The spec is checked the same way as `event-spec validate` checks spec files: `namespace`, `name`, `version`, `event_name`, `status` and `type` are required, and the version must be `MAJOR-MINOR-PATCH`.

Every change is a new version, as in the admin UI:

- **A version that is already published** can't be changed. Sending it again exactly as published is accepted and changes nothing, so publishing the same specs again is safe.
- **A new version** must be newer than the event's latest version, by a bump that covers its changes from it: a breaking change needs a major bump, and so does changing the status to `deleted`. Any other change needs at least a minor bump, except changes to descriptions and other metadata, destinations or property priorities, which need a patch bump.

**Response `201`** when the version is published. **`200`** when it was already published exactly as sent; nothing is written and no webhook fires. **`400`** if the body can't be decoded, has an unknown key, or the spec is invalid; the error lists every problem, e.g. `invalid event spec: event_name: required`. **`409`** if the version breaks the rule above; the error names a version to publish instead, e.g. `ecommerce/product_viewed@1-0-0 is already published and can't be changed; publish the change as a new version (suggested: 1-1-0)`.

A published spec takes effect for [relay](#analytics-relay) validation and sampling on the next event.

---

### GET /v1/diff/\{namespace\}/\{name\}/\{from\}/\{to\}

Diff two event spec versions and return a list of changes. Requires `viewer`.

**Response `200`**

```json
[
  { "kind": "MAJOR", "field": "properties", "description": "required property 'price' removed" }
]
```

---

## Analytics relay

All relay endpoints require `viewer` role and return `202 Accepted` on success. The `source` field in every request body identifies which app is sending the event; the server resolves its configured destinations and routes accordingly.

See [Analytics Relay](./relay.md) for setup, routing, and server-side hook details.

### POST /v1/track

Track a named event for a user or anonymous session.

**Request body**

```json
{
  "source": "web-app",
  "event_name": "Product Viewed",
  "properties": { "product_id": "SKU-123" },
  "context": {
    "user_id": "user-456",
    "anonymous_id": "anon-789",
    "attributes": { "app_version": "2.1.0" }
  },
  "timestamp": "2024-01-15T12:00:00Z"
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `event_name` | Yes | The spec's `event_name`, such as `Product Viewed` (not its `name`). A name that matches no spec is sent without validation or sampling, and logged once per source |
| `properties` | No | Event properties |
| `context` | No | User identity and attributes |
| `timestamp` | No | Event time (defaults to server receipt time) |
| `message_id` | No | Your ID of this event, the same when you send it again. See [Sending an event again](./relay.md#sending-an-event-again) |

`timestamp` and `message_id` work the same way on every endpoint below that takes an event.

**Response `202 Accepted`**

---

### POST /v1/identify

Associate a user ID with a set of traits.

**Request body**

```json
{
  "source": "web-app",
  "user_id": "user-456",
  "traits": { "email": "user@example.com", "plan": "pro" },
  "context": { "anonymous_id": "anon-789" }
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `user_id` | No | Authenticated user identifier |
| `traits` | No | User attributes to associate |
| `context` | No | Additional identity context |

**Response `202 Accepted`**

---

### POST /v1/group

Associate a user with a group (account, organisation, etc.).

**Request body**

```json
{
  "source": "web-app",
  "group_id": "acme-corp",
  "traits": { "name": "Acme Corp", "industry": "retail" },
  "context": { "user_id": "user-456" }
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `group_id` | Yes | Group identifier |
| `traits` | No | Group attributes |
| `context` | No | User identity context |

**Response `202 Accepted`**

---

### POST /v1/page

Record a page or screen view.

**Request body**

```json
{
  "source": "web-app",
  "name": "Product Detail",
  "properties": { "url": "/products/SKU-123", "referrer": "/search" },
  "context": { "user_id": "user-456" }
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `name` | Yes | Page or screen name |
| `properties` | No | Page properties |
| `context` | No | User identity context |

**Response `202 Accepted`**

---

### POST /v1/alias

Merge two user identities (e.g. anonymous → authenticated).

**Request body**

```json
{
  "source": "web-app",
  "user_id": "user-456",
  "previous_id": "anon-789"
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `user_id` | Yes | The new (canonical) user ID |
| `previous_id` | Yes | The ID to merge into `user_id` |

**Response `202 Accepted`**

---

### POST /v1/batch

Send a mix of event types in a single request. The top-level `context` provides default identity for all items; per-item `context` overrides it field by field.

**Request body**

```json
{
  "source": "web-app",
  "context": { "user_id": "user-456" },
  "events": [
    {
      "type": "track",
      "event_name": "Checkout Started",
      "properties": { "cart_total": 99.00 }
    },
    {
      "type": "identify",
      "user_id": "user-456",
      "traits": { "ltv": 99.00 }
    }
  ]
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | Yes | Registered source name |
| `context` | No | Default identity applied to all items |
| `events` | Yes | Array of batch items |

**Batch item fields**

| Field | Description |
|-------|-------------|
| `type` | Required. One of: `track`, `identify`, `group`, `page`, `alias` |
| `event_name` | The spec's `event_name` (track only) |
| `properties` | Event or page properties (track, page) |
| `traits` | User or group traits (identify, group) |
| `user_id` | User identifier (identify, alias) |
| `previous_id` | Previous user ID (alias) |
| `group_id` | Group identifier (group) |
| `name` | Page name (page) |
| `context` | Per-item identity override |
| `timestamp` | Per-item event time |
| `message_id` | Your ID of the item, the same when you send it again |

**Response `202 Accepted`**

Every item that can be sent is sent. The response has no body when all of them were. Otherwise it names the ones that were rejected, for example because they don't match their spec, by their place in `events`:

```json
{ "rejected": [{ "index": 1, "error": "event_name is required" }] }
```

The server also logs a warning. Sending a rejected item again gives the same result.

**Response `400 Bad Request`** — the body isn't valid JSON, `source` is missing or unknown, or an item has an unknown `type`. Nothing was sent.

---

### POST /v1/flush

Force delivery of any buffered events for a source. Omit `source` to flush all sources.

**Request body**

```json
{ "source": "web-app" }
```

| Field | Required | Description |
|-------|----------|-------------|
| `source` | No | Source to flush. Omit to flush all. |

**Response `202 Accepted`**

---

## API keys

### POST /v1/admin/keys

Create an API key. No auth required when the server has zero keys (bootstrap); requires `admin` otherwise.

**Request body**

```json
{
  "role": "publisher",
  "name": "web-app-prod",
  "expires_in": "90d"
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `role` | Yes | `viewer`, `publisher`, or `admin` |
| `name` | No | Human-readable label |
| `expires_in` | No | Duration: `24h`, `7d`, `90d`, `1y` |

**Response `201`**

```json
{ "id": 1, "key": "a3f8c2...", "role": "publisher" }
```

The raw key is returned once and never stored.

---

### GET /v1/admin/keys

List all API keys. Requires `admin`. Raw key values are never returned.

```json
[
  {
    "id": 3,
    "role": "viewer",
    "name": "grafana",
    "created_by": "bootstrap",
    "created_at": "2026-12-24T04:33:27Z",
    "expires_at": "2027-01-23T04:33:27Z"
  }
]
```

`name` and `expires_at` are left out when the key has none.

---

### DELETE /v1/admin/keys/\{id\}

Revoke an API key immediately. Requires `admin`. Returns `204 No Content`.

---

## Sources (apps)

### GET /v1/sources

List all registered sources, sorted by name. Any key can call it.

**Response `200`** — an array of source definitions:

```json
[
  {
    "name": "web-app",
    "platform": "web",
    "language": "typescript",
    "events": ["ecommerce/**"],
    "destinations": ["amplitude-prod"],
    "output": { "path": "./src/analytics/generated" }
  }
]
```

---

### POST /v1/sources/\{name\}/audit

Keep the audit report of a source's code. [`event-spec audit --upload`](../cli/audit.md#upload-the-report) sends it. Requires `publisher`.

**Request body** — the [JSON report](../cli/audit.md#output-json), and with it:

| Field | Required | Description |
|-------|----------|-------------|
| `commit` | yes | The commit of the code |
| `commit_time` | yes | When it was committed, in RFC 3339 |
| `branch` | yes | The branch |
| `cli_version` | no | The version of the CLI |

**Response `200`** — which report the server has now:

```json
{
  "stored": true,
  "commit": "3f2a9c1e5b7d4f60812a9b3c4d5e6f7081920a1b",
  "branch": "main",
  "uploaded_at": "2026-05-01T12:03:10Z"
}
```

`stored` is `false` if the server had this report already, or has one of a newer commit of the same branch. A source that isn't on the server gets a `404`, and a report over 10 MB a `413`.

---

### GET /v1/sources/\{name\}/audit

The last audit report of a source, with the fields above and `uploaded_at`. `404` if there is none. Requires `viewer`.

---

### GET /v1/admin/sources

List all registered sources. Requires `admin`.

---

### POST /v1/admin/sources

Create a source. Requires `admin`.

**Request body** — a source definition, as JSON or YAML (see [Spec bodies](#spec-bodies)):

```json
{
  "name": "web-app",
  "platform": "web",
  "language": "typescript",
  "events": ["ecommerce/**"],
  "destinations": ["amplitude-prod"]
}
```

**Response `201`** on success.

---

### GET /v1/admin/sources/\{name\}

Get a source by name. Requires `admin`. Returns `404` if not found.

---

### PUT /v1/admin/sources/\{name\}

Update a source. Requires `admin`. Full replacement — supply all fields.

---

### DELETE /v1/admin/sources/\{name\}

Delete a source. Requires `admin`. Returns `204 No Content`.

---

## Destinations

### GET /v1/destinations

List all registered destinations, sorted by name, with their config. Any key can call it.

**Response `200`** — an array of destination definitions:

```json
[
  {
    "name": "amplitude-prod",
    "provider": "amplitude",
    "config": { "api_key": "${AMPLITUDE_API_KEY}" }
  },
  {
    "name": "ga4-web",
    "provider": "ga4",
    "config": { "api_key": "${GA4_API_KEY}", "measurement_id": "G-XXXXXXXXXX" }
  }
]
```

---

### GET /v1/admin/destinations

List all registered destinations. Requires `admin`.

---

### POST /v1/admin/destinations

Create a destination. Requires `admin`.

**Request body** — a destination definition, as JSON or YAML (see [Spec bodies](#spec-bodies)):

```json
{
  "name": "amplitude-prod",
  "provider": "amplitude",
  "config": { "api_key": "amp-key-here" }
}
```

**Response `201`** on success.

**Response `400`** if the config is one the provider can't use, such as a missing required key, a value of the wrong type or two settings that exclude each other; the error names the problem. A `"${VAR}"` value counts as set even if the variable isn't set on the server, since SDKs that get the destination read it in their own environment.

---

### GET /v1/admin/destinations/\{name\}

Get a destination by name. Requires `admin`. Returns `404` if not found.

---

### PUT /v1/admin/destinations/\{name\}

Update a destination. Requires `admin`. Full replacement — supply all fields. The config is checked as for `POST`.

---

### DELETE /v1/admin/destinations/\{name\}

Delete a destination. Requires `admin`. Returns `204 No Content`.

---

## Audit log

### GET /v1/audit

Query the server audit log. Requires `admin`.

**Query parameters**

| Parameter | Description |
|-----------|-------------|
| `since` | RFC3339 start time |
| `until` | RFC3339 end time |
| `entity` | Filter by entity type: `event`, `source`, `destination` |
| `user` | Filter by user/key ID |
| `limit` | Max entries to return (default `50`) |

**Response**, newest first:

```json
[
  {
    "id": 32,
    "action": "create",
    "entity_type": "event",
    "entity_id": 18,
    "user_id": "bootstrap",
    "timestamp": "2026-12-24T04:33:29Z",
    "details": "{\"namespace\":\"users\",\"name\":\"user_identified\",\"version\":\"1-0-0\"}"
  }
]
```

---

## Webhooks

### POST /v1/webhooks

Register a webhook URL. Requires `admin`.

**Request body**

```json
{ "url": "https://hooks.example.com/event-spec" }
```

**Response `201`** on success. The server will `POST` a JSON payload to this URL whenever an event spec is published:

```json
{
  "event": {
    "namespace": "ecommerce",
    "name": "product_viewed",
    "version": "1-0-0",
    "status": "active",
    "type": "track",
    "event_name": "Product Viewed",
    "properties": { "product_id": { "type": "string", "required": true } }
  },
  "published_by": "alice"
}
```

`event` is the published spec, with the keys described in [Spec bodies](#spec-bodies).

---

### GET /v1/webhooks

List registered webhooks. Requires `admin`.

```json
[
  {
    "id": 1,
    "url": "https://hooks.example.com/event-spec",
    "created_by": "bootstrap",
    "created_at": "2026-12-24T04:33:28Z"
  }
]
```

---

### DELETE /v1/webhooks/\{id\}

Remove a webhook. Requires `admin`. Returns `204 No Content`.

---

## Configuration

### GET /v1/admin/config

Get all server configuration settings. Requires `admin`.

```json
[{ "key": "hooks_enabled", "value": "true" }]
```

---

### PUT /v1/admin/config/\{key\}

Set a configuration value. Requires `admin`. Changes take effect immediately without a restart.

**Request body**

```json
{ "value": "false" }
```

See [Configuration](./configuration.md) for supported keys.

---

## Source pull

### GET /v1/sources/\{name\}/pull

Fetch a source's full event spec bundle for local caching (used by `event-spec pull` in server mode). Requires `viewer`.
