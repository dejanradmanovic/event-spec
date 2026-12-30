/** An event that waits to be sent, as the event-spec server provider sends it. */
export interface StoredEvent {
  /** The call's message ID. */
  id: string;
  /** When it was queued, in milliseconds since 1970. */
  time: number;
  json: string;
}

/**
 * Where a provider leaves the events that it couldn't send, to try them again later. It is for
 * apps that run for one person, such as a page in a browser: `@event-spec/browser` has one. A
 * server doesn't need it.
 */
export interface EventStore {
  /** Whether what is added now is still there after a restart. */
  readonly lasting: boolean;
  /** Called by the provider that uses the store, so that the store can tell it when to send. */
  connect(sender: StoredEventSender): void;
  /** Keeps events. One that is there already, by its ID and time, is kept once. */
  add(events: StoredEvent[]): void;
  remove(events: StoredEvent[]): void;
  /** What is kept, the oldest first. */
  list(): StoredEvent[];
  /** Runs `send`, unless something else that shares the store, such as another tab, is sending. */
  exclusive(send: () => Promise<void>): Promise<void>;
}

/** What a provider does for its `EventStore`. None of these throws. */
export interface StoredEventSender {
  /** Sends the kept events now, for example because the network is back. */
  resume(): void;
  /**
   * The page can be gone any moment: sends what waits in memory in a request that outlives the
   * page, and has the store keep the rest.
   */
  leave(online: boolean): void;
  /** Forgets every event that waits. */
  discard(): void;
}
