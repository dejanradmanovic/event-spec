import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// Measurement Protocol limits. A call that breaks one fails when it is made, since GA4
// accepts such a request and drops the data without saying so.

// The most events one request may carry.
export const MAX_EVENTS_PER_REQUEST = 25;
// The most parameters one event may carry.
export const MAX_PARAMS = 25;
// The most user properties one request may carry.
export const MAX_USER_PROPERTIES = 25;
// The largest request body the provider sends, in bytes: GA4 takes bodies under 130 kB.
export const MAX_REQUEST_BYTES = 130_000 - 1;
// The longest a parameter sent as JSON may be, in characters: GA4's parameter value limit
// for a standard property.
export const MAX_VALUE_LENGTH = 100;
// The limit for a Google Analytics 360 property.
export const MAX_VALUE_LENGTH_360 = 500;
// How many users' identify traits the provider keeps. When a new user would exceed it, the
// user identified or seen longest ago is forgotten.
export const MAX_REMEMBERED_USERS = 10_000;

// Regions select the Measurement Protocol host: global sends to www.google-analytics.com,
// eu to region1.google-analytics.com, so the data is collected in the EU.
export type Region = 'global' | 'eu';

// GA4Config holds the GA4 provider's settings, on top of the shared batching, retry,
// proxy, rate limit and fetch settings.
//
// Exactly one of measurementId and firebaseAppId is required: measurementId for a web data
// stream, firebaseAppId for an app data stream.
export interface GA4Config extends ProviderConfig {
  // The data stream's Measurement Protocol API secret. Required.
  apiKey: string;
  // A web data stream's measurement ID, such as G-XXXXXXXXXX. Each event's anonymous ID is
  // sent as its client_id.
  measurementId?: string;
  // An app data stream's Firebase app ID. Each event's anonymous ID is sent as its
  // app_instance_id: the ID the Firebase SDK gives the app installation.
  firebaseAppId?: string;
  // 'global' or 'eu'. Defaults to 'global'.
  region?: Region;
  // Sends every request to the validation server, /debug/mp/collect, which reports what
  // GA4 would reject. A request it finds a problem in fails with GA4's messages. Events
  // sent there don't appear in reports.
  debug?: boolean;
  // For a Google Analytics 360 property: a parameter sent as JSON may then be up to
  // MAX_VALUE_LENGTH_360 characters instead of MAX_VALUE_LENGTH.
  analytics360?: boolean;
  // Makes identify fail with ErrUnsupportedOperation. By default identify keeps the user's
  // traits and sends them as user_properties with that user's later events, since the
  // Measurement Protocol has no call that only sets user properties.
  disableIdentifyUserProperties?: boolean;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
