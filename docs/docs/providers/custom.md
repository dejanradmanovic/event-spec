---
sidebar_position: 5
---

# Custom Provider

Implement the `Provider` interface to send events to any backend — internal databases, custom HTTP APIs, or analytics platforms not yet supported natively.

To send events as JSON to an HTTP endpoint, you don't need a custom provider: the [generic HTTP provider](./generic-http.md) does that, with per-operation endpoints, batching, retries and OAuth 2.0 tokens. Write your own when the receiver needs a payload in a different shape.

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

## Implementing the interface (Go)

```go
package myprovider

import (
    "context"
    "github.com/dejanradmanovic/event-spec/analytics"
    "github.com/dejanradmanovic/event-spec/provider"
    "github.com/dejanradmanovic/event-spec/hooks"
)

type MyProvider struct{}

func New() *MyProvider { return &MyProvider{} }

func (p *MyProvider) Metadata() provider.ProviderMetadata {
    return provider.ProviderMetadata{Name: "my-provider", Version: "1.0.0"}
}

func (p *MyProvider) Hooks() []hooks.Hook { return nil }

func (p *MyProvider) Track(ctx context.Context, msg provider.TrackMessage) error {
    // Send msg to your backend
    return nil
}

func (p *MyProvider) Identify(ctx context.Context, msg provider.IdentifyMessage) error {
    return provider.ErrUnsupportedOperation // if not supported
}

func (p *MyProvider) Group(ctx context.Context, msg provider.GroupMessage) error {
    return provider.ErrUnsupportedOperation
}

func (p *MyProvider) Page(ctx context.Context, msg provider.PageMessage) error {
    return provider.ErrUnsupportedOperation
}

func (p *MyProvider) Alias(ctx context.Context, msg provider.AliasMessage) error {
    return provider.ErrUnsupportedOperation
}

func (p *MyProvider) Flush(ctx context.Context) error    { return nil }
func (p *MyProvider) Shutdown(ctx context.Context) error { return nil }
```

## Implementing the interface (Kotlin)

```kotlin
import io.eventspec.analytics.*

class MyProvider : Provider {
    override fun metadata() = ProviderMetadata(
        name = "my-provider",
        version = "1.0.0",
        capabilities = ProviderCapabilities(
            track = true, identify = false, group = false, page = false, alias = false,
        ),
    )

    override fun hooks(): List<Hook> = emptyList()

    override suspend fun track(msg: TrackMessage) {
        // Send msg to your backend
    }

    override suspend fun identify(msg: IdentifyMessage) {
        throw UnsupportedOperationException("identify")
    }

    override suspend fun group(msg: GroupMessage) {
        throw UnsupportedOperationException("group")
    }

    override suspend fun page(msg: PageMessage) {
        throw UnsupportedOperationException("page")
    }

    override suspend fun alias(msg: AliasMessage) {
        throw UnsupportedOperationException("alias")
    }

    override suspend fun flush() {}
    override suspend fun shutdown() {}
}
```

## Implementing the interface (TypeScript)

```typescript
import type {
    Provider,
    ProviderMetadata,
    TrackMessage,
    IdentifyMessage,
    GroupMessage,
    PageMessage,
    AliasMessage,
} from '@dejanradmanovic/event-spec-api';

export class MyProvider implements Provider {
    readonly metadata: ProviderMetadata = {
        name: 'my-provider',
        version: '1.0.0',
    };

    async track(ctx: unknown, msg: TrackMessage): Promise<void> {
        // Send to your backend
    }

    async identify(ctx: unknown, msg: IdentifyMessage): Promise<void> {
        throw new Error('unsupported');
    }

    async group(ctx: unknown, msg: GroupMessage): Promise<void> {
        throw new Error('unsupported');
    }

    async page(ctx: unknown, msg: PageMessage): Promise<void> {
        throw new Error('unsupported');
    }

    async alias(ctx: unknown, msg: AliasMessage): Promise<void> {
        throw new Error('unsupported');
    }

    async flush(ctx: unknown): Promise<void> {}
    async shutdown(ctx: unknown): Promise<void> {}
}
```

## Implementing the interface (Swift)

```swift
import EventSpecAnalytics

final class MyProvider: Provider {
    let metadata = ProviderMetadata(
        name: "my-provider",
        version: "1.0.0",
        capabilities: ProviderCapabilities(
            track: true, identify: false, group: false, page: false, alias: false)
    )

    func track(_ message: TrackMessage) async throws {
        // Send message to your backend
    }

    func identify(_ message: IdentifyMessage) async throws {
        throw ProviderError.unsupportedOperation(.identify)
    }

    func group(_ message: GroupMessage) async throws {
        throw ProviderError.unsupportedOperation(.group)
    }

    func page(_ message: PageMessage) async throws {
        throw ProviderError.unsupportedOperation(.page)
    }

    func alias(_ message: AliasMessage) async throws {
        throw ProviderError.unsupportedOperation(.alias)
    }

    func flush() async throws {}
    func shutdown() async throws {}
}
```

Providers must be `Sendable`. A `final class` with only `let` properties, or a `struct`, satisfies that; keep mutable state in an `actor`.

To batch, hold an `EventQueue` and enqueue from `track`; its handler receives each batch:

```swift
private let queue = EventQueue<TrackMessage>(
    options: QueueOptions(batchSize: 100, flushInterval: 10)
) { batch in
    // send batch to your backend
}

func track(_ message: TrackMessage) async throws { try await queue.enqueue(message) }
func flush() async throws { try await queue.flush() }
func shutdown() async throws { try await queue.shutdown() }
```

## Implementing the interface (Python)

`Provider` is a `typing.Protocol`, so a provider is any class with these methods; it doesn't inherit from anything. Methods should return without waiting on the network: hold an `EventQueue`, enqueue in the methods, and send each batch from the function you give it, which runs on the queue's background thread:

```python
from collections.abc import Sequence

from event_spec import (
    AliasMessage,
    EventQueue,
    GroupMessage,
    Hook,
    IdentifyMessage,
    PageMessage,
    ProviderCapabilities,
    ProviderMetadata,
    TrackMessage,
    UnsupportedOperationError,
)


class MyProvider:
    def __init__(self) -> None:
        self._queue: EventQueue[TrackMessage] = EventQueue(
            self._send, batch_size=100, flush_interval=10
        )

    def metadata(self) -> ProviderMetadata:
        return ProviderMetadata("my-provider", "1.0.0", ProviderCapabilities(track=True))

    def hooks(self) -> Sequence[Hook]:
        return ()

    def track(self, msg: TrackMessage) -> None:
        self._queue.enqueue(msg)

    def identify(self, msg: IdentifyMessage) -> None:
        raise UnsupportedOperationError("identify", "my-provider")

    def group(self, msg: GroupMessage) -> None:
        raise UnsupportedOperationError("group", "my-provider")

    def page(self, msg: PageMessage) -> None:
        raise UnsupportedOperationError("page", "my-provider")

    def alias(self, msg: AliasMessage) -> None:
        raise UnsupportedOperationError("alias", "my-provider")

    def flush(self) -> None:
        self._queue.flush()

    def shutdown(self) -> None:
        self._queue.shutdown()

    def _send(self, batch: list[TrackMessage]) -> None:
        # Send the batch to your backend; raise to report a failure.
        pass
```

The client calls providers from any thread, so keep shared state behind a lock; `EventQueue` already is thread-safe. The queue also sends what is left when the interpreter exits.

To send over HTTP, use the runtime's `Transport`, which retries with exponential backoff and applies proxy settings, and `RateLimiter`. Both take their settings from a `ProviderConfig`:

```python
from event_spec import ProviderConfig, RateLimiter, RetryConfig, Transport

config = ProviderConfig(retry=RetryConfig(max_retries=5))
transport = Transport(config)
rate_limiter = RateLimiter(config.rate_limit)


def send(body: bytes) -> None:
    rate_limiter.wait()
    status = transport.request(
        "POST",
        transport.rewrite_url("https://api.example.com/events"),
        body,
        {"Content-Type": "application/json"},
    )
    if status != 200:
        raise RuntimeError(f"my-provider: unexpected status {status}")
```

`resolve_secret` reads an API key from the configuration, an environment variable or a file.

## Important: unsupported operations

Return `provider.ErrUnsupportedOperation` (Go), throw `new Error('unsupported')` (TypeScript), throw `ProviderError.unsupportedOperation(...)` (Swift), or raise `UnsupportedOperationError` (Python) for operations your provider doesn't support. Never silently return `nil` / `void` — that would look like a successful delivery.

## Using built-in infrastructure

You can use the shared transport, queue, and rate-limiter instead of writing your own. In Go:

```go
type MyProvider struct {
    queue *provider.EventQueue
    transport *provider.Transport
}

func New(cfg provider.ProviderConfig) (*MyProvider, error) {
    transport, err := provider.NewTransport(cfg)
    if err != nil {
        return nil, err
    }
    queue := provider.NewEventQueue(provider.QueueConfig{
        MaxSize:       cfg.MaxQueueSize,
        FlushInterval: cfg.FlushInterval,
        BatchSize:     cfg.BatchSize,
        OnFlush:       func(batch []provider.QueuedEvent) { /* send batch */ },
    })
    return &MyProvider{queue: queue, transport: transport}, nil
}
```

## Provider capabilities

Declare what your provider supports so the runtime can produce accurate `Dropped` outcomes:

```go
func (p *MyProvider) Metadata() provider.ProviderMetadata {
    return provider.ProviderMetadata{
        Name:    "my-provider",
        Version: "1.0.0",
        Capabilities: provider.ProviderCapabilities{
            Track:    true,
            Identify: false,
            Group:    false,
            Page:     false,
            Alias:    false,
        },
    }
}
```

## Testing your provider

Use `testutil.CaptureProvider` to verify your provider receives the right messages in integration tests, and write unit tests that mock the HTTP layer.

## Contributing

If your provider could be useful to others, consider contributing it to the main repository. See [Contributing — Adding Providers](../contributing/adding-providers.md).
