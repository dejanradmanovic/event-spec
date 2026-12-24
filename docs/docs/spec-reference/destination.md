---
sidebar_position: 3
---

# Destination Reference

Destination definitions declare an analytics provider configuration — the credentials, batching settings, and other parameters for a specific backend.

## File location

```
destinations/<destination_name>.yaml
```

## Fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Machine-readable destination name. Referenced in source `destinations` lists. |
| `provider` | string | Yes | Provider: `amplitude` \| `noop`. |
| `config` | object | No | Provider-specific settings. Keys depend on `provider`. |

Any other top-level key is an error in `event-spec validate`. Keys inside `config` are not checked.

Destination files are read by the [registry server](../server/index.md), whose [relay](../server/relay.md) forwards events to them. The SDKs take their provider settings in code instead; see [Providers](../providers/index.md).

## Amplitude

```yaml title="destinations/amplitude.yaml"
name: amplitude
provider: amplitude
config:
  api_key: "${AMPLITUDE_API_KEY}"
```

| Config key | Type | Description |
|-----------|------|-------------|
| `api_key` | string | Amplitude API key, or a `${VAR}` reference to an environment variable of the server that holds it |

Never store a raw API key in a destination file: write it as `${VAR}`, and set the variable where the server runs. The server fails to send to the destination when the variable is unset.

## Noop

```yaml title="destinations/noop.yaml"
name: noop
provider: noop
```

Accepts every event and sends nothing. A destination with a provider the server doesn't know is treated as `noop`.
