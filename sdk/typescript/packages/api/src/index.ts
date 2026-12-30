export type { AnalyticsContext } from './context';
export { merge } from './context';

export type { Operation, HookContext, EventEnvelope, HookHints, HookResult, Hook } from './hooks';
export { EventDroppedError, UnimplementedHook, HookChain } from './hooks';

export type {
  ProviderCapabilities,
  ProviderMetadata,
  MessageContext,
  TrackMessage,
  IdentifyMessage,
  GroupMessage,
  PageMessage,
  AliasMessage,
  Provider,
} from './provider';
export { ErrUnsupportedOperation } from './provider';
export { NoopProvider } from './noop';

export type { StoredEvent, EventStore, StoredEventSender } from './event-store';

export type { OverflowPolicy, QueueOptions, FlushCallback } from './queue';
export { EventQueue } from './queue';

export type { ProxyMode, RetryConfig, RateLimitConfig, ProviderConfig } from './provider-config';

export type {
  DeliveryState,
  ProviderResult,
  DispatchResult,
  Event,
  TrackOptions,
  TransactionContext,
  ClientOptions,
  PropertyPriority,
  ProviderOverride,
} from './client';
export {
  Client,
  setGlobalProvider,
  addGlobalProvider,
  setGlobalContext,
  addGlobalHooks,
  newClient,
  shutdown,
  track,
} from './client';

export type { SamplingStrategy, SamplingPolicy, SamplingLookup } from './sampling';
export { SampledError, SamplingHook } from './sampling';

export type {
  PropertyType,
  EventStatus,
  PropertySchema,
  EventSchema,
  SchemaLookup,
  ValidationMode,
  ValidationViolation,
  Logger,
} from './validate';
export { ValidationError, DeletedEventError, ValidationHook, missingContext } from './validate';
