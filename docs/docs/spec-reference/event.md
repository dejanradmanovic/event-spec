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
| `$schema` | string | Yes | Schema identifier. Use `"https://event-spec.io/schemas/event/v1"`. A YAML file without it is not treated as an event spec. |
| `name` | string | Yes | Machine-readable event name in `snake_case`. |
| `namespace` | string | Yes | Logical grouping. Must match the directory name. |
| `version` | string | Yes | SchemaVer string: `MAJOR-MINOR-PATCH` (e.g. `1-0-0`). |
| `status` | string | Yes | Lifecycle status: `draft` \| `active` \| `deprecated` \| `deleted`. |
| `type` | string | Yes | Analytics call type: `track` \| `identify` \| `group` \| `page` \| `alias`. |
| `event_name` | string | Yes | The exact string sent to analytics providers (e.g. `"Product Viewed"`). |
| `display_name` | string | No | Human-readable name shown in the catalog. Defaults to `name`. |
| `description` | string | No | Documentation string shown in the catalog. |
| `changelog` | string | No | What changed in this version. Shown in the catalog. |
| `owner` | string | No | Team or person responsible for the event. Shown in the catalog. |
| `tags` | list[string] | No | Arbitrary tags, shown in the catalog and used for filtering in the registry. |
| `required` | bool | No | The event must be instrumented. `audit --strict` fails when a required event is never tracked. Default: `false`. |
| `properties` | map | No | Property definitions (see below). |
| `hooks` | object | No | Per-event settings for the sampling and validation hooks (see [Hook config](#hook-config)). |
| `context_properties` | list[string] | No | Context properties the event carries, such as `user_id` or `session_id`. `diff` reports changes; generated code does not use it yet. |
| `provider_overrides` | map | No | Per-provider renames: `<provider>: {event_name, property_map}`. `diff` reports changes; generated code does not apply them yet. |
| `destinations` | list[string] | No | Destinations the event is sent to; empty means all. `diff` reports changes; generated code does not use it yet. |
| `property_priority` | string | No | Which value wins when an event property and a context property share a name: `event_wins` \| `context_wins` \| `merge`. `diff` reports changes; generated code does not use it yet. |

Any other key is an error in `event-spec validate`, so a typo can't silently drop a setting. The same applies inside `properties` and `hooks`.

## Property fields

Each key in `properties` is the property name (in `snake_case`). The value is a property definition:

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

`generate` and `audit` use the highest `active` version of each event, unless a source pins another version with `version_pinning`. Keep deprecated and deleted versions in the plan rather than removing their files, since sources can pin them. `validate` reports a source that pins a deprecated version with a note, and one that pins a deleted version with a warning, which fails `--strict`; see [validate](../cli/validate.md#version-pins-and-retired-versions).

## Hook config

Per-event settings for the [sampling](../hooks/sampling.md) and [validation](../hooks/validation.md) hooks:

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

The hooks apply these settings where they read the event's spec: the [registry server's relay](../server/relay.md), and the Go hooks given a spec lookup. The other SDKs' hooks take their policy from their own configuration.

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
  sampling:
    strategy: random
    rate: 1.0   # always keep revenue events
  validation:
    mode: strict
```
