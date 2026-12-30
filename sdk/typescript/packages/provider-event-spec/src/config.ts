import type { EventStore, ProviderConfig } from '@event-spec/api';

export interface EventSpecConfig extends ProviderConfig {
  baseURL: string;
  apiKey: string;
  source: string;
  /**
   * Keeps the events that couldn't be sent, to send them later. Without one, which is right for
   * a server, they are lost. Get it from `@event-spec/browser`.
   */
  eventStore?: EventStore | undefined;
}
