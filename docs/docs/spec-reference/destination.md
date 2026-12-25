---
sidebar_position: 3
---

# Destination Reference

Destination definitions declare an analytics provider configuration — the credentials, batching settings, and other parameters for a specific backend.

The file's JSON Schema is `https://event-spec.io/schemas/destination/v1`. See [Editor Support](../editors/index.md) to have your editor complete and check it.

## File location

```
destinations/<destination_name>.yaml
```

## Fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Machine-readable destination name, unique in the workspace. Sources and event specs refer to the destination by it, and the file is named after it. `event-spec validate` reports a duplicate name, and warns when the file name differs. |
| `provider` | string | Yes | Provider: `amplitude` \| `generic-http` \| `posthog` \| `mixpanel` \| `segment` \| `rudderstack` \| `ga4` \| `noop` \| (future providers) |
| `config` | object | No | Provider-specific configuration. Keys depend on `provider`. |

## Amplitude config

```yaml title="destinations/amplitude.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: amplitude
provider: amplitude
config:
  api_key: "${AMPLITUDE_API_KEY}"
  batch_size: 100
  flush_interval: "5s"
  max_queue_size: 10000
  proxy_url: "https://analytics.yourcompany.com/amp"
```

| Config key | Type | Description |
|-----------|------|-------------|
| `api_key` | string | Amplitude API key or `${ENV_VAR}` reference |
| `batch_size` | integer | Max events per batch HTTP request |
| `flush_interval` | duration | How often to flush the event queue, such as `"5s"` or `"500ms"` |
| `max_queue_size` | integer | Max buffered events before overflow policy kicks in |
| `proxy_url` | string | Optional reverse proxy URL. Requests go to the proxy, with Amplitude's path under the proxy's: `https://analytics.yourcompany.com/amp/batch` for the example above |

Keys you leave out keep the provider's defaults. A value of the wrong type, such as `batch_size: lots`, makes the destination invalid: the registry server logs the destination and key, and doesn't send that source's events to it.

## Generic HTTP config

```yaml title="destinations/collector.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: collector
provider: generic-http
config:
  base_url: https://collector.internal/api
  endpoints:
    track: /v1/track/custom
  headers:
    X-Tenant: acme
  auth:
    type: oauth2
    token_url: https://auth.internal/oauth/token
    client_id: analytics
    client_secret: "${COLLECTOR_CLIENT_SECRET}"
```

`endpoints`, `headers` and `auth` are nested maps. The [generic HTTP provider](../providers/generic-http.md#destination-config-yaml) page lists every key. A key that isn't one of those in `endpoints` or `auth` makes the destination invalid, so a misspelled key isn't silently ignored.

## PostHog config

```yaml title="destinations/product-analytics.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: product-analytics
provider: posthog
config:
  api_key: "${POSTHOG_API_KEY}"
  host: https://eu.i.posthog.com
  group_type: company
```

The [PostHog provider](../providers/posthog.md#destination-config-yaml) page lists every key.

## Mixpanel config

```yaml title="destinations/product-analytics.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: product-analytics
provider: mixpanel
config:
  api_key: "${MIXPANEL_TOKEN}"
  host: https://api-eu.mixpanel.com
  group_key: company
```

The [Mixpanel provider](../providers/mixpanel.md#destination-config-yaml) page lists every key, including a service account for importing events.

## Segment config

```yaml title="destinations/segment.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: segment
provider: segment
config:
  api_key: "${SEGMENT_WRITE_KEY}"
  host: https://events.eu1.segmentapis.com
```

The [Segment provider](../providers/segment.md#destination-config-yaml) page lists every key.

## RudderStack config

```yaml title="destinations/rudderstack.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: rudderstack
provider: rudderstack
config:
  api_key: "${RUDDERSTACK_WRITE_KEY}"
  data_plane_url: https://yourcompany.dataplane.rudderstack.com
```

The [RudderStack provider](../providers/rudderstack.md#destination-config-yaml) page lists every key.

## GA4 config

```yaml title="destinations/ga4.yaml"
# yaml-language-server: $schema=https://event-spec.io/schemas/destination/v1
name: ga4
provider: ga4
config:
  api_key: "${GA4_API_SECRET}"
  measurement_id: G-XXXXXXXXXX
```

The [GA4 provider](../providers/ga4.md#destination-config-yaml) page lists every key.

## Environment variable expansion

Any config value of the form `${VAR_NAME}`, including one in a nested map such as `headers` or `auth`, is expanded from the environment at runtime. Never store raw API keys in destination YAML files.
