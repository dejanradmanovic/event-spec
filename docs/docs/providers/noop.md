---
sidebar_position: 4
---

# Noop Provider

The noop provider accepts every call and discards it. Use it when you want the analytics
calls in your code to run without sending anything to an analytics service, for example in
local development, in tests, or when analytics is turned off.

Every SDK includes it in its core package, so it needs no extra dependency.

## Usage

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```go
import (
    "github.com/dejanradmanovic/event-spec/analytics"
    "github.com/dejanradmanovic/event-spec/provider/noop"
)

client := analytics.NewClient(
    analytics.WithProviders(noop.New()),
)
```

</TabItem>
<TabItem value="typescript" label="TypeScript">

```typescript
import { Client, NoopProvider } from '@dejanradmanovic/event-spec-api';

const client = new Client({ providers: [new NoopProvider()] });
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.NoopProvider

val client = Client(ClientOptions(providers = listOf(NoopProvider())))
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift
import EventSpecAnalytics

let client = Client(providers: [NoopProvider()])
```

</TabItem>
<TabItem value="python" label="Python">

```python
from event_spec import Client, NoopProvider

client = Client([NoopProvider()])
```

</TabItem>
</Tabs>

Hooks still run for every event: validation still rejects an invalid event, and sampling still
drops events. Only delivery is skipped. Calls through the noop provider are reported as
successful, under the provider name `noop`.

## Use cases

- **Development** — keep local development events out of production analytics
- **Tests** — when you only care about hook behavior, not provider delivery
- **Feature flags** — use the noop provider as the fallback when analytics is disabled at runtime

## Comparison with the Go test providers

| Provider | Records events | Purpose |
|----------|---------------|---------|
| `noop.New()` | No | Silent discard; default / dev placeholder |
| `testutil.NewCaptureProvider()` | Yes | Test assertions — verify what was sent |
| `testutil.NewMockProvider()` | No | Simulate latency / errors in tests |

Use `noop` when you want nothing to happen. Use `CaptureProvider` when you want to assert what _would have_ happened.
