import { describe, it, expect, beforeEach, vi } from 'vitest';
import { Client, setGlobalContext, setGlobalProvider, addGlobalHooks } from './client';
import type { DispatchResult, Event, TrackOptions } from './client';
import { UnimplementedHook } from './hooks';
import type { Hook, HookContext, HookHints, EventEnvelope } from './hooks';
import type {
  Provider,
  ProviderMetadata,
  TrackMessage,
  IdentifyMessage,
  GroupMessage,
  PageMessage,
  AliasMessage,
} from './provider';

// CaptureProvider records all messages for assertion.
class CaptureProvider implements Provider {
  readonly tracked: TrackMessage[] = [];
  readonly identified: IdentifyMessage[] = [];
  readonly grouped: GroupMessage[] = [];
  readonly paged: PageMessage[] = [];
  readonly aliased: AliasMessage[] = [];
  private readonly _name: string;

  constructor(name = 'capture') {
    this._name = name;
  }

  metadata(): ProviderMetadata {
    return {
      name: this._name,
      version: '0.1.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }
  async track(msg: TrackMessage): Promise<void> {
    this.tracked.push(msg);
  }
  async identify(msg: IdentifyMessage): Promise<void> {
    this.identified.push(msg);
  }
  async group(msg: GroupMessage): Promise<void> {
    this.grouped.push(msg);
  }
  async page(msg: PageMessage): Promise<void> {
    this.paged.push(msg);
  }
  async alias(msg: AliasMessage): Promise<void> {
    this.aliased.push(msg);
  }
  async flush(): Promise<void> {}
  async shutdown(): Promise<void> {}
}

// FailingProvider always rejects track calls.
class FailingProvider extends CaptureProvider {
  constructor() {
    super('failing');
  }
  override async track(): Promise<void> {
    throw new Error('provider down');
  }
}

beforeEach(() => {
  // Reset global state between tests
  setGlobalContext({});
  setGlobalProvider();
  // Clear global hooks by reinitialising them — indirect approach via a new provider
  // (global hooks accumulate; tests that add global hooks should use a dedicated Client)
});

describe('Client.track', () => {
  it('dispatches track event to configured providers', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    const event: Event = { name: 'Button Clicked', properties: { label: 'signup' } };
    await client.track(event);

    expect(p.tracked).toHaveLength(1);
    expect(p.tracked[0].eventName).toBe('Button Clicked');
    expect(p.tracked[0].properties['label']).toBe('signup');
  });

  it('dispatches to multiple providers concurrently', async () => {
    const p1 = new CaptureProvider('p1');
    const p2 = new CaptureProvider('p2');
    const client = new Client({ providers: [p1, p2] });
    await client.track({ name: 'Multi Provider' });

    expect(p1.tracked).toHaveLength(1);
    expect(p2.tracked).toHaveLength(1);
  });

  it('generates a unique messageId per call', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.track({ name: 'E1' });
    await client.track({ name: 'E2' });

    expect(p.tracked[0].messageId).not.toBe(p.tracked[1].messageId);
  });
});

describe('Client.trackDetailed', () => {
  it('returns success result for working provider', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    const result: DispatchResult = await client.trackDetailed({ name: 'Ev' });

    expect(result.success).toHaveLength(1);
    expect(result.success[0].providerName).toBe('capture');
    expect(result.failed).toHaveLength(0);
    expect(result.partialSuccess).toBe(true);
  });

  it('returns failed result when provider throws', async () => {
    const failing = new FailingProvider();
    const client = new Client({ providers: [failing] });
    const result = await client.trackDetailed({ name: 'Ev' });

    expect(result.failed).toHaveLength(1);
    expect(result.failed[0].error?.message).toBe('provider down');
    expect(result.partialSuccess).toBe(false);
  });

  it('partial success when one of two providers fails', async () => {
    const good = new CaptureProvider('good');
    const bad = new FailingProvider();
    const client = new Client({ providers: [good, bad] });
    const result = await client.trackDetailed({ name: 'Ev' });

    expect(result.partialSuccess).toBe(true);
    expect(result.success).toHaveLength(1);
    expect(result.failed).toHaveLength(1);
  });

  it('returns empty result when no providers are configured', async () => {
    const client = new Client();
    const result = await client.trackDetailed({ name: 'Ev' });
    expect(result.success).toHaveLength(0);
    expect(result.failed).toHaveLength(0);
    expect(result.partialSuccess).toBe(false);
  });
});

describe('Context merge (4-level chain)', () => {
  it('global context is level 1 (lowest priority)', async () => {
    setGlobalContext({ userId: 'global-user' });
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.track({ name: 'Ev' });
    expect(p.tracked[0].userId).toBe('global-user');
  });

  it('client context (level 3) overrides global (level 1)', async () => {
    setGlobalContext({ userId: 'global-user' });
    const p = new CaptureProvider();
    const client = new Client({ providers: [p], context: { userId: 'client-user' } });
    await client.track({ name: 'Ev' });
    expect(p.tracked[0].userId).toBe('client-user');
  });

  it('withTransaction (level 2) overrides global but not client', async () => {
    setGlobalContext({ userId: 'global-user' });
    const p = new CaptureProvider();
    const base = new Client({ providers: [p], context: { userId: 'client-user' } });
    const scoped = base.withTransaction({ userId: 'tx-user' });
    await scoped.track({ name: 'Ev' });
    // client (level 3) > transaction (level 2)
    expect(p.tracked[0].userId).toBe('client-user');
  });

  it('invocation override (level 4) wins over all', async () => {
    setGlobalContext({ userId: 'global-user' });
    const p = new CaptureProvider();
    const client = new Client({ providers: [p], context: { userId: 'client-user' } });
    const opts: TrackOptions = { contextOverride: { userId: 'invocation-user' } };
    await client.track({ name: 'Ev' }, opts);
    expect(p.tracked[0].userId).toBe('invocation-user');
  });

  it('withTransaction binds transaction context at level 2', async () => {
    const p = new CaptureProvider();
    const base = new Client({ providers: [p] });
    const scoped = base.withTransaction({ userId: 'tx-user', anonymousId: 'anon-123' });
    await scoped.track({ name: 'Ev' });
    expect(p.tracked[0].userId).toBe('tx-user');
    expect(p.tracked[0].anonymousId).toBe('anon-123');
  });
});

describe('Hook chain integration', () => {
  it('before hook can mutate the event name', async () => {
    const p = new CaptureProvider();

    class RenameHook extends UnimplementedHook {
      override async before(_hc: HookContext): Promise<EventEnvelope | null> {
        return { eventName: 'Renamed', properties: {}, context: {} };
      }
    }

    const client = new Client({ providers: [p], hooks: [new RenameHook()] });
    await client.track({ name: 'Original' });
    expect(p.tracked[0].eventName).toBe('Renamed');
  });

  it('before hook cancellation prevents dispatch', async () => {
    const p = new CaptureProvider();

    class CancelHook extends UnimplementedHook {
      override async before(): Promise<EventEnvelope | null> {
        throw new Error('event cancelled by hook');
      }
    }

    const client = new Client({ providers: [p], hooks: [new CancelHook()] });
    await expect(client.track({ name: 'Ev' })).rejects.toThrow('event cancelled by hook');
    expect(p.tracked).toHaveLength(0);
  });

  it('after/error/finally fire per provider in reverse hook order', async () => {
    const p = new CaptureProvider();
    const log: string[] = [];

    class LogHook extends UnimplementedHook {
      constructor(private readonly id: string) {
        super();
      }
      override async after(_hc: HookContext, _result: unknown, _hints?: HookHints): Promise<void> {
        log.push(`${this.id}:after`);
      }
      override finally(): void {
        log.push(`${this.id}:finally`);
      }
    }

    const client = new Client({ providers: [p], hooks: [new LogHook('h1'), new LogHook('h2')] });
    await client.track({ name: 'Ev' });
    expect(log).toEqual(['h2:after', 'h1:after', 'h2:finally', 'h1:finally']);
  });

  it('provider-level hooks are appended after client hooks', async () => {
    const log: string[] = [];

    class LogHook extends UnimplementedHook {
      constructor(private readonly id: string) {
        super();
      }
      override async before(): Promise<EventEnvelope | null> {
        log.push(`${this.id}:before`);
        return null;
      }
    }

    class ProviderWithHook extends CaptureProvider {
      override hooks(): Hook[] {
        return [new LogHook('prov')];
      }
    }

    const p = new ProviderWithHook('p1');
    const client = new Client({ providers: [p], hooks: [new LogHook('client')] });
    await client.track({ name: 'Ev' });
    expect(log).toEqual(['client:before', 'prov:before']);
  });
});

describe('identify / group / page / alias', () => {
  it('identify dispatches to provider with userId and traits', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.identify('user-1', { email: 'a@b.com' });
    expect(p.identified).toHaveLength(1);
    expect(p.identified[0].userId).toBe('user-1');
    expect(p.identified[0].traits['email']).toBe('a@b.com');
  });

  it('group dispatches to provider with groupId and traits', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.group('org-1', { plan: 'pro' });
    expect(p.grouped).toHaveLength(1);
    expect(p.grouped[0].groupId).toBe('org-1');
    expect(p.grouped[0].traits['plan']).toBe('pro');
  });

  it('page dispatches to provider with name and properties', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.page('/home', { referrer: 'google' });
    expect(p.paged).toHaveLength(1);
    expect(p.paged[0].name).toBe('/home');
    expect(p.paged[0].properties['referrer']).toBe('google');
  });

  it('alias dispatches to provider with userId and previousId', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.alias('new-user', 'anon-prev');
    expect(p.aliased).toHaveLength(1);
    expect(p.aliased[0].userId).toBe('new-user');
    expect(p.aliased[0].previousId).toBe('anon-prev');
  });
});

describe('Client.setContext', () => {
  it('updates client context after construction', async () => {
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    client.setContext({ userId: 'updated' });
    await client.track({ name: 'Ev' });
    expect(p.tracked[0].userId).toBe('updated');
  });
});

describe('global API', () => {
  it('addGlobalHooks adds hooks that run for all clients', async () => {
    const log: string[] = [];

    class GlobalHook extends UnimplementedHook {
      override async before(): Promise<EventEnvelope | null> {
        log.push('global:before');
        return null;
      }
    }

    addGlobalHooks(new GlobalHook());
    const p = new CaptureProvider();
    const client = new Client({ providers: [p] });
    await client.track({ name: 'Ev' });
    expect(log).toContain('global:before');
  });
});

// status: 'draft' gates identify, group, page and alias like a draft track: dropped by
// default, delivered with allowDraft.
describe('status option on non-track calls', () => {
  async function callAll(client: Client): Promise<void> {
    const draft: TrackOptions = { status: 'draft' };
    await client.identify('u1', { plan: 'pro' }, draft);
    await client.group('g1', {}, draft);
    await client.page('Pricing', {}, draft);
    await client.alias('u1', 'anon-1', draft);
  }

  it('drops draft calls by default', async () => {
    const cap = new CaptureProvider();
    await callAll(new Client({ providers: [cap] }));
    expect(cap.identified.length + cap.grouped.length + cap.paged.length + cap.aliased.length).toBe(
      0,
    );
  });

  it('delivers draft calls with allowDraft', async () => {
    const cap = new CaptureProvider();
    await callAll(new Client({ providers: [cap], allowDraft: true }));
    expect([
      cap.identified.length,
      cap.grouped.length,
      cap.paged.length,
      cap.aliased.length,
    ]).toEqual([1, 1, 1, 1]);
  });
});

describe('destinations', () => {
  it('sends only to providers whose destination name is listed', async () => {
    const amp = new CaptureProvider('amplitude');
    const eu = new CaptureProvider('amplitude');
    const seg = new CaptureProvider('segment');
    const client = new Client({ providers: [amp, seg], namedProviders: { 'amplitude-eu': eu } });

    // Matched by type name, and by the name given at registration.
    await client.track({ name: 'A' }, { destinations: ['amplitude', 'amplitude-eu'] });
    expect([amp.tracked.length, eu.tracked.length, seg.tracked.length]).toEqual([1, 1, 0]);

    // A provider registered under a name isn't matched by its type name.
    await client.track({ name: 'B' }, { destinations: ['segment'] });
    expect([amp.tracked.length, eu.tracked.length, seg.tracked.length]).toEqual([1, 1, 1]);

    // No destinations, or an empty list: every provider.
    await client.track({ name: 'C' });
    await client.track({ name: 'D' }, { destinations: [] });
    expect([amp.tracked.length, eu.tracked.length, seg.tracked.length]).toEqual([3, 3, 3]);
  });

  it('sends nothing when no provider matches', async () => {
    const amp = new CaptureProvider('amplitude');
    const client = new Client({ providers: [amp] });
    const res = await client.trackDetailed({ name: 'A' }, { destinations: ['warehouse'] });
    expect(amp.tracked).toHaveLength(0);
    expect(res.success).toHaveLength(0);
  });

  it('applies to identify, and addNamedProvider names survive withTransaction', async () => {
    const amp = new CaptureProvider('amplitude');
    const eu = new CaptureProvider('amplitude');
    const client = new Client({ providers: [amp] });
    client.addNamedProvider('amplitude-eu', eu);
    await client.withTransaction({}).identify('u1', {}, { destinations: ['amplitude-eu'] });
    expect(amp.identified).toHaveLength(0);
    expect(eu.identified).toHaveLength(1);
  });
});

describe('contextProperties', () => {
  it('attaches only the listed attributes, and always the identity', async () => {
    const p = new CaptureProvider('amplitude');
    const client = new Client({
      providers: [p],
      context: {
        userId: 'u1',
        anonymousId: 'a1',
        attributes: { session_id: 's1', locale: 'en', plan: 'pro' },
      },
    });
    await client.track({ name: 'A' }, { contextProperties: ['session_id', 'user_id'] });
    await client.track({ name: 'B' });
    const [narrowed, all] = p.tracked;
    expect([narrowed.userId, narrowed.anonymousId]).toEqual(['u1', 'a1']);
    expect(narrowed.context.locale).toBeUndefined();
    expect(narrowed.context.extra).toEqual({ session_id: 's1' });
    expect(all.context.locale).toBe('en');
    expect(all.context.extra).toEqual({ session_id: 's1', plan: 'pro' });
  });
});

describe('propertyPriority', () => {
  const attributes = {
    plan: 'ctx-plan',
    device: { model: 'ctx-model', os: 'ios', screen: { w: 1, h: 2 } },
  };
  const properties = {
    plan: 'event-plan',
    device: { model: 'event-model', screen: { w: 9 } },
    label: 'x',
  };
  const sent = async (propertyPriority?: TrackOptions['propertyPriority']) => {
    const p = new CaptureProvider('amplitude');
    const seen: Record<string, unknown>[] = [];
    const client = new Client({
      providers: [p],
      context: { attributes },
      hooks: [
        new (class extends UnimplementedHook {
          override async before(hc: HookContext): Promise<EventEnvelope | null> {
            seen.push((hc.message as EventEnvelope).properties);
            return null;
          }
        })(),
      ],
    });
    await client.track({ name: 'A', properties }, { propertyPriority });
    expect(seen[0]).toEqual(properties);
    return p.tracked[0].properties;
  };

  it('event_wins, the default, keeps the event value', async () => {
    expect(await sent()).toEqual(properties);
    expect(await sent('event_wins')).toEqual(properties);
  });

  it('context_wins takes the context value', async () => {
    expect(await sent('context_wins')).toEqual({ ...properties, ...attributes });
  });

  it('merge merges objects key by key, the event winning', async () => {
    expect(await sent('merge')).toEqual({
      plan: 'event-plan',
      device: { model: 'event-model', os: 'ios', screen: { w: 9, h: 2 } },
      label: 'x',
    });
    expect(properties.device).toEqual({ model: 'event-model', screen: { w: 9 } });
  });
});

describe('unregistered destinations', () => {
  it('warn once per name, also across transactions', async () => {
    const warnings: [string, Record<string, unknown> | undefined][] = [];
    const logger = { warn: (m: string, c?: Record<string, unknown>) => void warnings.push([m, c]) };
    const p = new CaptureProvider('amplitude');
    const client = new Client({ providers: [p], logger });
    await client.track({ name: 'A' }, { destinations: ['amplitude', 'amp'] });
    await client.track({ name: 'A' }, { destinations: ['amp'] });
    await client.withTransaction({}).track({ name: 'B' }, { destinations: ['amp'] });
    expect(warnings).toHaveLength(1);
    expect(warnings[0][0]).toContain('"amp"');
    expect(warnings[0][1]).toEqual({ event: 'A', destination: 'amp' });
    expect(p.tracked).toHaveLength(1);
  });

  it('no warning when every name matches or there is no list', async () => {
    const warn = vi.fn();
    const client = new Client({ providers: [new CaptureProvider('amplitude')], logger: { warn } });
    await client.track({ name: 'A' }, { destinations: ['amplitude'] });
    await client.track({ name: 'A' });
    expect(warn).not.toHaveBeenCalled();
  });
});

describe('providerOverrides', () => {
  class PropsHook extends UnimplementedHook {
    readonly seen: Record<string, unknown>[] = [];
    override async before(hc: HookContext): Promise<EventEnvelope | null> {
      this.seen.push((hc.message as EventEnvelope).properties);
      return null;
    }
  }

  it('renames per destination name, else per type name', async () => {
    const ga4 = new CaptureProvider('ga4');
    const ga4Eu = new CaptureProvider('ga4');
    const amp = new CaptureProvider('amplitude');
    const hook = new PropsHook();
    const client = new Client({
      providers: [ga4, amp],
      namedProviders: { 'ga4-eu': ga4Eu },
      hooks: [hook],
    });
    const properties = { product_id: 'p1', price: 9.5 };
    await client.track(
      { name: 'Product Viewed', properties },
      {
        providerOverrides: {
          ga4: { eventName: 'view_item', propertyMap: { product_id: 'item_id' } },
          'ga4-eu': { eventName: 'view_item_eu', propertyMap: { product_id: 'item' } },
        },
      },
    );
    expect(ga4.tracked[0].eventName).toBe('view_item');
    expect(ga4.tracked[0].properties).toEqual({ item_id: 'p1', price: 9.5 });
    expect(ga4Eu.tracked[0].eventName).toBe('view_item_eu');
    expect(ga4Eu.tracked[0].properties).toEqual({ item: 'p1', price: 9.5 });
    expect(amp.tracked[0].eventName).toBe('Product Viewed');
    expect(amp.tracked[0].properties).toEqual(properties);
    expect(hook.seen).toEqual([properties]);
    expect(properties).toEqual({ product_id: 'p1', price: 9.5 });
  });

  it('moves fields out of object properties with dotted paths', async () => {
    const c = new CaptureProvider('ga4');
    const client = new Client({ providers: [c] });
    const address = { city: 'Belgrade', zip: '11000', geo: { lat: 44.8 } };
    const properties = { order_id: 'o1', shipping_address: address, note: 'x' };
    await client.track(
      { name: 'E', properties },
      {
        providerOverrides: {
          ga4: {
            propertyMap: {
              'shipping_address.city': 'ship_city',
              'shipping_address.geo.lat': 'ship_lat',
              shipping_address: 'ship_rest',
              'note.missing': 'nothing', // not an object: ignored
              'order_id.x': 'nothing2',
              'absent.field': 'nothing3',
            },
          },
        },
      },
    );
    // geo was left empty by the move, so it's gone; the rest keeps its rename.
    expect(c.tracked[0].properties).toEqual({
      order_id: 'o1',
      note: 'x',
      ship_city: 'Belgrade',
      ship_lat: 44.8,
      ship_rest: { zip: '11000' },
    });
    expect(address).toEqual({ city: 'Belgrade', zip: '11000', geo: { lat: 44.8 } });

    // Moving every field removes the object.
    await client.track(
      { name: 'E', properties: { a: { b: 1 } } },
      { providerOverrides: { ga4: { propertyMap: { 'a.b': 'b' } } } },
    );
    expect(c.tracked[1].properties).toEqual({ b: 1 });
  });

  it('applies the type name override to a named provider', async () => {
    const eu = new CaptureProvider('ga4');
    const client = new Client({ namedProviders: { 'ga4-eu': eu } });
    await client.track(
      { name: 'A', properties: { a: 1 } },
      { providerOverrides: { ga4: { eventName: 'b', propertyMap: { a: 'x' } } } },
    );
    expect(eu.tracked[0].eventName).toBe('b');
    expect(eu.tracked[0].properties).toEqual({ x: 1 });
  });

  it('swaps names, and a renamed property replaces one under the new name', async () => {
    const c = new CaptureProvider('ga4');
    const client = new Client({ providers: [c] });
    const properties = { a: 1, b: 2, c: 3 };
    await client.track(
      { name: 'E', properties },
      { providerOverrides: { ga4: { propertyMap: { a: 'b', b: 'a', missing: 'm' } } } },
    );
    expect(c.tracked[0].properties).toEqual({ a: 2, b: 1, c: 3 });
    await client.track(
      { name: 'E', properties },
      { providerOverrides: { ga4: { propertyMap: { a: 'c' } } } },
    );
    expect(c.tracked[1].properties).toEqual({ b: 2, c: 1 });
  });

  it('renames traits and page properties, and keeps their names', async () => {
    const c = new CaptureProvider('ga4');
    const client = new Client({ providers: [c] });
    const opts: TrackOptions = {
      providerOverrides: { ga4: { eventName: 'ignored', propertyMap: { plan: 'tier' } } },
    };
    await client.identify('u1', { plan: 'pro' }, opts);
    await client.group('g1', { plan: 'pro' }, opts);
    await client.page('Home', { plan: 'pro' }, opts);
    expect(c.identified[0].traits).toEqual({ tier: 'pro' });
    expect(c.grouped[0].groupId).toBe('g1');
    expect(c.grouped[0].traits).toEqual({ tier: 'pro', group_id: 'g1' });
    expect(c.paged[0].name).toBe('Home');
    expect(c.paged[0].properties).toEqual({ tier: 'pro', name: 'Home' });
  });
});
