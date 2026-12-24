---
sidebar_position: 2.4
---

# Mixpanel Provider

The Mixpanel provider sends events to [Mixpanel](https://mixpanel.com) through its import API, and profile updates through its user and group profile APIs, in Mixpanel's US, EU or India data residency region. It batches, retries and rate-limits like the other providers.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Installation

<Tabs>
<TabItem value="go" label="Go">

```bash
go get github.com/dejanradmanovic/event-spec@latest
```

The Mixpanel provider is included in the module at `provider/mixpanel`. It uses only the standard library.

</TabItem>
<TabItem value="ts" label="TypeScript">

```bash
npm install @dejanradmanovic/event-spec-provider-mixpanel
```

It needs `@dejanradmanovic/event-spec-api` and sends with `fetch`. Mixpanel's import API is meant to be called from a server, so use it in Node.

</TabItem>
</Tabs>

## Basic setup

The provider needs your project token, which Mixpanel shows in the project settings.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/mixpanel"
)

mp, err := mixpanel.New(mixpanel.Config{
    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${MIXPANEL_TOKEN}",
        SecretType: provider.SecretEnvVar,
    },
    Host: mixpanel.EUHost, // for a project in Mixpanel's EU region
})
```

`New` returns an error if the token can't be read or the configuration is invalid.

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { EU_HOST, MixpanelProvider } from '@dejanradmanovic/event-spec-provider-mixpanel';

const mixpanel = new MixpanelProvider({
  apiKey: process.env.MIXPANEL_TOKEN!,
  host: EU_HOST, // for a project in Mixpanel's EU region
});
```

The constructor throws if the configuration is invalid.

</TabItem>
</Tabs>

Calls are queued and return without waiting for the network. A background worker sends them in batches, in the order they were made.

## Full configuration

Every option below is optional except the token. The values shown are the defaults unless noted.

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "time"

    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/provider/mixpanel"
)

mp, err := mixpanel.New(mixpanel.Config{
    // Mixpanel API host: mixpanel.USHost, mixpanel.EUHost or mixpanel.INHost
    Host: mixpanel.USHost,

    // The group key that group calls identify
    GroupKey: "company",

    // A service account for importing events (default: the project token)
    ServiceAccount: &mixpanel.ServiceAccount{
        Username:  "importer.123456.mp-service-account",
        Secret:    "${MIXPANEL_SERVICE_ACCOUNT_SECRET}", // read like APIKey
        ProjectID: "123456",
    },

    ProviderConfig: provider.ProviderConfig{
        APIKey:     "${MIXPANEL_TOKEN}",
        SecretType: provider.SecretEnvVar,

        // Proxy through your domain to bypass ad-blockers (default: direct)
        ProxyURL:  "https://analytics.yourcompany.com/mixpanel",
        ProxyMode: provider.ProxyReverseProxy,

        // Batching
        BatchSize:      100,
        FlushInterval:  10 * time.Second,
        MaxQueueSize:   10_000,
        OverflowPolicy: provider.OverflowDropOldest,

        // Retry
        RetryConfig: provider.RetryConfig{
            MaxRetries:     3,
            InitialBackoff: 100 * time.Millisecond,
            MaxBackoff:     30 * time.Second,
        },

        // Rate limiting
        RateLimitConfig: provider.RateLimitConfig{
            RequestsPerSecond: 30,
        },

        Timeout: 30 * time.Second,
    },
})
```

</TabItem>
<TabItem value="ts" label="TypeScript">

```typescript
import { MixpanelProvider, US_HOST } from '@dejanradmanovic/event-spec-provider-mixpanel';

const mixpanel = new MixpanelProvider({
  apiKey: process.env.MIXPANEL_TOKEN!,

  // Mixpanel API host: US_HOST, EU_HOST or IN_HOST
  host: US_HOST,

  // The group key that group calls identify
  groupKey: 'company',

  // A service account for importing events (default: the project token)
  serviceAccount: {
    username: 'importer.123456.mp-service-account',
    secret: process.env.MIXPANEL_SERVICE_ACCOUNT_SECRET!,
    projectId: '123456',
  },

  // Proxy through your domain to bypass ad-blockers (default: direct)
  proxyUrl: 'https://analytics.yourcompany.com/mixpanel',
  proxyMode: 'reverse_proxy',

  // Batching
  batchSize: 100,
  flushIntervalMs: 10_000,
  maxQueueSize: 10_000,
  overflowPolicy: 'drop_oldest',

  // Retry
  retryConfig: { maxRetries: 3, initialBackoffMs: 100, maxBackoffMs: 30_000 },

  // Rate limiting
  rateLimitConfig: { requestsPerSecond: 30 },

  timeoutMs: 30_000,
});
```

</TabItem>
</Tabs>

## Hosts and authentication

The host is the API host for your project's data residency region. Mixpanel serves a project only from its own region's host, and answers `403` from any other.

| Project region | Host |
|----------------|------|
| US (default) | `https://api.mixpanel.com` |
| EU | `https://api-eu.mixpanel.com` |
| India | `https://api-in.mixpanel.com` |

A path in the host is kept, so a reverse proxy that serves Mixpanel under a path, such as `https://example.com/mixpanel`, works as a host too.

Events are sent to `/import`, authenticated with the project token. To authenticate them with a [service account](https://docs.mixpanel.com/docs/orgs-and-projects/service-accounts) instead, set its username, its secret and the project's ID. Profile updates go to `/engage` and `/groups`, which take only the project token, in the request body.

## How calls map to Mixpanel

| Call | Sent to | What it does |
|------|---------|--------------|
| `track` | `/import` | An event with the event's name and properties |
| `identify` | `/engage` | Sets the traits on the user's profile, by user ID |
| `group` | `/groups` and `/engage` | Sets the traits on the group's profile, for the configured group key. With a user ID, also adds the group ID to the user's profile under the group key, which makes the user a member of the group |
| `page` | — | Not supported: Mixpanel has no page concept. Send the page view as a `track` call |
| `alias` | — | Not supported. Mixpanel links an anonymous user to an identified one through the IDs that every event carries |

Every event carries:

| Property | Value |
|----------|-------|
| `distinct_id` | The user ID, else the anonymous ID |
| `$user_id` | The user ID, when the call has one |
| `$device_id` | The anonymous ID, when the call has one |
| `time` | The call's timestamp, in milliseconds |
| `$insert_id` | The call's message ID, which Mixpanel deduplicates by |

With Mixpanel's simplified ID merge, `$device_id` and `$user_id` together link the events a user sent before they were identified to the identified user, so no `alias` or `identify` call is needed for it.

Mixpanel accepts an `$insert_id` of at most 36 letters, digits and dashes. A message ID that is longer, holds another character or is one of the values Mixpanel rejects, such as `null`, becomes a UUID derived from it, the same one every time, so a retried event keeps its `$insert_id`.

A call Mixpanel would reject for lack of an ID fails at once instead: `identify` without a user ID, and `group` without a group ID.

The call's context is added to the event's properties under Mixpanel's default property names:

| Context | Property |
|---------|----------|
| Library name and version | `mp_lib`, `$lib_version` |
| App version and build | `$app_version_string`, `$app_build_number` |
| Device manufacturer, model and name | `$manufacturer`, `$model`, `$device` |
| OS name and version | `$os`, `$os_version` |
| Screen width and height | `$screen_width`, `$screen_height` |
| Network Wi-Fi and carrier | `$wifi`, `$carrier` |
| User agent | `$mp_user_agent` |
| IP address | `ip`, which Mixpanel uses for the event's location |
| Other context attributes | Under their own names |

An event property with the same name as a context property keeps its own value. When the call has no IP address, `ip` is set to `0`, so Mixpanel doesn't place the event at the address of the server that sent it.

## Configuration reference

Each SDK names these settings in its own style; the code examples above show them.

| Setting | Default | Meaning |
|---------|---------|---------|
| Token | required | The project token. Where the SDK supports it, read as the secret type says: inline, from an environment variable or from a file |
| Host | `https://api.mixpanel.com` | See [Hosts and authentication](#hosts-and-authentication) |
| Service account | none | A username, a secret and the project's ID. When set, events are imported with it instead of the token. Where the SDK reads the token as a secret type, it reads the secret the same way |
| Group key | `company` | The Mixpanel group key that `group` calls identify. A group call carries only the group's ID, so its key is set here |
| Batch size | 100 | Most events, or profile updates, in one request. Mixpanel takes at most 2,000, so a larger batch size is lowered to that |
| Flush interval | 10 seconds | How often queued calls are sent |
| Max queue size | 10,000 | Most queued calls before the overflow policy applies |
| Overflow policy | drop oldest | As for [Amplitude](./amplitude.md#overflow-policies) |
| Retries | 3 | How often a failed request is sent again, with exponential backoff |
| Requests per second | 30 | The rate limit. Mixpanel limits imports by volume rather than by request, so this keeps a burst of flushes well within it |
| Burst size | twice the rate | Requests allowed at once before the rate applies |
| Timeout | 30 seconds | How long one request may take |
| Proxy | direct | As for [Amplitude](./amplitude.md#proxy-modes) |

The token and the service account secret never appear in the provider's errors or logs, or when you print its configuration.

### Responses

| Response | What the provider does |
|----------|------------------------|
| 2xx | Success. For profile updates, Mixpanel answers 200 either way and says in the body whether it took them; an update it rejected is reported as a failure, with Mixpanel's reason |
| 429, 5xx | Retried with exponential backoff, with the same body |
| 400 from `/import` | A failure, without retry. Mixpanel stores the valid events of the batch; the provider reports how many it rejected, and why |
| 401 | A failure: Mixpanel rejected the token or the service account |
| 403 | A failure: the host isn't the project's region, or the service account can't reach the project |
| 413 | A failure: the request is too large. Lower the batch size |
| 3xx | A failure. Redirects are not followed, so the credentials never go to another address |
| Anything else | A failure, without retry |

## Destination config (YAML)

On the registry server, declare the destination in YAML. Any string can be a `${VAR}` reference to the server's environment.

```yaml title="destinations/product-analytics.yaml"
name: product-analytics
provider: mixpanel
config:
  api_key: "${MIXPANEL_TOKEN}"
  host: https://api-eu.mixpanel.com
  group_key: company
```

| Config key | Type | Description |
|------------|------|-------------|
| `api_key` | string | Required. The project token |
| `host` | string | The API host |
| `group_key` | string | The group key for `group` calls |
| `service_account` | map | `username`, `secret` and `project_id`, to import events with a service account |
| `batch_size`, `flush_interval`, `max_queue_size` | | As for [Amplitude](../spec-reference/destination.md#amplitude-config) |
| `requests_per_second`, `burst_size` | integer | The rate limit |
| `proxy_url` | string | A reverse proxy that requests go through |

```yaml title="destinations/product-analytics.yaml"
name: product-analytics
provider: mixpanel
config:
  api_key: "${MIXPANEL_TOKEN}"
  service_account:
    username: importer.123456.mp-service-account
    secret: "${MIXPANEL_SERVICE_ACCOUNT_SECRET}"
    project_id: 123456
```

## Supported operations

`track`, `identify` and `group` are supported. `page` and `alias` return the unsupported-operation error. See the [capability matrix](./index.md).
