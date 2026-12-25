import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// Segment's API hosts, one per region. A workspace is served only by its region's host.
export const US_HOST = 'https://api.segment.io';
export const EU_HOST = 'https://events.eu1.segmentapis.com';

// The largest message Segment takes, encoded as JSON, in bytes. A larger call is rejected
// when it is made.
export const MAX_MESSAGE_BYTES = 32 * 1024;
// The largest request body the provider sends, in bytes. Segment takes batches of up to
// 500 KB; a batch that would exceed this is split.
export const MAX_REQUEST_BYTES = 500_000;

// SegmentConfig holds the Segment provider's settings, on top of the shared batching,
// retry, proxy, rate limit and fetch settings.
export interface SegmentConfig extends ProviderConfig {
  // The source's write key. Required.
  apiKey: string;
  // The Segment API host for the workspace's region: US_HOST (the default) or EU_HOST. A
  // path in it is kept, so a reverse proxy at https://example.com/segment works too.
  host?: string;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
