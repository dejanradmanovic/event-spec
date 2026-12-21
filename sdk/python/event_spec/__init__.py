"""event-spec runtime for Python.

Generated event wrappers import from this package::

    from event_spec import Client, Event, EventStatus, TrackOptions
"""

from __future__ import annotations

from .client import (
    Client,
    DeliveryState,
    DispatchResult,
    Event,
    EventStatus,
    ProviderResult,
    TrackOptions,
    add_global_hooks,
    add_global_provider,
    build_message_context,
    flush,
    set_global_context,
    set_global_providers,
    shutdown,
    track,
)
from .context import (
    AnalyticsContext,
    TransactionContext,
    current_transaction,
    merge,
    transaction,
)
from .deprecation import deprecated
from .errors import EventDroppedError, EventSpecError, UnsupportedOperationError
from .hooks import BaseHook, EventEnvelope, Hook, HookContext, HookHints, HookResult, Operation
from .noop import NoopProvider
from .provider import (
    AliasMessage,
    GroupMessage,
    IdentifyMessage,
    MessageContext,
    PageMessage,
    Provider,
    ProviderCapabilities,
    ProviderMetadata,
    TrackMessage,
)
from .queue import EventQueue, OverflowPolicy, QueueClosedError, QueueFullError
from .sampling import SampledError, SamplingHook, SamplingPolicy, SamplingStrategy, fnv1a32
from .transport import (
    ProviderConfig,
    ProxyMode,
    RateLimitConfig,
    RateLimiter,
    RetryConfig,
    SecretError,
    SecretType,
    Transport,
    TransportError,
    resolve_secret,
)
from .validation import (
    DeletedEventError,
    EventSchema,
    PropertySchema,
    PropertyType,
    ValidationError,
    ValidationHook,
    Violation,
)

__all__ = [
    "AliasMessage",
    "AnalyticsContext",
    "BaseHook",
    "Client",
    "DeletedEventError",
    "DeliveryState",
    "DispatchResult",
    "Event",
    "EventDroppedError",
    "EventEnvelope",
    "EventQueue",
    "EventSchema",
    "EventSpecError",
    "EventStatus",
    "GroupMessage",
    "Hook",
    "HookContext",
    "HookHints",
    "HookResult",
    "IdentifyMessage",
    "MessageContext",
    "NoopProvider",
    "Operation",
    "OverflowPolicy",
    "PageMessage",
    "PropertySchema",
    "PropertyType",
    "Provider",
    "ProviderCapabilities",
    "ProviderConfig",
    "ProviderMetadata",
    "ProviderResult",
    "ProxyMode",
    "QueueClosedError",
    "QueueFullError",
    "RateLimitConfig",
    "RateLimiter",
    "RetryConfig",
    "SampledError",
    "SamplingHook",
    "SamplingPolicy",
    "SamplingStrategy",
    "SecretError",
    "SecretType",
    "TrackMessage",
    "TrackOptions",
    "TransactionContext",
    "Transport",
    "TransportError",
    "UnsupportedOperationError",
    "ValidationError",
    "ValidationHook",
    "Violation",
    "add_global_hooks",
    "add_global_provider",
    "build_message_context",
    "current_transaction",
    "deprecated",
    "flush",
    "fnv1a32",
    "merge",
    "resolve_secret",
    "set_global_context",
    "set_global_providers",
    "shutdown",
    "track",
    "transaction",
]
