---
sidebar_position: 3
---

# Quickstart

This guide walks through the complete flow: write an event spec → validate → generate typed wrappers → instrument your app.

**Time to complete:** ~5 minutes

## Prerequisites

- [event-spec CLI installed](./installation.md)
- Go 1.21+, Node.js 18+, JDK 17+, or Swift 6.1 / Xcode 16.3+ (depending on your target language)

## Step 1 — Workspace setup

```bash
mkdir my-project && cd my-project
event-spec init my-company
```

[`init`](../cli/init.md) creates `event-spec.yaml` and the folders it names:

```yaml title="event-spec.yaml"
$schema: "https://event-spec.io/schemas/workspace/v1"
version: 1
workspace: my-company
registry:
  mode: local
specs_dir: ./specs
sources_dir: ./sources
destinations_dir: ./destinations
```

## Step 2 — Write an event spec

```bash
mkdir -p specs/ecommerce/product_viewed
```

```yaml title="specs/ecommerce/product_viewed/1-0-0.yaml"
$schema: "https://event-spec.io/schemas/event/v1"
name: product_viewed
display_name: "Product Viewed"
version: "1-0-0"
status: active
namespace: ecommerce
type: track
event_name: "Product Viewed"
description: "Fired when a user views a product detail page."

properties:
  product_id:
    type: string
    required: true
    description: "SKU or internal product identifier"
  category:
    type: string
    required: true
    enum: [clothing, electronics, other]
  currency:
    type: string
    required: false
    default: "USD"
```

## Step 3 — Validate

```bash
event-spec validate
```

Expected output:
```
validated 1 event spec(s): ok
```

Run with `--strict` to also fail on warnings, such as a source that pins a deleted version or a destination file named differently from its destination (useful in CI):

```bash
event-spec validate --strict
```

## Step 4 — Generate typed wrappers

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
<TabItem value="go" label="Go">

```bash
event-spec generate --lang go --out ./generated
```

This creates:
```
generated/
├── eventspec.go              # EventSpec struct + New()
└── product_viewed.go         # ProductViewed(), ProductViewedProperties, enum consts
```

</TabItem>
<TabItem value="typescript" label="TypeScript">

```bash
event-spec generate --lang typescript --out ./src/analytics/generated
```

This creates:
```
src/analytics/generated/
├── index.ts                  # EventSpec class, re-exports
├── catalog.ts                # event catalog: each event's schema and hook settings
└── product_viewed.ts         # enum, properties interface, track function
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```bash
event-spec generate --lang kotlin --out ./generated
```

This creates:
```
generated/
├── EventSpec.kt              # EventSpec class
├── EventCatalog.kt           # event catalog: each event's schema and hook settings
└── ProductViewed.kt          # enum, data class, suspend extension fun
```

</TabItem>
<TabItem value="swift" label="Swift">

```bash
event-spec generate --lang swift --out ./Sources/MyApp/Analytics
```

This creates:
```
Sources/MyApp/Analytics/
├── EventSpec.swift           # EventSpec struct
├── EventCatalog.swift        # event catalog: each event's schema and hook settings
└── ProductViewed.swift       # enum, properties struct, async tracking method
```

Generate into a folder that belongs to your app target (or a local Swift package) so the files compile with your code.

</TabItem>
<TabItem value="python" label="Python">

```bash
event-spec generate --lang python --out ./myapp/analytics
```

This creates a package:
```
myapp/analytics/
├── __init__.py               # EventSpec class, re-exports
├── catalog.py                # event catalog: each event's schema and hook settings
└── product_viewed.py         # Literal enum, TypedDict properties, track function
```

</TabItem>
</Tabs>

## Step 5 — Instrument your app

<Tabs>
<TabItem value="go" label="Go">

```go title="main.go"
package main

import (
    "context"

    core "github.com/dejanradmanovic/event-spec/analytics"
    "github.com/dejanradmanovic/event-spec/provider/amplitude"
    "github.com/dejanradmanovic/event-spec/provider"
    generated "my-module/generated"
)

func main() {
    amp, err := amplitude.New(amplitude.Config{
        ProviderConfig: provider.ProviderConfig{
            APIKey:     "${AMPLITUDE_API_KEY}",
            SecretType: provider.SecretEnvVar,
        },
    })
    if err != nil {
        panic(err)
    }

    client := core.NewClient(core.WithProviders(amp))
    es := generated.New(client)

    es.ProductViewed(context.Background(), generated.ProductViewedProperties{
        Category:  generated.ProductViewedCategoryElectronics,
        ProductId: "SKU-123",
        // Currency omitted — uses default "USD"
    })
}
```

</TabItem>
<TabItem value="typescript" label="TypeScript">

```typescript title="index.ts"
import { Client } from '@dejanradmanovic/event-spec-api';
import { AmplitudeProvider } from '@dejanradmanovic/event-spec-provider-amplitude';
import { productViewed, ProductViewedCategory } from './analytics/generated';

const amp = new AmplitudeProvider({ apiKey: process.env.AMPLITUDE_API_KEY! });
const client = new Client({ providers: [amp] });

await client.productViewed({
    category: ProductViewedCategory.Electronics,
    productId: 'SKU-123',
});
```

</TabItem>
<TabItem value="kotlin" label="Kotlin">

```kotlin title="Main.kt"
import io.eventspec.analytics.Client
import io.eventspec.analytics.ClientOptions
import io.eventspec.analytics.amplitude.AmplitudeConfig
import io.eventspec.analytics.amplitude.AmplitudeProvider
import analytics.EventSpec
import analytics.ProductViewedProperties
import analytics.ProductViewedCategory
import kotlinx.coroutines.runBlocking

fun main() = runBlocking {
    val amp = AmplitudeProvider(AmplitudeConfig(apiKey = System.getenv("AMPLITUDE_API_KEY")!!))
    val client = Client(ClientOptions(providers = listOf(amp)))
    val es = EventSpec(client)

    es.productViewed(ProductViewedProperties(
        category = ProductViewedCategory.ELECTRONICS,
        productId = "SKU-123",
        // currency omitted — uses default null
    ))
}
```

</TabItem>
<TabItem value="swift" label="Swift">

```swift title="Analytics.swift"
import EventSpecAmplitude
import EventSpecAnalytics

let amplitude = try AmplitudeProvider(config: AmplitudeConfig(apiKey: "YOUR_AMPLITUDE_API_KEY"))
let client = Client(providers: [amplitude])
let es = EventSpec(client: client)

try await es.productViewed(ProductViewedProperties(
    category: .electronics,
    productId: "SKU-123"
    // currency omitted — uses default nil
))
```

Add the event-spec Swift package to your project first, with its `EventSpecAnalytics` and `EventSpecAmplitude` libraries; see [Swift SDK](../sdks/swift.md#installation).

</TabItem>
<TabItem value="python" label="Python">

```python title="main.py"
from event_spec import Client, SecretType
from event_spec_amplitude import AmplitudeConfig, AmplitudeProvider

from myapp.analytics import EventSpec

amp = AmplitudeProvider(
    AmplitudeConfig(api_key="AMPLITUDE_API_KEY", secret_type=SecretType.ENV_VAR)
)
client = Client([amp])
es = EventSpec(client)

es.product_viewed(
    {
        "category": "electronics",
        "product_id": "SKU-123",
        # currency omitted — not sent
    }
)

client.shutdown()  # sends what is still queued
```

Install `event-spec` and `event-spec-amplitude` first; see [Python SDK](../sdks/python.md#installation).

</TabItem>
</Tabs>

## Step 6 — Use a source config (optional)

Instead of passing `--lang` and `--out` every time, define a source file that captures your app's settings:

```yaml title="sources/web-app.yaml"
$schema: "https://event-spec.io/schemas/source/v1"
name: web-app
platform: web
language: typescript
events:
  - ecommerce/**
output:
  path: ./src/analytics/generated
  package: "@my-company/analytics"
```

Then generate with:

```bash
event-spec generate web-app
```

## What's next?

- [Event Contract concepts](../concepts/event-contract.md) — versioning, SchemaVer, property types
- [Context propagation](../concepts/context.md) — user identity, 4-level context chain
- [Hooks](../concepts/hooks.md) — validation, sampling, custom hooks
- [CLI reference](../cli/index.md) — full flag documentation for every subcommand
