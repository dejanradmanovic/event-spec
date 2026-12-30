import type { EventStore, StoredEvent, StoredEventSender } from '@event-spec/api';
import type { Storage } from './storage';

export const QUEUE_PREFIX = 'event-spec.queue.';

// The queue takes 1 MB of localStorage at most, which has about 5 MB for the whole site.
const MAX_CHARACTERS = 1_000_000;

export interface QueueLimits {
  maxEvents: number;
  maxAgeMs: number;
}

// StoredQueue keeps events in localStorage, or in memory while that isn't allowed or doesn't work.
//
// Tabs share localStorage, and there is no way to change a value there without another tab getting
// in between. So each event has a key of its own, with the time and the ID in it.
export class StoredQueue implements EventStore {
  readonly senders = new Set<StoredEventSender>();
  private readonly prefix: string;
  private readonly memory = new Map<string, string>();
  private allowed = false;

  constructor(
    name: string,
    private readonly storage: Storage,
    private readonly limits: QueueLimits,
    private readonly onConnect: (sender: StoredEventSender) => void,
  ) {
    this.prefix = `${QUEUE_PREFIX}${encodeURIComponent(name)}:`;
  }

  get lasting(): boolean {
    return this.allowed && this.storage.works();
  }

  connect(sender: StoredEventSender): void {
    this.senders.add(sender);
    this.onConnect(sender);
  }

  // allow lets the queue use localStorage, and moves what waits in memory there.
  allow(): void {
    this.allowed = true;
    const waiting = [...this.memory];
    this.memory.clear();
    for (const [key, json] of waiting) this.put(key, json);
    this.trim();
  }

  // forbid stops the queue from using localStorage, and forgets what is in memory.
  forbid(): void {
    this.allowed = false;
    this.memory.clear();
  }

  add(events: StoredEvent[]): void {
    if (events.length === 0) return;
    for (const event of events) this.put(this.key(event), event.json);
    this.trim();
  }

  remove(events: StoredEvent[]): void {
    for (const event of events) this.drop(this.key(event));
  }

  list(): StoredEvent[] {
    const oldest = Date.now() - this.limits.maxAgeMs;
    const events: StoredEvent[] = [];
    for (const key of this.keys()) {
      const [time, ...id] = key.slice(this.prefix.length).split(':');
      const json = this.read(key);
      if (!json || !(Number(time) >= oldest)) this.drop(key);
      else events.push({ id: id.join(':'), time: Number(time), json });
    }
    return events;
  }

  // Tabs take turns. Where a page can't use locks, which is without HTTPS, two of them can send the
  // same event at once. Its message ID is the same, so that it can be counted once.
  async exclusive(send: () => Promise<void>): Promise<void> {
    if (!this.allowed || !navigator.locks) return send();
    let started = false;
    try {
      await navigator.locks.request(this.prefix, { ifAvailable: true }, async (lock) => {
        started = true;
        if (lock) await send();
      });
    } catch (err) {
      if (started) throw err;
      await send();
    }
  }

  private key(event: StoredEvent): string {
    return `${this.prefix}${String(event.time).padStart(15, '0')}:${event.id}`;
  }

  // keys returns every event's key, the oldest first.
  private keys(): string[] {
    const stored = this.allowed ? this.storage.keys(this.prefix) : [];
    return [...new Set([...stored, ...this.memory.keys()])].sort();
  }

  private read(key: string): string | undefined {
    return this.memory.get(key) ?? (this.allowed ? this.storage.get(key) : undefined);
  }

  private put(key: string, json: string): void {
    if (this.allowed && this.storage.set(key, json)) return;
    // The storage's own memory is for single values, not for the queue.
    if (this.allowed) this.storage.remove(key);
    this.memory.set(key, json);
  }

  private drop(key: string): void {
    this.memory.delete(key);
    if (this.allowed) this.storage.remove(key);
  }

  // trim drops the oldest events when there are too many.
  private trim(): void {
    let events = 0;
    let characters = 0;
    for (const key of this.keys().reverse()) {
      events++;
      characters += key.length + (this.read(key)?.length ?? 0);
      if (events > this.limits.maxEvents || characters > MAX_CHARACTERS) this.drop(key);
    }
  }
}
