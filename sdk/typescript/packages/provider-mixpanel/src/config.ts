import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// Mixpanel's API hosts, one per data residency region. A project is served only by its
// region's host.
export const US_HOST = 'https://api.mixpanel.com';
export const EU_HOST = 'https://api-eu.mixpanel.com';
export const IN_HOST = 'https://api-in.mixpanel.com';

// The group key a group call identifies when groupKey isn't set.
export const DEFAULT_GROUP_KEY = 'company';

// MixpanelServiceAccount is a Mixpanel service account with access to the project.
export interface MixpanelServiceAccount {
  // The service account's username.
  username: string;
  // The service account's secret.
  secret: string;
  // The Mixpanel project's ID, which /import needs with a service account.
  projectId: string;
}

// MixpanelConfig holds the Mixpanel provider's settings, on top of the shared batching,
// retry, proxy, rate limit and fetch settings.
export interface MixpanelConfig extends ProviderConfig {
  // The project token. Required.
  apiKey: string;
  // The API host for the project's data residency region: US_HOST (the default), EU_HOST
  // or IN_HOST. A path in it is kept, so a reverse proxy at https://example.com/mixpanel
  // works too.
  host?: string;
  // A service account that authenticates /import instead of the project token. The user
  // and group profile APIs always use the project token.
  serviceAccount?: MixpanelServiceAccount;
  // The Mixpanel group key a group call identifies, such as "company". The group call
  // carries only the group's ID, so it is set here. Defaults to DEFAULT_GROUP_KEY.
  groupKey?: string;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
