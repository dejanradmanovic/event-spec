import { type AnalyticsContext, merge } from './context';
import type { Logger } from './validate';
import {
  EventDroppedError,
  HookChain,
  type Hook,
  type HookContext,
  type HookHints,
  type EventEnvelope,
} from './hooks';
import type {
  Provider,
  MessageContext,
  TrackMessage,
  IdentifyMessage,
  GroupMessage,
  PageMessage,
  AliasMessage,
} from './provider';

// Global state — shared across all Client instances (level-1 context chain).
let _globalContext: AnalyticsContext = {};
let _globalHooks: Hook[] = [];
let _globalClient: Client | null = null;

function getGlobalContext(): AnalyticsContext {
  return {
    ..._globalContext,
    attributes: _globalContext.attributes ? { ..._globalContext.attributes } : undefined,
  };
}

function getGlobalHooks(): Hook[] {
  return [..._globalHooks];
}

export type DeliveryState = 'accepted' | 'delivered' | 'failed' | 'dropped';

export interface ProviderResult {
  providerName: string;
  state: DeliveryState;
  error?: Error;
  latencyMs: number;
}

export interface DispatchResult {
  success: ProviderResult[];
  failed: ProviderResult[];
  partialSuccess: boolean;
  /**
   * True when a `before` hook dropped the event by throwing an `EventDroppedError`: no
   * provider was called, and the call resolved instead of rejecting.
   */
  dropped: boolean;
  /** The drop's reason when `dropped`, otherwise `''`. */
  dropReason: string;
}

export interface Event {
  name: string;
  properties?: Record<string, unknown>;
  status?: string;
}

export interface TrackOptions {
  contextOverride?: AnalyticsContext;
  hints?: HookHints;
  /** When true, the event is silently dropped without dispatch. Used by generated draft-event wrappers. */
  noop?: boolean;
  /**
   * The event's lifecycle status, for a call with no `Event` to carry it: `identify`, `group`,
   * `page` and `alias`. A `'draft'` call is dropped unless the client has `allowDraft`, as a
   * draft `track` is. Generated wrappers for draft identify, group, page and alias events set
   * it; `track` takes the status from `Event.status`.
   */
  status?: string;
  /**
   * Send the call only to the providers with these destination names: the name given to
   * `addNamedProvider` or `namedProviders`, or else the provider's type name,
   * `metadata().name`. Missing or empty: every provider. Generated wrappers set it from the
   * event spec's `destinations`.
   */
  destinations?: string[];
  /**
   * Attach only these context attributes to the call: the merged context's other attributes
   * are dropped before hooks and providers see it. The context's `userId` and `anonymousId`
   * are always kept. Missing or empty: every attribute. Generated wrappers set it from the
   * event spec's `context_properties`.
   */
  contextProperties?: string[];
  /**
   * How a property that is also a context attribute is resolved, for the properties every
   * provider gets: `'event_wins'` (the default) keeps the event's value, `'context_wins'` takes
   * the context's, and `'merge'` merges two objects key by key, recursively, the event's values
   * winning on conflicts (when either value isn't an object, the event's wins). Hooks see the
   * event's own properties. Generated wrappers set it from the event spec's `property_priority`.
   */
  propertyPriority?: PropertyPriority;
  /**
   * Renames the event name and properties per destination, keyed by destination name or by
   * provider type name, `metadata().name`. A provider takes the override under its destination
   * name when there is one, else the one under its type name; with neither it gets the call
   * unchanged. Hooks see the spec's own names. Generated wrappers set it from the event spec's
   * `provider_overrides`.
   */
  providerOverrides?: Record<string, ProviderOverride>;
}

export type PropertyPriority = 'event_wins' | 'context_wins' | 'merge';

/**
 * What one destination gets under other names. `eventName`, when set, replaces a track call's
 * event name. `propertyMap` renames the properties (or traits) the provider gets, from the name
 * the event spec declares to the provider's name; a property it doesn't list keeps its name.
 * A `propertyMap` key with a dot is a path into an object property, such as
 * `shipping_address.city`: that field moves to a top-level property of the new name, and an
 * object the move leaves empty is removed.
 */
export interface ProviderOverride {
  eventName?: string;
  propertyMap?: Record<string, string>;
}

export interface TransactionContext {
  userId?: string;
  anonymousId?: string;
  attributes?: Record<string, unknown>;
}

export interface ClientOptions {
  /** Providers matched against an event's destinations by their type name, `metadata().name`. */
  providers?: Provider[];
  /** Providers keyed by destination name, which an event's destinations match instead of the type name. */
  namedProviders?: Record<string, Provider>;
  context?: AnalyticsContext;
  hooks?: Hook[];
  allowDraft?: boolean;
  /**
   * Where the client warns, for example about an event's destination that no provider is
   * registered under. Defaults to `console`.
   */
  logger?: Logger;
}

type ProviderFn = (p: Provider, msgId: string, ts: Date, env: EventEnvelope) => Promise<void>;

// A provider and the destination name it was registered under, if any.
interface Registered {
  provider: Provider;
  name?: string;
}

export class Client {
  private providers: Registered[];
  private clientCtx: AnalyticsContext;
  private readonly clientHooks: Hook[];
  private readonly allowDraft: boolean;
  private readonly logger: Logger;
  // The destination names this client has warned about; shared with its transactions.
  private warned = new Set<string>();
  private txCtx: TransactionContext | undefined;

  constructor(opts: ClientOptions = {}) {
    this.providers = (opts.providers ?? []).map((provider) => ({ provider }));
    for (const [name, provider] of Object.entries(opts.namedProviders ?? {})) {
      this.providers.push({ provider, name });
    }
    this.clientCtx = opts.context ?? {};
    this.clientHooks = opts.hooks ? [...opts.hooks] : [];
    this.allowDraft = opts.allowDraft ?? false;
    this.logger = opts.logger ?? console;
  }

  setProviders(...providers: Provider[]): void {
    this.providers = providers.map((provider) => ({ provider }));
  }

  addProvider(...providers: Provider[]): void {
    this.providers = [...this.providers, ...providers.map((provider) => ({ provider }))];
  }

  /**
   * Adds a provider under a destination name. An event whose spec lists destinations is sent
   * only to the providers named in it, so two providers of the same type can be told apart.
   */
  addNamedProvider(name: string, provider: Provider): void {
    this.providers = [...this.providers, { provider, name }];
  }

  setContext(ctx: AnalyticsContext): void {
    this.clientCtx = ctx;
  }

  // withTransaction returns a shallow-cloned Client with txCtx bound at level 2.
  withTransaction(tx: TransactionContext): Client {
    const clone = new Client({
      context: this.clientCtx,
      hooks: this.clientHooks,
      allowDraft: this.allowDraft,
      logger: this.logger,
    });
    clone.providers = this.providers;
    clone.warned = this.warned;
    clone.txCtx = tx;
    return clone;
  }

  async track(event: Event, opts?: TrackOptions): Promise<void> {
    await this.trackDetailed(event, opts);
  }

  async trackDetailed(event: Event, opts?: TrackOptions): Promise<DispatchResult> {
    return this.dispatchAll(
      'track',
      event.name,
      event.status,
      event.properties ?? {},
      opts,
      async (p, msgId, ts, env) => {
        const msg: TrackMessage = {
          messageId: msgId,
          timestamp: ts,
          eventName: env.eventName,
          properties: env.properties,
          userId: env.context.userId ?? '',
          anonymousId: env.context.anonymousId ?? '',
          context: buildMessageContext(env.context),
        };
        await p.track(msg);
      },
    );
  }

  async identify(
    userId: string,
    traits: Record<string, unknown>,
    opts?: TrackOptions,
  ): Promise<void> {
    await this.dispatchAll(
      'identify',
      '$identify',
      undefined,
      traits,
      opts,
      async (p, msgId, ts, env) => {
        const uid = env.context.userId || userId;
        const msg: IdentifyMessage = {
          messageId: msgId,
          timestamp: ts,
          userId: uid,
          anonymousId: env.context.anonymousId ?? '',
          traits: env.properties,
          context: buildMessageContext(env.context),
        };
        await p.identify(msg);
      },
      userId,
    );
  }

  async group(
    groupId: string,
    traits: Record<string, unknown>,
    opts?: TrackOptions,
  ): Promise<void> {
    const props = { ...traits, group_id: groupId };
    await this.dispatchAll('group', '$group', undefined, props, opts, async (p, msgId, ts, env) => {
      const gid =
        typeof env.properties['group_id'] === 'string' ? env.properties['group_id'] : groupId;
      const msg: GroupMessage = {
        messageId: msgId,
        timestamp: ts,
        userId: env.context.userId ?? '',
        anonymousId: env.context.anonymousId ?? '',
        groupId: gid,
        traits: env.properties,
        context: buildMessageContext(env.context),
      };
      await p.group(msg);
    });
  }

  async page(name: string, props: Record<string, unknown>, opts?: TrackOptions): Promise<void> {
    const pageProps = { ...props, name };
    await this.dispatchAll(
      'page',
      '$page',
      undefined,
      pageProps,
      opts,
      async (p, msgId, ts, env) => {
        const pname = typeof env.properties['name'] === 'string' ? env.properties['name'] : name;
        const msg: PageMessage = {
          messageId: msgId,
          timestamp: ts,
          userId: env.context.userId ?? '',
          anonymousId: env.context.anonymousId ?? '',
          name: pname,
          properties: env.properties,
          context: buildMessageContext(env.context),
        };
        await p.page(msg);
      },
    );
  }

  async alias(userId: string, previousId: string, opts?: TrackOptions): Promise<void> {
    await this.dispatchAll(
      'alias',
      '$alias',
      undefined,
      {},
      opts,
      async (p, msgId, ts, env) => {
        // The message keeps the explicit userId: it is the identity being aliased to.
        const msg: AliasMessage = {
          messageId: msgId,
          timestamp: ts,
          userId,
          previousId,
          context: buildMessageContext(env.context),
        };
        await p.alias(msg);
      },
      userId,
    );
  }

  async flush(): Promise<void> {
    const providers = this.providers.map((r) => r.provider);
    const errors: Error[] = [];
    for (const p of providers) {
      try {
        await p.flush();
      } catch (err) {
        errors.push(err instanceof Error ? err : new Error(String(err)));
      }
    }
    if (errors.length > 0) {
      throw new Error(`flush: ${errors.map((e) => e.message).join(', ')}`);
    }
  }

  async shutdown(): Promise<void> {
    const providers = this.providers.map((r) => r.provider);
    const errors: Error[] = [];
    for (const p of providers) {
      try {
        await p.shutdown();
      } catch (err) {
        errors.push(err instanceof Error ? err : new Error(String(err)));
      }
    }
    if (errors.length > 0) {
      throw new Error(`shutdown: ${errors.map((e) => e.message).join(', ')}`);
    }
  }

  // mergeContextChain applies the 4-level precedence chain:
  // global (1) → transaction/WithTransaction (2) → client (3) → invocation (4).
  private mergeContextChain(opts?: TrackOptions): AnalyticsContext {
    let result = getGlobalContext(); // level 1

    if (this.txCtx) {
      result = merge(result, this.txCtx); // level 2
    }

    result = merge(result, this.clientCtx); // level 3

    if (opts?.contextOverride) {
      result = merge(result, opts.contextOverride); // level 4
    }

    return result;
  }

  private collectAllHooks(): Hook[] {
    const apiHooks = getGlobalHooks();
    const clientHooks = [...this.clientHooks];
    const provHooks = this.providers.flatMap((r) => r.provider.hooks());
    return [...apiHooks, ...clientHooks, ...provHooks];
  }

  private async dispatchAll(
    operation: 'track' | 'identify' | 'group' | 'page' | 'alias',
    eventName: string,
    eventStatus: string | undefined,
    properties: Record<string, unknown>,
    opts: TrackOptions | undefined,
    fn: ProviderFn,
    // The user an identify or alias call names. When the merged context has no user ID it
    // becomes the context's, so hooks see the identified user; an ambient one is kept.
    identity?: string,
  ): Promise<DispatchResult> {
    const isDraft = (eventStatus ?? opts?.status) === 'draft';
    if ((opts?.noop || isDraft) && !(isDraft && this.allowDraft)) {
      return emptyResult();
    }
    let merged = this.mergeContextChain(opts);
    if (identity && !merged.userId) merged = { ...merged, userId: identity };
    if (opts?.contextProperties?.length) {
      const keep = new Set(opts.contextProperties);
      merged = {
        ...merged,
        attributes: Object.fromEntries(
          Object.entries(merged.attributes ?? {}).filter(([k]) => keep.has(k)),
        ),
      };
    }
    const allHooks = this.collectAllHooks();
    const chain = new HookChain(allHooks);

    let env: EventEnvelope = {
      eventName,
      properties: { ...properties },
      context: merged,
    };

    let hc: HookContext = {
      operation,
      eventName,
      context: merged,
      message: env,
    };

    const hints = opts?.hints;
    // The hooks whose before has run, for complete.
    const ran: Hook[] = [];
    const complete = (at: HookContext, err?: Error): void => {
      for (let i = ran.length - 1; i >= 0; i--) {
        try {
          ran[i].complete?.(at, err);
        } catch {
          // complete must not throw; one that does cannot stop the others.
        }
      }
    };

    // Before runs once, gating ALL providers. A thrown error cancels dispatch: an
    // EventDroppedError drops the event and the call resolves; any other error rejects it.
    // A hook with withCall runs the rest of the call, from the next hook on, inside it, so
    // the call is built as nested continuations.
    const runFrom = async (index: number): Promise<DispatchResult> => {
      for (let i = index; i < allHooks.length; i++) {
        const h = allHooks[i];
        ran.push(h);
        let mutated: EventEnvelope | null;
        try {
          mutated = await h.before(hc, hints);
        } catch (err) {
          complete(hc, err instanceof Error ? err : new Error(String(err)));
          // A drop is not a failure: the call resolves, and the result reports the drop.
          if (err instanceof EventDroppedError) {
            return { ...emptyResult(), dropped: true, dropReason: err.reason };
          }
          throw err;
        }
        if (mutated !== null) {
          env = mutated;
          hc = { ...hc, eventName: mutated.eventName, context: mutated.context, message: env };
        }
        if (h.withCall) {
          const next = i + 1;
          return h.withCall({ ...hc }, () => runFrom(next));
        }
      }
      const priority = opts?.propertyPriority;
      const sent =
        priority === 'context_wins' || priority === 'merge'
          ? {
              ...env,
              properties: resolveCollisions(env.properties, env.context.attributes, priority),
            }
          : env;
      const result = await this.dispatchProviders(
        allHooks,
        chain,
        hc,
        sent,
        hints,
        fn,
        opts?.destinations,
        operation,
        opts?.providerOverrides,
      );
      complete(hc);
      return result;
    };
    return runFrom(0);
  }

  // warnUnregistered warns, once per name for the client, about each destination that no
  // provider is registered under: the event isn't sent there.
  private warnUnregistered(eventName: string, wanted: Set<string>): void {
    const registered = new Set(this.providers.map((r) => r.name ?? r.provider.metadata().name));
    for (const name of [...wanted].sort()) {
      if (registered.has(name) || this.warned.has(name)) continue;
      this.warned.add(name);
      this.logger.warn(
        `event-spec: no provider is registered under destination "${name}"; events sent there are dropped`,
        { event: eventName, destination: name },
      );
    }
  }

  // dispatchProviders sends the event to every provider concurrently and runs the
  // per-provider stages. A hook's withProvider wraps one provider's call and its stages.
  private async dispatchProviders(
    allHooks: Hook[],
    chain: HookChain,
    hc: HookContext,
    env: EventEnvelope,
    hints: HookHints | undefined,
    fn: ProviderFn,
    destinations: string[] | undefined,
    operation: string,
    overrides: Record<string, ProviderOverride> | undefined,
  ): Promise<DispatchResult> {
    const wanted = destinations?.length ? new Set(destinations) : undefined;
    const registrations = this.providers.filter(
      (r) => !wanted || wanted.has(r.name ?? r.provider.metadata().name),
    );
    if (wanted) this.warnUnregistered(hc.eventName, wanted);
    if (registrations.length === 0) {
      return emptyResult();
    }
    const wrappers = allHooks.filter((h) => h.withProvider !== undefined);

    // Concurrent per-provider dispatch — mirrors Go's goroutine fan-out.
    const settled = await Promise.allSettled(
      registrations.map(async (r): Promise<ProviderResult> => {
        const p = r.provider;
        const pName = p.metadata().name;
        const provHC: HookContext = { ...hc, provider: pName };
        const sent = applyOverride(env, operation, overrides, r.name ?? pName, pName);

        const call = async (): Promise<ProviderResult> => {
          const start = Date.now();
          try {
            await fn(p, generateMessageId(), new Date(), sent);
            const result: ProviderResult = {
              providerName: pName,
              state: 'delivered',
              latencyMs: Date.now() - start,
            };
            const hookResult = { delivered: true, dropped: false };
            await chain.after(provHC, hookResult, hints).catch(() => {});
            chain.finally(provHC, hookResult, hints);
            return result;
          } catch (err) {
            const callErr = err instanceof Error ? err : new Error(String(err));
            const result: ProviderResult = {
              providerName: pName,
              state: 'failed',
              error: callErr,
              latencyMs: Date.now() - start,
            };
            const hookResult = { delivered: false, dropped: false, error: callErr };
            chain.error(provHC, callErr, hints);
            chain.finally(provHC, hookResult, hints);
            return result;
          }
        };

        // The first hook's withProvider is the outermost.
        let run = call;
        for (let i = wrappers.length - 1; i >= 0; i--) {
          const h = wrappers[i];
          const inner = run;
          run = () => h.withProvider!({ ...provHC }, inner);
        }
        return run();
      }),
    );

    const success: ProviderResult[] = [];
    const failed: ProviderResult[] = [];

    for (const r of settled) {
      const result =
        r.status === 'fulfilled'
          ? r.value
          : {
              providerName: 'unknown',
              state: 'failed' as DeliveryState,
              error: r.reason instanceof Error ? r.reason : new Error(String(r.reason)),
              latencyMs: 0,
            };

      if (result.error) {
        failed.push(result);
      } else {
        success.push(result);
      }
    }

    return {
      success,
      failed,
      partialSuccess: success.length > 0,
      dropped: false,
      dropReason: '',
    };
  }
}

// Package-level global API — mirrors Go's analytics package functions.

export function setGlobalProvider(...providers: Provider[]): void {
  getOrCreateGlobalClient().setProviders(...providers);
}

export function addGlobalProvider(provider: Provider): void {
  getOrCreateGlobalClient().addProvider(provider);
}

export function setGlobalContext(ctx: AnalyticsContext): void {
  _globalContext = ctx;
}

export function addGlobalHooks(...hooks: Hook[]): void {
  _globalHooks = [..._globalHooks, ...hooks];
}

export function newClient(opts?: ClientOptions): Client {
  return new Client(opts);
}

export async function shutdown(): Promise<void> {
  if (_globalClient) {
    await _globalClient.shutdown();
  }
}

export async function track(event: Event, opts?: TrackOptions): Promise<void> {
  await getOrCreateGlobalClient().track(event, opts);
}

function getOrCreateGlobalClient(): Client {
  if (!_globalClient) {
    _globalClient = new Client();
  }
  return _globalClient;
}

function generateMessageId(): string {
  if (typeof crypto !== 'undefined' && crypto.randomUUID) {
    return crypto.randomUUID();
  }
  // Fallback for environments without Web Crypto
  const bytes = new Uint8Array(16);
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < 16; i++) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40; // version 4
  bytes[8] = (bytes[8] & 0x3f) | 0x80; // variant bits
  const hex = Array.from(bytes)
    .map((b) => b.toString(16).padStart(2, '0'))
    .join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

// buildMessageContext promotes known AnalyticsContext attributes to typed MessageContext fields.
// Unknown attributes land in extra so arbitrary context_properties flow through.
function buildMessageContext(ctx: AnalyticsContext): MessageContext {
  if (!ctx.attributes || Object.keys(ctx.attributes).length === 0) {
    return {};
  }

  const mc: MessageContext = {};
  const extra: Record<string, unknown> = {};

  for (const [k, v] of Object.entries(ctx.attributes)) {
    switch (k) {
      case 'ip_address':
      case 'ip':
        if (typeof v === 'string') {
          mc.ipAddress = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'user_agent':
        if (typeof v === 'string') {
          mc.userAgent = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'locale':
        if (typeof v === 'string') {
          mc.locale = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'timezone':
        if (typeof v === 'string') {
          mc.timezone = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'library':
        if (isRecord(v)) {
          mc.library = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'app':
        if (isRecord(v)) {
          mc.app = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'device':
        if (isRecord(v)) {
          mc.device = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'os':
        if (isRecord(v)) {
          mc.os = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'network':
        if (isRecord(v)) {
          mc.network = v;
        } else {
          extra[k] = v;
        }
        break;
      case 'screen':
        if (isRecord(v)) {
          mc.screen = v;
        } else {
          extra[k] = v;
        }
        break;
      default:
        extra[k] = v;
    }
  }

  if (Object.keys(extra).length > 0) {
    mc.extra = extra;
  }

  return mc;
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

// applyOverride returns the envelope a provider gets under the override for its destination
// name, else for its type name. Without one it returns env itself. A renamed property
// replaces one the event sends under the new name.
function applyOverride(
  env: EventEnvelope,
  operation: string,
  overrides: Record<string, ProviderOverride> | undefined,
  dest: string,
  typeName: string,
): EventEnvelope {
  if (!overrides) return env;
  const has = (k: string): boolean => Object.prototype.hasOwnProperty.call(overrides, k);
  const o = has(dest) ? overrides[dest] : has(typeName) ? overrides[typeName] : undefined;
  if (!o) return env;
  const out: EventEnvelope = { ...env };
  if (o.eventName && operation === 'track') out.eventName = o.eventName;
  const map = o.propertyMap;
  if (map && Object.keys(map).length > 0) {
    out.properties = renameProperties(env.properties, map);
  }
  return out;
}

// emptyResult is the result of a call no provider was sent.
function emptyResult(): DispatchResult {
  return { success: [], failed: [], partialSuccess: false, dropped: false, dropReason: '' };
}

// renameProperties applies a propertyMap to props: first the dotted paths, in sorted order,
// then the plain renames, then the moved fields. props and its objects aren't changed.
function renameProperties(
  props: Record<string, unknown>,
  map: Record<string, string>,
): Record<string, unknown> {
  const work: Record<string, unknown> = { ...props };
  const moved: Record<string, unknown> = {};
  const paths = Object.keys(map)
    .filter((k) => k.includes('.'))
    .sort();
  for (const path of paths) {
    const taken = takePath(work, path.split('.'));
    if (taken.found) moved[map[path]] = taken.value;
  }
  const renamed = (k: string): boolean => Object.prototype.hasOwnProperty.call(map, k);
  const result: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(work)) {
    if (!renamed(k)) result[k] = v;
  }
  for (const [k, v] of Object.entries(work)) {
    if (renamed(k)) result[map[k]] = v;
  }
  for (const [k, v] of Object.entries(moved)) result[k] = v;
  return result;
}

// takePath removes the value at path from m and returns it. Each object on the path is
// copied before it is changed, and an object left empty is removed from its parent. found is
// false, with nothing changed, when an object on the path is missing or isn't a plain
// object, or the field isn't there.
function takePath(m: Record<string, unknown>, path: string[]): { found: boolean; value?: unknown } {
  const key = path[0];
  if (!Object.prototype.hasOwnProperty.call(m, key)) return { found: false };
  if (path.length === 1) {
    const value = m[key];
    delete m[key];
    return { found: true, value };
  }
  const child = m[key];
  if (!isObject(child)) return { found: false };
  const copy: Record<string, unknown> = { ...child };
  const taken = takePath(copy, path.slice(1));
  if (!taken.found) return taken;
  if (Object.keys(copy).length === 0) delete m[key];
  else m[key] = copy;
  return taken;
}

// resolveCollisions returns props with each key that is also a context attribute set to the
// value priority picks. props itself isn't changed.
function resolveCollisions(
  props: Record<string, unknown>,
  attrs: Record<string, unknown> | undefined,
  priority: 'context_wins' | 'merge',
): Record<string, unknown> {
  if (!attrs) return props;
  const out = { ...props };
  for (const [k, v] of Object.entries(props)) {
    if (!Object.prototype.hasOwnProperty.call(attrs, k)) continue;
    out[k] = priority === 'context_wins' ? attrs[k] : deepMerge(attrs[k], v);
  }
  return out;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

// deepMerge merges two objects key by key, recursively, top winning on conflicts. When
// either isn't an object, top wins.
function deepMerge(base: unknown, top: unknown): unknown {
  if (!isObject(base) || !isObject(top)) return top;
  const out: Record<string, unknown> = { ...base };
  for (const [k, v] of Object.entries(top)) {
    out[k] = k in out ? deepMerge(out[k], v) : v;
  }
  return out;
}
