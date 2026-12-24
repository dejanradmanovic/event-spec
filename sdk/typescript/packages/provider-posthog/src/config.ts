import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// PostHog Cloud's ingestion hosts. A self-hosted PostHog is reached at its own host.
export const US_HOST = 'https://us.i.posthog.com';
export const EU_HOST = 'https://eu.i.posthog.com';

// The group type a group call identifies when groupType isn't set.
export const DEFAULT_GROUP_TYPE = 'company';

// A PostHog ingestion API. capture_v1 sends to /i/v1/analytics/events with the project API
// key in the Authorization header, and reads PostHog's result for every event: an event
// PostHog asks to be retried is sent again, and a dropped one is reported. batch sends to
// the legacy /batch/ endpoint with the key in the body, for a self-hosted PostHog older
// than capture v1.
export type PostHogApi = 'capture_v1' | 'batch';

// PostHogConfig holds the PostHog provider's settings, on top of the shared batching,
// retry, proxy, rate limit and fetch settings.
export interface PostHogConfig extends ProviderConfig {
  // The project API key, which starts with phc_. Required.
  apiKey: string;
  // The ingestion host: US_HOST (the default), EU_HOST or a self-hosted PostHog's URL. A
  // path in it is kept, so a reverse proxy at https://example.com/ingest works too.
  host?: string;
  // capture_v1 (the default) or batch.
  api?: PostHogApi;
  // The PostHog group type a group call identifies, such as "company" or "team". The group
  // call carries only the group's ID, so it is set here. Defaults to DEFAULT_GROUP_TYPE.
  groupType?: string;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
