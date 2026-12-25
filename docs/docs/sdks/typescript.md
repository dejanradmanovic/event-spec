---
sidebar_position: 2
---

# TypeScript SDK

The TypeScript SDK provides the analytics runtime for web, Node.js, and React Native applications.

## Packages

| Package | npm scope | Purpose |
|---------|-----------|---------|
| `@dejanradmanovic/event-spec-api` | Core runtime | Client, Provider interface, Hook system, context, [`NoopProvider`](../providers/noop.md) |
| `@dejanradmanovic/event-spec-provider-amplitude` | Amplitude provider | Amplitude HTTP API adapter |
| `@dejanradmanovic/event-spec-provider-generic-http` | Generic HTTP provider | JSON to endpoints you configure, with OAuth 2.0 tokens |
| `@dejanradmanovic/event-spec-provider-posthog` | PostHog provider | PostHog's capture API, on PostHog Cloud or self-hosted |
| `@dejanradmanovic/event-spec-provider-mixpanel` | [Mixpanel provider](../providers/mixpanel.md) | Mixpanel's track, import and profile APIs, in browsers and Node |
| `@dejanradmanovic/event-spec-provider-segment` | [Segment provider](../providers/segment.md) | Segment's HTTP Tracking API, in browsers and Node |
| `@dejanradmanovic/event-spec-provider-rudderstack` | [RudderStack provider](../providers/rudderstack.md) | A RudderStack data plane's HTTP API, Cloud or self-hosted |
| `@dejanradmanovic/event-spec-provider-ga4` | [Google Analytics 4 provider](../providers/ga4.md) | GA4's Measurement Protocol, for web and app data streams |
| `@dejanradmanovic/event-spec-hooks-logging` | [Logging hook](../hooks/logging.md) | Structured log lines for every call and provider outcome |
| `@dejanradmanovic/event-spec-hooks-otel` | [OpenTelemetry hook](../hooks/otel.md) | Spans for every call and provider, and trace context on provider requests |

## Installation

Add a `.npmrc` pointing the `@dejanradmanovic` scope to GitHub Packages:

```ini title=".npmrc"
@dejanradmanovic:registry=https://npm.pkg.github.com
```

Then install:

```bash
npm install @dejanradmanovic/event-spec-api @dejanradmanovic/event-spec-provider-amplitude
```

## Setup

```typescript
import { Client } from '@dejanradmanovic/event-spec-api';
import { AmplitudeProvider } from '@dejanradmanovic/event-spec-provider-amplitude';

const amp = new AmplitudeProvider({
    apiKey: process.env.AMPLITUDE_API_KEY!,
});

const client = new Client({
    providers: [amp],
});
```

## Tracking events

```typescript
await client.track('Product Viewed', {
    product_id: 'SKU-123',
    category: 'electronics',
});
```

## Identify

```typescript
await client.identify('user-123', {
    email: 'alice@example.com',
    plan: 'pro',
});
```

## Group

```typescript
await client.group('user-123', 'org-456', {
    name: 'Acme Corp',
    plan: 'enterprise',
});
```

## Using generated wrappers

```typescript
import { productViewed, ProductViewedCategory } from './analytics/generated';
import { client } from './analytics/client';

await productViewed(client, {
    category: ProductViewedCategory.Electronics,
    productId: 'SKU-123',
});
```

## Context propagation

```typescript
import { setGlobalContext } from '@dejanradmanovic/event-spec-api';

// Set at startup
setGlobalContext({
    attributes: {
        locale: navigator.language,
        app: { name: 'web-app', version: APP_VERSION },
    },
});

// Per-request (server-side)
const reqClient = client.withTransaction({
    userId: req.user.id,
    anonymousId: req.session.id,
});
```

## Multiple providers

```typescript
const client = new Client({
    providers: [amplitudeProvider, posthogProvider],
});
// Both receive every event.
```

## Hooks

```typescript
import { Client, SamplingHook, ValidationHook } from '@dejanradmanovic/event-spec-api';
import { samplingLookup, schemaLookup } from './analytics/generated';

const client = new Client({
    providers: [amp],
    hooks: [
        new ValidationHook(schemaLookup, console),
        new SamplingHook(samplingLookup),
    ],
});
```

The lookups come from the [event catalog](../concepts/codegen.md#event-catalog) that `event-spec generate` writes, so each hook applies the spec's `hooks.sampling` and `hooks.validation` settings.

## Event queue

The TypeScript client batches events and flushes them:
- **Automatically** every `flushInterval` (default: 10 seconds)
- **Manually** via `await client.flush()`
- **On shutdown** via `await client.shutdown()`

Always call `shutdown()` in serverless environments (Vercel edge functions, Cloudflare Workers) to flush before the process exits:

```typescript
process.on('SIGTERM', async () => {
    await client.shutdown();
    process.exit(0);
});
```

## TypeScript types

All provider and hook interfaces are fully typed. Import types directly:

```typescript
import type {
    Provider,
    Hook,
    HookContext,
    EventEnvelope,
    TrackMessage,
    IdentifyMessage,
    AnalyticsContext,
} from '@dejanradmanovic/event-spec-api';
```
