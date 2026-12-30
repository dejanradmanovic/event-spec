import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { EventSpecProvider } from './index';
import type {
  TrackMessage,
  IdentifyMessage,
  GroupMessage,
  PageMessage,
  AliasMessage,
} from '@event-spec/api';

const BASE_URL = 'https://events.example.com';
const API_KEY = 'test-key';
const SOURCE = 'test-source';

function makeProvider(overrides: Partial<ConstructorParameters<typeof EventSpecProvider>[0]> = {}) {
  return new EventSpecProvider({
    baseURL: BASE_URL,
    apiKey: API_KEY,
    source: SOURCE,
    retryConfig: { maxRetries: 0 },
    ...overrides,
  });
}

const baseTrack: TrackMessage = {
  messageId: 'msg-1',
  timestamp: new Date(1000),
  eventName: 'Button Clicked',
  properties: { label: 'signup' },
  userId: 'u1',
  anonymousId: 'a1',
  context: {},
};

const baseIdentify: IdentifyMessage = {
  messageId: 'msg-2',
  timestamp: new Date(2000),
  userId: 'u1',
  anonymousId: 'a1',
  traits: { email: 'a@b.com' },
  context: {},
};

const baseGroup: GroupMessage = {
  messageId: 'msg-3',
  timestamp: new Date(3000),
  userId: 'u1',
  anonymousId: 'a1',
  groupId: 'org-1',
  traits: { plan: 'pro' },
  context: {},
};

const basePage: PageMessage = {
  messageId: 'msg-5',
  timestamp: new Date(5000),
  userId: 'u1',
  anonymousId: 'a1',
  name: '/home',
  properties: { title: 'Home' },
  context: {},
};

const baseAlias: AliasMessage = {
  messageId: 'msg-4',
  timestamp: new Date(4000),
  userId: 'new-user',
  previousId: 'old-anon',
  context: {},
};

// The tests name the fields they look at; a missing one fails the comparison.
interface SentEvent extends Record<string, unknown> {
  message_id: string;
  context: Record<string, unknown> & { attributes: Record<string, unknown> };
}
const bodyOf = (call: unknown[]) =>
  JSON.parse((call as [string, RequestInit])[1].body as string) as {
    source: string;
    events: SentEvent[];
  };

describe('EventSpecProvider', () => {
  let mockFetch: ReturnType<typeof vi.fn>;

  // sentEvent flushes p and returns the one event it sent, checking the request around it.
  async function sentEvent(p: EventSpecProvider, type: string): Promise<SentEvent> {
    expect(mockFetch).not.toHaveBeenCalled();
    await p.flush();
    expect(mockFetch.mock.calls.map((c) => c[0])).toEqual([
      `${BASE_URL}/v1/batch`,
      `${BASE_URL}/v1/flush`,
    ]);
    const body = bodyOf(mockFetch.mock.calls[0]!);
    expect(body.source).toBe(SOURCE);
    expect(body.events).toHaveLength(1);
    const event = body.events[0]!;
    expect(event.type).toBe(type);
    expect(event).not.toHaveProperty('source');
    return event;
  }

  beforeEach(() => {
    mockFetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({}) } as Response);
    vi.stubGlobal('fetch', mockFetch);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  // ── metadata ──────────────────────────────────────────────────────────────

  it('metadata returns event-spec name and all five capabilities', () => {
    const p = makeProvider();
    const meta = p.metadata();
    expect(meta.name).toBe('event-spec');
    expect(meta.version).toBeTruthy();
    expect(meta.capabilities).toEqual({
      track: true,
      identify: true,
      group: true,
      page: true,
      alias: true,
    });
  });

  it('hooks returns empty array', () => {
    expect(makeProvider().hooks()).toEqual([]);
  });

  // ── track ─────────────────────────────────────────────────────────────────

  it('track sends an event with identity in context', async () => {
    const p = makeProvider();
    await p.track(baseTrack);

    const body = await sentEvent(p, 'track');
    expect(body.event_name).toBe('Button Clicked');
    expect(body.context.user_id).toBe('u1');
    expect(body.context.anonymous_id).toBe('a1');
    expect(body.properties).toEqual({ label: 'signup' });
  });

  // ── identify ──────────────────────────────────────────────────────────────

  it('identify sends an event with user_id top-level and anonymous_id in context', async () => {
    const p = makeProvider();
    await p.identify(baseIdentify);

    const body = await sentEvent(p, 'identify');
    expect(body.user_id).toBe('u1');
    expect(body.traits).toEqual({ email: 'a@b.com' });
    // anonymous_id must be in context, not at the top level.
    expect(body.anonymous_id).toBeUndefined();
    expect(body.context.anonymous_id).toBe('a1');
  });

  // ── group ─────────────────────────────────────────────────────────────────

  it('group sends an event with group_id and identity in context', async () => {
    const p = makeProvider();
    await p.group(baseGroup);

    const body = await sentEvent(p, 'group');
    expect(body.group_id).toBe('org-1');
    // user_id and anonymous_id must be in context, not at the top level.
    expect(body.user_id).toBeUndefined();
    expect(body.anonymous_id).toBeUndefined();
    expect(body.context.user_id).toBe('u1');
    expect(body.context.anonymous_id).toBe('a1');
  });

  // ── page ──────────────────────────────────────────────────────────────────

  it('page sends an event with name and identity in context', async () => {
    const p = makeProvider();
    await p.page(basePage);

    const body = await sentEvent(p, 'page');
    expect(body.name).toBe('/home');
    // user_id and anonymous_id must be in context, not at the top level.
    expect(body.user_id).toBeUndefined();
    expect(body.anonymous_id).toBeUndefined();
    expect(body.context.user_id).toBe('u1');
    expect(body.context.anonymous_id).toBe('a1');
  });

  // ── alias ─────────────────────────────────────────────────────────────────

  it('alias sends an event with previous_id', async () => {
    const p = makeProvider();
    await p.alias(baseAlias);

    const body = await sentEvent(p, 'alias');
    expect(body.user_id).toBe('new-user');
    expect(body.previous_id).toBe('old-anon');
  });

  // ── flush ─────────────────────────────────────────────────────────────────

  it('flush POSTs to /v1/flush with source', async () => {
    const p = makeProvider();
    await p.flush();

    expect(mockFetch).toHaveBeenCalledWith(
      `${BASE_URL}/v1/flush`,
      expect.objectContaining({ method: 'POST' }),
    );
    const body = JSON.parse((mockFetch.mock.calls[0] as [string, RequestInit])[1].body as string);
    expect(body.source).toBe(SOURCE);
  });

  // ── shutdown ──────────────────────────────────────────────────────────────

  it('shutdown calls flush then throws on subsequent calls', async () => {
    const p = makeProvider();
    await p.shutdown();

    // flush was sent
    const body = JSON.parse((mockFetch.mock.calls[0] as [string, RequestInit])[1].body as string);
    expect(body.source).toBe(SOURCE);

    // subsequent calls throw
    await expect(p.track(baseTrack)).rejects.toThrow('shut down');
    await expect(p.flush()).rejects.toThrow('shut down');
    await expect(p.shutdown()).rejects.toThrow('shut down');
  });

  // ── auth header on every request ─────────────────────────────────────────

  it('all call types include Authorization: Bearer header', async () => {
    const p = makeProvider();
    await p.track(baseTrack);
    await p.identify(baseIdentify);
    await p.group(baseGroup);
    await p.page(basePage);
    await p.alias(baseAlias);
    await p.flush();

    for (const call of mockFetch.mock.calls as [string, RequestInit][]) {
      expect(call[1].headers).toEqual(
        expect.objectContaining({ Authorization: `Bearer ${API_KEY}` }),
      );
    }
  });

  // ── context attributes ────────────────────────────────────────────────────

  it('track forwards user_agent and ip_address into context.attributes', async () => {
    const p = makeProvider();
    await p.track({
      ...baseTrack,
      context: { userAgent: 'TestBot/1.0', ipAddress: '1.2.3.4', extra: { session_id: 'sess-1' } },
    });

    const body = await sentEvent(p, 'track');
    expect(body.context.attributes.user_agent).toBe('TestBot/1.0');
    expect(body.context.attributes.ip_address).toBe('1.2.3.4');
    expect(body.context.attributes.session_id).toBe('sess-1');
  });

  // ── proxy rewriting ───────────────────────────────────────────────────────

  it('reverse_proxy rewrites the host to the proxy URL', async () => {
    const p = makeProvider({
      baseURL: 'https://events.example.com',
      proxyUrl: 'https://proxy.internal',
      proxyMode: 'reverse_proxy',
    });
    await p.track(baseTrack);
    await p.flush();

    const calledURL = (mockFetch.mock.calls[0] as [string])[0];
    expect(calledURL).toMatch(/^https:\/\/proxy\.internal/);
    expect(calledURL).toContain('/v1/batch');
  });

  // ── error propagation ─────────────────────────────────────────────────────

  it('propagates non-ok HTTP responses as errors', async () => {
    mockFetch.mockResolvedValue({ ok: false, status: 400 } as Response);
    const p = makeProvider();
    await p.track(baseTrack);
    await expect(p.flush()).rejects.toThrow('400');
    expect(mockFetch).toHaveBeenCalledTimes(1); // no /v1/flush after a failure
  });

  it('sends requests through config.fetch instead of the global fetch', async () => {
    const globalFetch = vi.fn().mockResolvedValue({ ok: true } as Response);
    vi.stubGlobal('fetch', globalFetch);
    const custom = vi.fn<typeof fetch>().mockResolvedValue({ ok: true } as Response);
    const p = new EventSpecProvider({
      baseURL: 'https://events.example.com',
      apiKey: 'secret',
      source: 'test-app',
      retryConfig: { maxRetries: 0 },
      fetch: custom,
    });
    await p.identify(baseIdentify);
    await p.flush();
    expect(custom).toHaveBeenCalledTimes(2);
    expect(custom.mock.calls[0][0]).toBe('https://events.example.com/v1/batch');
    expect(globalFetch).not.toHaveBeenCalled();
  });

  // ── batches ───────────────────────────────────────────────────────────────

  // batches answers each batch with the status answer picks, and returns the message IDs of
  // the batches sent.
  function batches(answer: (ids: string[]) => number = () => 202): string[][] {
    const sent: string[][] = [];
    mockFetch.mockImplementation(async (url: string, init: RequestInit) => {
      if (!url.endsWith('/v1/batch')) return new Response(null, { status: 202 });
      const ids = bodyOf([url, init]).events.map((e) => e.message_id);
      sent.push(ids);
      return new Response(null, { status: answer(ids) });
    });
    return sent;
  }
  const track = (p: EventSpecProvider, messageId: string, properties = {}) =>
    p.track({ ...baseTrack, messageId, properties });

  it('keeps the order of different calls', async () => {
    const sent = batches();
    const p = makeProvider();
    await track(p, '1');
    await p.identify({ ...baseIdentify, messageId: '2' });
    await p.group({ ...baseGroup, messageId: '3' });
    await p.page({ ...basePage, messageId: '4' });
    await p.alias({ ...baseAlias, messageId: '5' });
    await p.shutdown();
    expect(sent).toEqual([['1', '2', '3', '4', '5']]);
  });

  it('sends a full batch without a flush', async () => {
    const sent = batches();
    const p = makeProvider({ batchSize: 2 });
    await track(p, '1');
    expect(sent).toEqual([]);
    await track(p, '2');
    await vi.waitFor(() => expect(sent).toEqual([['1', '2']]));
    await p.shutdown();
  });

  it('flush waits for a batch that is already on its way', async () => {
    let finished = false;
    mockFetch.mockImplementation(async (url: string) => {
      if (url.endsWith('/v1/batch')) {
        await new Promise((resolve) => setTimeout(resolve, 20));
        finished = true;
      }
      return new Response(null, { status: 202 });
    });
    const p = makeProvider({ batchSize: 1 });
    await track(p, '1');
    await p.flush();
    expect(finished).toBe(true);
    await p.shutdown();
  });

  it('splits a batch by bytes', async () => {
    const sent = batches();
    const p = makeProvider();
    // é is one character and two bytes.
    for (const id of ['1', '2', '3']) await track(p, id, { text: 'é'.repeat(200_000) });
    await p.shutdown();
    expect(sent).toEqual([['1', '2'], ['3']]);
  });

  it.each([400, 413])('sends a batch refused with %i again in halves', async (status) => {
    const sent = batches((ids) => (ids.includes('3') ? status : 202));
    const p = makeProvider({ retryConfig: { maxRetries: 2, initialBackoffMs: 1 } });
    for (const id of ['1', '2', '3', '4']) await track(p, id);
    await expect(p.flush()).rejects.toThrow(String(status));
    expect(sent).toEqual([['1', '2', '3', '4'], ['1', '2'], ['3', '4'], ['3'], ['4']]);
    await p.shutdown();
  });

  it('does not split or retry a batch refused for another reason', async () => {
    const sent = batches(() => 401);
    const p = makeProvider({ retryConfig: { maxRetries: 2, initialBackoffMs: 1 } });
    await track(p, '1');
    await track(p, '2');
    await expect(p.shutdown()).rejects.toThrow('401');
    expect(sent).toEqual([['1', '2']]);
  });

  it('retries a server error with the same events', async () => {
    let calls = 0;
    const sent = batches(() => (++calls === 1 ? 503 : 202));
    const p = makeProvider({ retryConfig: { maxRetries: 2, initialBackoffMs: 1 } });
    await track(p, '1');
    await p.shutdown();
    expect(sent).toEqual([['1'], ['1']]);
  });

  it('shutdown sends the batches after one that fails', async () => {
    const sent = batches((ids) => (ids.includes('1') ? 401 : 202));
    // Too few for a full batch, so all of them are left for the shutdown.
    const p = makeProvider();
    for (const id of ['1', '2', '3']) await track(p, id, { text: 'x'.repeat(500_000) });
    await expect(p.shutdown()).rejects.toThrow('401');
    expect(sent).toEqual([['1'], ['2'], ['3']]);
  });
});
