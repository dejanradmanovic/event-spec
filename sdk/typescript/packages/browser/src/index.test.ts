import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Client, setGlobalContext } from '@event-spec/api';
import type { EventSpecConfig } from '@event-spec/provider-event-spec';
import { EventSpecProvider } from '@event-spec/provider-event-spec';
import { BrowserDevice, type BrowserDeviceOptions } from './index';

const MINUTE = 60_000;
const DAY = 24 * 60 * MINUTE;

// FakeStorage is a localStorage that several pages can share.
class FakeStorage {
  readonly items = new Map<string, string>();
  room = Infinity;
  get length(): number {
    return this.items.size;
  }
  key(i: number): string | null {
    return [...this.items.keys()][i] ?? null;
  }
  getItem(key: string): string | null {
    return this.items.get(key) ?? null;
  }
  setItem(key: string, value: string): void {
    if (value.length > this.room) throw new DOMException('full', 'QuotaExceededError');
    this.items.set(key, value);
  }
  removeItem(key: string): void {
    this.items.delete(key);
  }
}

interface Sent {
  message_id: string;
  event_name: string;
  timestamp: string;
  context: { anonymous_id?: string; user_id?: string; attributes?: Record<string, unknown> };
}

let storage: FakeStorage;
let win: EventTarget;
let doc: EventTarget & { visibilityState: string };
let status: number | 'offline' | 'hangs';
let requests: { path: string; keepalive: boolean; events: Sent[] }[];
let arrived: Sent[];

function openPage(): void {
  win = new EventTarget();
  doc = Object.assign(new EventTarget(), { visibilityState: 'visible' });
  vi.stubGlobal('window', win);
  vi.stubGlobal('document', doc);
  vi.stubGlobal('navigator', { onLine: true });
}

beforeEach(() => {
  vi.useFakeTimers({ now: new Date('2026-06-01T12:00:00Z') });
  storage = new FakeStorage();
  vi.stubGlobal('localStorage', storage);
  openPage();
  status = 202;
  requests = [];
  arrived = [];
  vi.stubGlobal('fetch', async (url: string, init: RequestInit) => {
    const events = (JSON.parse(init.body as string) as { events?: Sent[] }).events ?? [];
    requests.push({ path: new URL(url).pathname, keepalive: init.keepalive === true, events });
    if (status === 'offline') throw new TypeError('Failed to fetch');
    if (status === 'hangs') return new Promise(() => {});
    if (status < 300) arrived.push(...events);
    return new Response(null, { status });
  });
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  setGlobalContext({});
});

function setup(options: BrowserDeviceOptions = {}, config: Partial<EventSpecConfig> = {}) {
  const device = new BrowserDevice(options);
  const provider = new EventSpecProvider({
    baseURL: 'https://events.example.com',
    apiKey: 'key',
    source: 'web',
    retryConfig: { maxRetries: 0 },
    eventStore: device.eventStore(),
    ...config,
  });
  const client = new Client({ providers: [provider], hooks: [device.hook] });
  return { device, provider, client };
}

const settle = () => vi.advanceTimersByTimeAsync(0);
const names = (events: Sent[]) => events.map((event) => event.event_name);
const hide = () => {
  doc.visibilityState = 'hidden';
  doc.dispatchEvent(new Event('visibilitychange'));
};

describe('IDs', () => {
  it('stores nothing and makes no ID before enable()', async () => {
    const { device, client } = setup();
    status = 'offline';
    await client.track({ name: 'A' });
    await client.flush().catch(() => {});
    hide();
    win.dispatchEvent(new Event('pagehide'));
    await settle();
    device.reset();
    expect(storage.items.size).toBe(0);
    expect(device.anonymousId).toBeUndefined();
    expect(device.sessionId).toBeUndefined();
    expect(requests[0]!.events[0]!.context).toEqual({});
  });

  it('keeps the anonymous ID over a reload, and makes another one after reset()', async () => {
    const first = setup();
    first.device.enable();
    await first.client.track({ name: 'A' });
    const id = first.device.anonymousId!;
    expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);

    openPage();
    const second = setup();
    second.device.enable();
    expect(second.device.anonymousId).toBe(id);
    second.device.reset();
    await second.client.track({ name: 'B' });
    await second.client.flush();
    expect(arrived[0]!.context.anonymous_id).toBe(second.device.anonymousId);
    expect(second.device.anonymousId).not.toBe(id);
  });

  it('makes a valid UUID on a page without crypto.randomUUID', () => {
    const real = globalThis.crypto;
    vi.stubGlobal('crypto', {
      getRandomValues: (a: Uint8Array<ArrayBuffer>) => real.getRandomValues(a),
    });
    const { device } = setup();
    device.enable();
    expect(device.anonymousId).toMatch(
      /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
    );
  });

  it("keeps the app's own IDs and attributes", async () => {
    const { device, client } = setup();
    device.enable();
    setGlobalContext({ anonymousId: 'mine', attributes: { session_id: 's1', locale: 'en' } });
    await client.track({ name: 'A' });
    await client.flush();
    expect(arrived[0]!.context).toEqual({
      anonymous_id: 'mine',
      attributes: { session_id: 's1', locale: 'en' },
    });
  });

  it('starts a new session after 30 minutes without an event', async () => {
    const { device, client } = setup();
    device.enable();
    const sessions: unknown[] = [];
    for (const wait of [0, 29, 29, 30]) {
      await vi.advanceTimersByTimeAsync(wait * MINUTE);
      await client.track({ name: 'A' });
      await client.flush();
      sessions.push(arrived[arrived.length - 1]!.context.attributes!['session_id']);
    }
    expect(sessions[1]).toBe(sessions[0]);
    expect(sessions[2]).toBe(sessions[0]);
    expect(sessions[3]).not.toBe(sessions[0]);
    expect(device.sessionId).toBe(sessions[3]);
    await vi.advanceTimersByTimeAsync(31 * MINUTE);
    expect(device.sessionId).toBeUndefined();
  });

  it('takes the session timeout from the options, and goes on after a reload', async () => {
    const first = setup({ sessionTimeoutMs: 1000 });
    first.device.enable();
    await first.client.track({ name: 'A' });
    const session = first.device.sessionId;
    const second = setup({ sessionTimeoutMs: 1000 });
    second.device.enable();
    expect(second.device.sessionId).toBe(session);
    await vi.advanceTimersByTimeAsync(1000);
    expect(second.device.sessionId).toBeUndefined();
  });
});

describe('events that cannot be sent', () => {
  it('arrive once when the network is back, with their time and ID', async () => {
    const { device, client } = setup();
    device.enable();
    status = 'offline';
    await client.track({ name: 'A' });
    await vi.advanceTimersByTimeAsync(10_000);
    const { message_id, timestamp } = requests[0]!.events[0]!;
    expect(timestamp).toBe('2026-06-01T12:00:00.000Z');
    await vi.advanceTimersByTimeAsync(60 * MINUTE);

    status = 202;
    win.dispatchEvent(new Event('online'));
    await settle();
    expect(arrived).toHaveLength(1);
    expect(arrived[0]).toMatchObject({ message_id, timestamp, event_name: 'A' });
    await vi.advanceTimersByTimeAsync(60 * MINUTE);
    expect(arrived).toHaveLength(1);
  });

  it('arrive after a reload', async () => {
    const first = setup();
    first.device.enable();
    status = 'offline';
    await first.client.track({ name: 'A' });
    await first.client.flush().catch(() => {});
    await first.client.track({ name: 'B' });
    win.dispatchEvent(new Event('pagehide'));
    await settle();

    vi.clearAllTimers();
    openPage();
    status = 202;
    const second = setup();
    expect(arrived).toHaveLength(0);
    second.device.enable();
    await settle();
    expect(names(arrived)).toEqual(['A', 'B']);
    expect(storage.items.size).toBe(2); // the anonymous ID and the session
  });

  it('are sent by a provider that is made after enable()', async () => {
    const first = setup();
    first.device.enable();
    status = 'offline';
    await first.client.track({ name: 'A' });
    await first.client.flush().catch(() => {});
    vi.clearAllTimers();
    status = 202;
    const device = new BrowserDevice();
    device.enable();
    new EventSpecProvider({
      baseURL: 'https://x.example',
      apiKey: 'k',
      source: 's',
      eventStore: device.eventStore(),
    });
    await settle();
    expect(names(arrived)).toEqual(['A']);
  });

  it('are tried again less and less often, and with the next event that arrives', async () => {
    const { device, client } = setup();
    device.enable();
    status = 503;
    await client.track({ name: 'A' });
    await vi.advanceTimersByTimeAsync(60 * MINUTE);
    // After 10, 20, 40, 80, 160 and then every 300 seconds.
    expect(requests.length).toBeGreaterThan(10);
    expect(requests.length).toBeLessThan(20);
    status = 202;
    await client.track({ name: 'B' });
    await vi.advanceTimersByTimeAsync(10_000);
    expect(names(arrived)).toEqual(['B', 'A']);
  });

  it('are not kept when the server refuses them', async () => {
    const { device, client } = setup();
    device.enable();
    status = 401;
    await client.track({ name: 'A' });
    await expect(client.flush()).rejects.toThrow('401');
    status = 202;
    await client.flush();
    expect(arrived).toHaveLength(0);
  });

  it('are kept up to a number and an age', async () => {
    const { device, client } = setup({ maxStoredEvents: 3, maxStoredAgeMs: DAY });
    device.enable();
    status = 'offline';
    for (const name of ['A', 'B', 'C', 'D']) {
      await client.track({ name });
      await vi.advanceTimersByTimeAsync(10_000);
    }
    const store = device.eventStore()!;
    expect(store.list().map((e) => (JSON.parse(e.json) as Sent).event_name)).toEqual([
      'B',
      'C',
      'D',
    ]);
    vi.setSystemTime(Date.now() + DAY - 25_000);
    expect(store.list()).toHaveLength(2);
  });

  it('move from memory to storage with enable()', async () => {
    const { device, client } = setup();
    status = 'offline';
    await client.track({ name: 'A' });
    await client.flush().catch(() => {});
    expect(storage.items.size).toBe(0);
    device.enable();
    expect([...storage.items.keys()][0]).toMatch(/^event-spec\.queue\.default:/);
  });

  it('are sent by one tab at a time', async () => {
    let held = false;
    vi.stubGlobal('navigator', {
      onLine: true,
      locks: {
        request: async (_: string, __: unknown, run: (lock: unknown) => Promise<void>) => {
          if (held) return run(null);
          held = true;
          await run({}).finally(() => (held = false));
        },
      },
    });
    const tabs = [setup(), setup()];
    for (const tab of tabs) tab.device.enable();
    status = 'offline';
    await tabs[0]!.client.track({ name: 'A' });
    await tabs[0]!.client.flush().catch(() => {});
    status = 202;
    win.dispatchEvent(new Event('online'));
    await vi.advanceTimersByTimeAsync(MINUTE);
    expect(names(arrived)).toEqual(['A']);
  });

  it('stay apart for two providers', async () => {
    const device = new BrowserDevice();
    const a = device.eventStore('a')!;
    const b = device.eventStore('a.b')!;
    device.enable();
    a.add([{ id: '1', time: Date.now(), json: '{}' }]);
    expect(a.list()).toHaveLength(1);
    expect(b.list()).toHaveLength(0);
    expect(device.eventStore('a')).toBe(a);
  });
});

describe('leaving the page', () => {
  it('sends the queue in a request that outlives the page, once', async () => {
    const { device, client } = setup();
    device.enable();
    await client.track({ name: 'A' });
    hide();
    win.dispatchEvent(new Event('pagehide'));
    expect(requests).toMatchObject([{ path: '/v1/batch', keepalive: true }]);
    await settle();
    expect(names(arrived)).toEqual(['A']);
    expect(device.eventStore()!.list()).toHaveLength(0);
  });

  it('works before enable() too, without storing anything', async () => {
    const { client } = setup();
    await client.track({ name: 'A' });
    hide();
    await settle();
    expect(names(arrived)).toEqual(['A']);
    expect(storage.items.size).toBe(0);
  });

  it('stores what does not fit into the request', async () => {
    const { device, client } = setup();
    device.enable();
    const text = 'x'.repeat(25_000);
    for (const name of ['A', 'B', 'C']) await client.track({ name, properties: { text } });
    hide();
    expect(names(requests[0]!.events)).toEqual(['A', 'B']);
    expect(device.eventStore()!.list()).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(names(arrived)).toEqual(['A', 'B', 'C']);
  });

  it('stores a batch that the browser may cut off, and removes it when it arrives', async () => {
    const { device, client } = setup();
    device.enable();
    status = 'hangs';
    await client.track({ name: 'A' });
    await vi.advanceTimersByTimeAsync(10_000);
    hide();
    expect(device.eventStore()!.list()).toHaveLength(1);
  });

  it('stores everything without a network', async () => {
    const { device, client } = setup();
    device.enable();
    vi.stubGlobal('navigator', { onLine: false });
    await client.track({ name: 'A' });
    hide();
    expect(requests).toHaveLength(0);
    expect(device.eventStore()!.list()).toHaveLength(1);
  });

  it('stores the events when the request fails and the page is still there', async () => {
    const { device, client } = setup();
    device.enable();
    await client.track({ name: 'A' });
    status = 'offline';
    hide();
    await settle();
    expect(device.eventStore()!.list()).toHaveLength(1);
    status = 202;
    doc.visibilityState = 'visible';
    doc.dispatchEvent(new Event('visibilitychange'));
    await settle();
    expect(names(arrived)).toEqual(['A']);
  });
});

describe('disable()', () => {
  it('deletes everything, and the events that wait', async () => {
    const { device, client } = setup();
    storage.setItem('the-app', 'keeps this');
    device.enable();
    status = 'offline';
    await client.track({ name: 'A' });
    await client.flush().catch(() => {});
    await client.track({ name: 'B' });
    device.disable();
    expect([...storage.items.keys()]).toEqual(['the-app']);
    expect(device.anonymousId).toBeUndefined();
    status = 202;
    await client.track({ name: 'C' });
    await client.flush();
    expect(arrived).toMatchObject([{ event_name: 'C', context: {} }]);
    expect([...storage.items.keys()]).toEqual(['the-app']);
  });

  it('forgets a batch that fails after it', async () => {
    const { device, client } = setup();
    device.enable();
    let fail = (): void => {};
    vi.stubGlobal('fetch', () => new Promise((_, no) => (fail = () => no(new TypeError('x')))));
    await client.track({ name: 'A' });
    const flushed = client.flush().catch(() => {});
    device.disable();
    fail();
    await flushed;
    expect(device.eventStore()!.list()).toHaveLength(0);
  });

  it('deletes what an earlier visit stored, and keeps events that never had an ID', async () => {
    const first = setup();
    first.device.enable();
    await first.client.track({ name: 'A' });
    await first.client.flush();
    const second = setup();
    await second.client.track({ name: 'B' });
    second.device.disable();
    expect(storage.items.size).toBe(0);
    await second.client.flush();
    expect(names(arrived)).toEqual(['A', 'B']);
  });

  it('stops the other tabs', async () => {
    const { device } = setup();
    device.enable();
    expect(device.anonymousId).toBeDefined();
    storage.items.clear(); // as the other tab did
    win.dispatchEvent(
      Object.assign(new Event('storage'), { key: 'event-spec.disabled', newValue: '1' }),
    );
    expect(device.anonymousId).toBeUndefined();
    expect(storage.items.size).toBe(0);
  });
});

describe('storage that does not work', () => {
  const check = async (): Promise<void> => {
    const { device, client } = setup();
    device.enable();
    const id = device.anonymousId;
    expect(id).toBeDefined();
    expect(device.anonymousId).toBe(id);
    status = 'offline';
    await client.track({ name: 'A' });
    await client.flush().catch(() => {});
    await client.track({ name: 'B' });
    status = 202;
    hide(); // tries, as nothing could be stored
    await settle();
    await vi.advanceTimersByTimeAsync(20_000);
    expect(names(arrived).sort()).toEqual(['A', 'B']);
    expect(arrived[0]!.context.anonymous_id).toBe(id);
    device.reset();
    expect(device.anonymousId).not.toBe(id);
    device.disable();
  };

  it('is full', async () => {
    storage.room = 0;
    await check();
  });

  it('is blocked', async () => {
    Object.defineProperty(globalThis, 'localStorage', {
      configurable: true,
      get() {
        throw new DOMException('blocked', 'SecurityError');
      },
    });
    await check();
  });
});

describe('on a server', () => {
  it('does nothing, even if there is a localStorage', async () => {
    vi.stubGlobal('window', undefined);
    vi.stubGlobal('document', undefined);
    const { device, client } = setup();
    expect(device.eventStore()).toBeUndefined();
    device.enable();
    device.reset();
    await client.track({ name: 'A' });
    await client.flush();
    device.disable();
    expect(arrived[0]!.context).toEqual({});
    expect(device.anonymousId).toBeUndefined();
    expect(storage.items.size).toBe(0);
  });
});
