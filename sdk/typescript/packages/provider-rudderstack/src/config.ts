import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// The channel every message carries unless channel is set: the value RudderStack's own
// server SDKs send.
export const DEFAULT_CHANNEL = 'server';

// The largest message the provider sends, encoded as JSON, in bytes: the limit
// RudderStack's own SDKs keep to. A larger call is rejected when it is made.
export const MAX_MESSAGE_BYTES = 32 * 1024;
// The largest request body the provider sends, in bytes: the limit RudderStack's own SDKs
// keep to. A batch that would exceed it is split.
export const MAX_REQUEST_BYTES = 500 * 1024;

// RudderStackConfig holds the RudderStack provider's settings, on top of the shared
// batching, retry, proxy, rate limit and fetch settings.
export interface RudderStackConfig extends ProviderConfig {
  // The source's write key. Required.
  apiKey: string;
  // The URL of the workspace's data plane, which RudderStack shows on the Connections
  // page, or of a self-hosted rudder-server. Required. A path in it is kept, so a reverse
  // proxy at https://example.com/rudderstack works too.
  dataPlaneUrl: string;
  // The channel every message carries, such as server, web or mobile. Defaults to
  // DEFAULT_CHANNEL.
  channel?: string;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
