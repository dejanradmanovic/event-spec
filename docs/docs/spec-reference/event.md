---
sidebar_position: 1
---

# Event Spec Reference

Full field reference for event spec YAML files.

## File location

```
specs/<namespace>/<event_name>/<version>.yaml
```

## Top-level fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `$schema` | string | Yes | Schema identifier. Use `"https://event-spec.io/schemas/event/v1"`, the spec format's [JSON Schema](../editors/index.md), which editors load from it. A YAML file without it is not treated as an event spec. |
| `name` | string | Yes | Machine-readable event name in `snake_case`. See [Allowed characters](#allowed-characters). |
| `display_name` | string | No | Human-readable name shown in the catalog and the registry UI. Default: `name`. |
| `version` | string | Yes | SchemaVer string: `MAJOR-MINOR-PATCH` (e.g. `1-0-0`). |
| `status` | string | Yes | Lifecycle status: `draft` \| `active` \| `deprecated` \| `deleted`. |
| `namespace` | string | Yes | Logical grouping. Must match the directory name. |
| `type` | string | Yes | Analytics call type: `track` \| `identify` \| `group` \| `page` \| `alias`. See [What each type generates](#what-each-type-generates). |
| `event_name` | string | Yes | The exact string sent to analytics providers (e.g. `"Product Viewed"`). |
| `description` | string | No | Documentation string shown in the catalog. |
| `changelog` | string | No | What changed in this version. Shown in the catalog. |
| `owner` | string | No | Team or person responsible for the event. Shown in the catalog. |
| `tags` | list[string] | No | Arbitrary tags, shown in the catalog and used for filtering in the registry. |
| `required` | bool | No | The event must be instrumented. `audit --strict` fails when a required event is never tracked. Default: `false`. |
| `properties` | map | No | Property definitions (see below). |
| `hooks` | object | No | Per-event settings for the sampling and validation hooks (see [Hook config](#hook-config)). |
| `context_properties` | list[string] | No | Context properties the event carries, such as `user_id` or `session_id`. Only these context attributes are attached to the event, and each is required: a missing one is a validation violation, following `hooks.validation.mode`. Empty means every attribute, none required. See [Context properties](../concepts/context.md#context-properties). |
| `provider_overrides` | map | No | Names that some providers get instead of the spec's: `<destination or provider>: {event_name, property_map}` (see [Provider overrides](#provider-overrides)). |
| `destinations` | list[string] | No | Destinations the event is sent to, by name; empty means all. Each must be among the `destinations` of a source that sends the event, or, when its sources list none, a destination in the workspace. In an app and in the registry server's relay alike, the event goes to those of these that its source also lists; when its source lists none, to the providers registered under these names. See [Destinations](../concepts/providers.md#destinations). |
| `property_priority` | string | No | Which value providers get when an event property and a context property share a name: `event_wins` (the default) keeps the event's, `context_wins` takes the context's, and `merge` merges two objects key by key, the event's values winning. See [Property priority](../concepts/context.md#property-priority). |

Any other key is an error in `event-spec validate`, so a typo can't silently drop a setting. The same applies inside `properties` and `hooks`.

## Allowed characters

Names become identifiers and file names in generated code, so `validate`, publishing to a registry server and `generate` refuse others:

| Value | Allowed |
|-------|---------|
| `name` | Letters `a`–`z` and `A`–`Z`, digits, `_` and `-`. The first character other than `_` must be a letter. |
| Property names | The same, and spaces. |
| `event_name` and `enum` values | Any text on one line, without control characters. |
| `version` | Three whole numbers with `-` between them, and nothing else. |

The dotted paths of a [`property_map`](#provider-overrides), such as `price.amount`, still reach into an object property, and the fields inside an object and the names a provider gets can be anything.

The names of a `deleted` event aren't checked, since it has no generated code. Other text, such as a `description`, can be anything: it is escaped for each language.

When a provider needs a name that isn't allowed here, such as `$revenue` or `page.url`, give the property an allowed name and rename it in [`provider_overrides`](#provider-overrides).

An event that already has a `name` that isn't allowed needs a new one: publish it under an allowed name with the same `event_name`, so providers get the same event as before, and mark the old one `deleted`.

## What each type generates

`event-spec generate` makes one wrapper per event, and the event's `type` decides which client call it makes:

| `type` | The wrapper calls | It takes | `properties` are sent as |
|--------|-------------------|----------|--------------------------|
| `track` | `track`, with `event_name` as the event name | the properties | event properties |
| `identify` | `identify` | a user ID, then the properties | traits |
| `group` | `group` | a group ID, then the properties | group traits |
| `page` | `page` | a page name, then the properties | page properties |
| `alias` | `alias` | a user ID and the previous ID | (none: `validate` rejects properties on an alias event) |

`event_name` is only sent by `track` events; the other calls have no event name. See [Code generation](../concepts/codegen.md#event-types) for the generated code.

## Property fields

Each key in `properties` is the property name (in `snake_case`; see [Allowed characters](#allowed-characters)). The value is a property definition:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | string | Yes | `string` \| `number` \| `integer` \| `boolean` \| `object` \| `array` |
| `required` | bool | No | Whether the property must be present. Default: `false`. |
| `description` | string | No | Documentation string. |
| `enum` | list | No | Allowed values. Generated as typed enum constants. |
| `pattern` | string | No | Regex pattern (string type only). |
| `minimum` | number | No | Minimum value (number / integer types only). |
| `maximum` | number | No | Maximum value (number / integer types only). |
| `default` | any | No | Default value used in documentation and catalog. Not enforced at runtime. |
| `aliases` | list[string] | No | Alternative property names (for ingestion normalization). |

## Status lifecycle

```mermaid
stateDiagram-v2
    direction LR
    [*] --> draft
    draft --> active
    active --> deprecated
    deprecated --> deleted
    deleted --> [*]
```

| Status | `validate` behavior | Codegen | Audit |
|--------|--------------------|---------|----|
| `draft` | Validated (no warning) | Included | Included |
| `active` | Validated strictly | Included | Included |
| `deprecated` | Validated; a source that pins it gets a note | Included | Included |
| `deleted` | Validated; a source that pins it gets a warning, an error with `--strict` | Excluded | Excluded |

When an event has several versions, `generate` and `audit` use one of them: the version the source pins, or else the highest active version. An event with no active version uses its highest deprecated version, then its highest draft. So a draft of the next version doesn't replace the active one until you make it active. A deleted version is never used: an event pinned to one is left out, with a warning. The [docs catalog](../cli/docs.md) shows the same version, and an event whose versions are all deleted with its deleted status.

## Hook config

Per-event hook overrides — these override the hook's global defaults for this specific event:

```yaml
hooks:
  sampling:
    strategy: user_id_hash    # user_id_hash | random | none
    rate: 0.5                 # 0.0–1.0

  validation:
    mode: strict              # strict | warn
```

| Field | Default | Description |
|-------|---------|-------------|
| `sampling.strategy` | — | `user_id_hash` keeps the same users every time, `random` decides per event, `none` keeps every event. |
| `sampling.rate` | — | Share of events (or users) to keep, from `0.0` to `1.0`. |
| `validation.mode` | `strict` | What the validation hook does with an event that fails its spec: `strict` drops it, `warn` logs the violations and sends it. |

## Provider overrides

Names that some providers get instead of the spec's, keyed by destination name or provider type name. A provider takes the override under its destination name when there is one, else the one under its type name. See [Provider overrides](../concepts/providers.md#provider-overrides).

```yaml
provider_overrides:
  ga4:                        # every GA4 provider
    event_name: view_item
    property_map:
      product_id: item_id
  ga4-eu:                     # the provider registered as ga4-eu
    property_map:
      product_id: item_id
      product_name: item_name
```

| Field | Description |
|-------|-------------|
| `event_name` | The event name the provider gets. Only a `track` event has one to replace. |
| `property_map` | The spec's property name, mapped to the name the provider gets. A property it doesn't list keeps its name. A key with a dot is a path into an object property, such as `shipping_address.city`: that field moves to a property of its own under the new name, and the rest of the object keeps its name. An object a move leaves empty is left out. |

`event-spec validate` reports a `property_map` that names a property the event doesn't declare or renames to an empty name, one that would send two properties under the same name, a path whose first part isn't a declared `object` property, an `event_name` on an event that isn't `track`, and a `property_map` on an `alias` event. It can't check the fields inside an object, which a spec doesn't declare; a path to a field a call doesn't have is skipped.

## SchemaVer bump rules

See [Concepts — Event Contract](../concepts/event-contract.md#versioning-schemaver) for the full breaking-change table.

## Complete example

```yaml
$schema: "https://event-spec.io/schemas/event/v1"
name: checkout_completed
display_name: "Checkout Completed"
version: "2-1-0"
status: active
namespace: ecommerce
type: track
event_name: "Checkout Completed"
description: "Fired when a user completes the checkout flow and the order is confirmed."
tags: [revenue, critical]
owner: "checkout-team"
changelog: "Added the coupon_code property"
required: true

properties:
  order_id:
    type: string
    required: true
    description: "Unique order identifier"
  total:
    type: number
    required: true
    minimum: 0
    description: "Order total in the given currency"
  currency:
    type: string
    required: false
    default: "USD"
    pattern: "^[A-Z]{3}$"
    description: "ISO 4217 currency code"
  items:
    type: array
    required: true
    description: "Line items in the order"
  payment_method:
    type: string
    required: false
    enum: [credit_card, paypal, apple_pay, google_pay, bank_transfer]
  coupon_code:
    type: string
    required: false

hooks:
  validation:
    mode: strict
  sampling:
    strategy: random
    rate: 1.0   # always sample revenue events
```
