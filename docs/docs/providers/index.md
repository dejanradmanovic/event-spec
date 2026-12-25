---
sidebar_position: 1
---

# Providers

Providers are adapters that deliver analytics events to specific backends. They implement a stable interface so
application code never depends on a vendor SDK directly.

## Capability matrix

| Provider                             | Language   | Track | Identify | Group | Page | Alias | Status    |
|--------------------------------------|------------|:-----:|:--------:|:-----:|:----:|:-----:|-----------|
| [Amplitude](./amplitude.md)          | Go         |   ✅   |    ✅     |   ✅   |  ❌   |   ✅   | Available |
| [Amplitude](./amplitude.md)          | TypeScript |   ✅   |    ✅     |   ✅   |  ❌   |   ✅   | Available |
| [Amplitude](./amplitude.md)          | Kotlin     |   ✅   |    ✅     |   ✅   |  ❌   |   ✅   | Available |
| [Amplitude](./amplitude.md)          | Swift      |   ✅   |    ✅     |   ✅   |  ❌   |   ✅   | Available |
| [Amplitude](./amplitude.md)          | Python     |   ✅   |    ✅     |   ✅   |  ❌   |   ✅   | Available |
| [Generic HTTP](./generic-http.md)    | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Generic HTTP](./generic-http.md)    | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Generic HTTP](./generic-http.md)    | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Generic HTTP](./generic-http.md)    | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Generic HTTP](./generic-http.md)    | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [event-spec server](./event-spec.md) | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [event-spec server](./event-spec.md) | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [event-spec server](./event-spec.md) | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [event-spec server](./event-spec.md) | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [event-spec server](./event-spec.md) | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [PostHog](./posthog.md)              | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [PostHog](./posthog.md)              | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [PostHog](./posthog.md)              | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [PostHog](./posthog.md)              | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [PostHog](./posthog.md)              | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Noop](./noop.md)                    | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Noop](./noop.md)                    | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Noop](./noop.md)                    | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Noop](./noop.md)                    | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Noop](./noop.md)                    | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Mixpanel](./mixpanel.md)            | Go         |   ✅   |    ✅     |   ✅   |  ❌   |   ❌   | Available |
| [Mixpanel](./mixpanel.md)            | TypeScript |   ✅   |    ✅     |   ✅   |  ❌   |   ❌   | Available |
| [Mixpanel](./mixpanel.md)            | Kotlin     |   ✅   |    ✅     |   ✅   |  ❌   |   ❌   | Available |
| [Mixpanel](./mixpanel.md)            | Swift      |   ✅   |    ✅     |   ✅   |  ❌   |   ❌   | Available |
| [Mixpanel](./mixpanel.md)            | Python     |   ✅   |    ✅     |   ✅   |  ❌   |   ❌   | Available |
| [Segment](./segment.md)              | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Segment](./segment.md)              | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Segment](./segment.md)              | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Segment](./segment.md)              | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [Segment](./segment.md)              | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [GA4](./ga4.md)                      | Go         |   ✅   |    ✅     |   ❌   |  ✅   |   ❌   | Available |
| [GA4](./ga4.md)                      | TypeScript |   ✅   |    ✅     |   ❌   |  ✅   |   ❌   | Available |
| [GA4](./ga4.md)                      | Kotlin     |   ✅   |    ✅     |   ❌   |  ✅   |   ❌   | Available |
| [GA4](./ga4.md)                      | Swift      |   ✅   |    ✅     |   ❌   |  ✅   |   ❌   | Available |
| [GA4](./ga4.md)                      | Python     |   ✅   |    ✅     |   ❌   |  ✅   |   ❌   | Available |
| [RudderStack](./rudderstack.md)      | Go         |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [RudderStack](./rudderstack.md)      | TypeScript |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [RudderStack](./rudderstack.md)      | Kotlin     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [RudderStack](./rudderstack.md)      | Swift      |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |
| [RudderStack](./rudderstack.md)      | Python     |   ✅   |    ✅     |   ✅   |  ✅   |   ✅   | Available |

## Provider error semantics

Providers that don't support an operation return `ErrUnsupportedOperation` (in Swift, throw `ProviderError.unsupportedOperation`; in Python, raise `UnsupportedOperationError`) — they never silently no-op. This prevents
data from appearing delivered when it was actually discarded.

## See also

- [Concepts — Providers](../concepts/providers.md) for the full interface documentation
- [Custom Provider](./custom.md) for implementing your own adapter
