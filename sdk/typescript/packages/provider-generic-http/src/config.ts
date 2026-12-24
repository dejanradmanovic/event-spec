import type { ProviderConfig } from '@dejanradmanovic/event-spec-api';

// Default endpoint paths, joined to baseUrl when an operation's endpoint isn't set.
export const DEFAULT_ENDPOINTS = {
  track: '/track',
  identify: '/identify',
  group: '/group',
  page: '/page',
  alias: '/alias',
} as const;

export type Operation = keyof typeof DEFAULT_ENDPOINTS;

// Endpoints overrides where each operation is sent. Each is a path, joined to baseUrl with
// baseUrl's own path kept, or an absolute http or https URL used as is.
export type Endpoints = Partial<Record<Operation, string>>;

// Token is an access token and when it expires. Without expiresAt, the token is used until
// an endpoint rejects it with 401.
export interface Token {
  accessToken: string;
  expiresAt?: Date;
}

// TokenSource returns a fresh access token.
export type TokenSource = () => Promise<Token>;

// OAuth2Config configures access tokens fetched from an OAuth 2.0 token endpoint (RFC 6749).
export interface OAuth2Config {
  tokenUrl: string;
  // client_credentials (the default) or refresh_token.
  grantType?: 'client_credentials' | 'refresh_token';
  clientId: string;
  // Optional: without one, client_id is sent as a form field.
  clientSecret?: string;
  // Required for the refresh_token grant.
  refreshToken?: string;
  scopes?: string[];
  // Extra form fields for the token request, such as audience.
  params?: Record<string, string>;
  // basic (the default) sends client_id and client_secret as HTTP Basic credentials;
  // post sends them as form fields.
  clientAuth?: 'basic' | 'post';
  // Receives each new refresh token the token endpoint returns, so the application can
  // store it: the old one may stop working.
  onRefreshToken?: (refreshToken: string) => void;
}

// GenericHttpConfig holds the generic HTTP provider's settings, on top of the shared
// batching, retry, proxy, rate limit and fetch settings.
export interface GenericHttpConfig extends ProviderConfig {
  // The absolute http or https URL the endpoints are resolved against. Required.
  baseUrl: string;
  endpoints?: Endpoints;
  // POST (the default) or PUT, for every endpoint.
  method?: 'POST' | 'PUT';
  // Extra request headers. Content-Type is always application/json, and Authorization comes
  // from apiKey, auth or tokenSource when one is set.
  headers?: Record<string, string>;
  // Send each event in its own request, as a bare JSON object, instead of a batch.
  singleEvent?: boolean;
  // The Authorization header's whole value, sent as is: include a scheme such as
  // "Bearer " if the receiver expects one.
  apiKey?: string;
  // OAuth 2.0 access tokens, fetched and refreshed by the provider.
  auth?: OAuth2Config;
  // Your own access tokens, for any other refresh mechanism.
  tokenSource?: TokenSource;
  // How long one HTTP request may take, in milliseconds. Defaults to 30 seconds.
  timeoutMs?: number;
}
