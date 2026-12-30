import { UnimplementedHook } from '@event-spec/api';
import type {
  EventEnvelope,
  EventStore,
  Hook,
  HookContext,
  StoredEventSender,
} from '@event-spec/api';
import { QUEUE_PREFIX, StoredQueue } from './queue';
import { Storage } from './storage';

const ANONYMOUS_ID = 'event-spec.anonymous-id';
const SESSION = 'event-spec.session';
// Is set and removed right away, to tell the other tabs.
const DISABLED = 'event-spec.disabled';

export interface BrowserDeviceOptions {
  /** How long without an event until the next one starts a new session. Defaults to 30 minutes. */
  sessionTimeoutMs?: number;
  /** How many unsent events are kept at most. The oldest are dropped. Defaults to 1000. */
  maxStoredEvents?: number;
  /** How long an unsent event is kept. Defaults to 7 days. */
  maxStoredAgeMs?: number;
}

/**
 * Gives events in a browser an anonymous ID and a session ID, and keeps the events that can't be
 * sent.
 *
 * Nothing is stored, and no ID is made, before `enable()`. In the EU, storing an ID on someone's
 * device usually needs their consent.
 *
 * It is for pages only. On a server, where one process works for many people, it does nothing, so
 * code that runs in both places can use it.
 *
 * @example
 * const device = new BrowserDevice();
 * const provider = new EventSpecProvider({ baseURL, apiKey, source, eventStore: device.eventStore() });
 * const client = new Client({ providers: [provider], hooks: [device.hook] });
 *
 * device.enable(); // when the visitor agrees, and on each later page while they do
 */
export class BrowserDevice {
  /**
   * Adds the IDs to the context of every event, as `anonymousId` and as the attribute
   * `session_id`. One that the app sets itself is kept. Put it before other hooks, such as the
   * validation hook, for them to see the IDs.
   */
  readonly hook: Hook;

  // A server can have a localStorage, as Node.js does, but it has no document.
  private readonly inPage = typeof window !== 'undefined' && typeof document !== 'undefined';
  private readonly storage = new Storage();
  private readonly queues = new Map<string, StoredQueue>();
  private readonly sessionTimeoutMs: number;
  private readonly limits: { maxEvents: number; maxAgeMs: number };
  private enabled = false;
  private listening = false;
  private listeningToTabs = false;

  constructor(options: BrowserDeviceOptions = {}) {
    this.sessionTimeoutMs = options.sessionTimeoutMs ?? 30 * 60_000;
    this.limits = {
      maxEvents: options.maxStoredEvents ?? 1000,
      maxAgeMs: options.maxStoredAgeMs ?? 7 * 24 * 60 * 60_000,
    };
    this.hook = new DeviceHook(this);
  }

  /**
   * Keeps the events that a provider can't send. Pass it to the `EventSpecProvider`. If you have
   * more than one, give each a store with a name of its own.
   *
   * Before `enable()`, events are only kept in memory. On a server there is no store, and the
   * provider works as it does without one.
   */
  eventStore(name = 'default'): EventStore | undefined {
    if (!this.inPage) return undefined;
    let queue = this.queues.get(name);
    if (!queue) {
      queue = new StoredQueue(name, this.storage, this.limits, (sender) => {
        this.listen();
        if (this.enabled) sender.resume();
      });
      if (this.enabled) queue.allow();
      this.queues.set(name, queue);
    }
    return queue;
  }

  /**
   * Allows storing. Events get their IDs from now on, and the ones left from an earlier visit are
   * sent. Call it on each page, as it isn't remembered.
   */
  enable(): void {
    if (!this.inPage || this.enabled) return;
    this.enabled = true;
    for (const queue of this.queues.values()) queue.allow();
    if (!this.listeningToTabs) {
      this.listeningToTabs = true;
      window.addEventListener('storage', (event) => {
        if (event.key === DISABLED && event.newValue !== null) this.stop();
      });
    }
    this.each((sender) => sender.resume());
  }

  /**
   * Deletes everything that is stored and stops storing, in the other open tabs too. Events that
   * wait to be sent are deleted as well: to send them, call the client's `flush()` first.
   */
  disable(): void {
    if (!this.inPage) return;
    this.stop();
    for (const key of [ANONYMOUS_ID, SESSION, ...this.storage.keys(QUEUE_PREFIX)]) {
      this.storage.remove(key);
    }
    this.storage.set(DISABLED, '1');
    this.storage.remove(DISABLED);
  }

  /**
   * Forgets the anonymous ID and the session, so that the next event gets new ones. Call it when
   * someone signs out. Events that wait to be sent keep the IDs they have.
   */
  reset(): void {
    if (!this.enabled) return;
    this.storage.remove(ANONYMOUS_ID);
    this.storage.remove(SESSION);
  }

  /** The anonymous ID, which is made on first use, or `undefined` if storing isn't enabled. */
  get anonymousId(): string | undefined {
    if (!this.enabled) return undefined;
    // Read each time, as another tab can have changed it.
    let id = this.storage.get(ANONYMOUS_ID);
    if (!id) {
      id = randomUUID();
      this.storage.set(ANONYMOUS_ID, id);
    }
    return id;
  }

  /** The current session's ID, or `undefined` if there is none or storing isn't enabled. */
  get sessionId(): string | undefined {
    return this.enabled ? this.session() : undefined;
  }

  /** @internal Returns the session of an event that happens now. */
  touchSession(): string | undefined {
    if (!this.enabled) return undefined;
    const id = this.session() ?? randomUUID();
    this.storage.set(SESSION, `${Date.now()} ${id}`);
    return id;
  }

  private session(): string | undefined {
    const [last, id] = (this.storage.get(SESSION) ?? '').split(' ');
    return id && Date.now() - Number(last) < this.sessionTimeoutMs ? id : undefined;
  }

  // stop forgets what is in memory. An app can call disable() on each page of a visitor who said
  // no, so events that wait there without ever having had an ID are kept.
  private stop(): void {
    if (!this.enabled) return;
    this.enabled = false;
    this.each((sender) => sender.discard());
    for (const queue of this.queues.values()) queue.forbid();
  }

  private each(run: (sender: StoredEventSender) => void): void {
    for (const queue of this.queues.values()) for (const sender of queue.senders) run(sender);
  }

  // listen starts when a provider uses the store. It doesn't store anything itself.
  private listen(): void {
    if (this.listening) return;
    this.listening = true;
    const leave = (): void => this.each((sender) => sender.leave(navigator.onLine !== false));
    const resume = (): void => this.each((sender) => sender.resume());
    // Phones often close a page without a pagehide, after it was hidden.
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'hidden') leave();
      else resume();
    });
    window.addEventListener('pagehide', leave);
    window.addEventListener('online', resume);
  }
}

class DeviceHook extends UnimplementedHook {
  constructor(private readonly device: BrowserDevice) {
    super();
  }

  override async before(hc: HookContext): Promise<EventEnvelope | null> {
    const sessionId = this.device.touchSession();
    if (sessionId === undefined) return null;
    const event = hc.message as EventEnvelope;
    return {
      ...event,
      context: {
        ...event.context,
        anonymousId: event.context.anonymousId || this.device.anonymousId,
        attributes: { session_id: sessionId, ...event.context.attributes },
      },
    };
  }
}

function randomUUID(): string {
  // Pages without HTTPS don't have crypto.randomUUID.
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6]! & 0x0f) | 0x40;
  bytes[8] = (bytes[8]! & 0x3f) | 0x80;
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
  return hex.replace(/^(.{8})(.{4})(.{4})(.{4})(.{12})$/, '$1-$2-$3-$4-$5');
}
