import { describe, expect, it } from 'vitest';
import {
  destinationNodes,
  eventNodes,
  matchesEvent,
  registryLabel,
  sourceNodes,
} from '../../src/catalogModel';
import type { Catalog } from '../../src/protocol';

const catalog: Catalog = {
  registry: { mode: 'server', url: 'https://registry.example/api' },
  events: [
    {
      namespace: 'shop',
      name: 'order_placed',
      eventName: 'Order Placed',
      versions: [
        {
          version: '1-0-0',
          status: 'active',
          uri: 'file:///w/specs/shop/order_placed/1-0-0.yaml',
          readOnly: false,
          published: true,
        },
        {
          version: '1-1-0',
          status: 'draft',
          uri: 'file:///w/specs/shop/order_placed/1-1-0.yaml',
          readOnly: false,
          published: false,
        },
      ],
      usage: [
        {
          source: 'web',
          used: true,
          locations: [
            { uri: 'file:///w/src/a.ts', line: 3 },
            { uri: 'file:///w/src/b.ts', line: 9 },
          ],
        },
        { source: 'ios', used: false, locations: [] },
      ],
    },
    {
      namespace: 'shop',
      name: 'cart_viewed',
      versions: [
        {
          version: '1-0-0',
          status: 'deprecated',
          uri: 'event-spec:/server/shop/cart_viewed/1-0-0.yaml',
          readOnly: true,
        },
      ],
      usage: [{ source: 'web', used: false, locations: [] }],
    },
  ],
  sources: [
    {
      name: 'web',
      language: 'typescript',
      events: ['shop/**'],
      uri: 'file:///w/sources/web.yaml',
      readOnly: false,
    },
  ],
  destinations: [
    {
      name: 'amp',
      provider: 'amplitude',
      uri: 'event-spec:/server/destinations/amp.yaml',
      readOnly: true,
    },
  ],
};

describe('registryLabel', () => {
  it.each([
    [{ mode: 'local' }, 'local'],
    [{ mode: 'git', ref: 'main', commit: '3baa54e9f00' }, 'git · main @ 3baa54e'],
    [{ mode: 'server', url: 'https://registry.example/api' }, 'server · registry.example'],
    [{ mode: 'server', url: 'not a url' }, 'server · not a url'],
  ])('%o', (registry, want) => expect(registryLabel(registry)).toBe(want));
});

describe('eventNodes', () => {
  const [ns] = eventNodes(catalog);
  const [order, cart] = ns.children!;

  it('groups by namespace', () => {
    expect(ns.label).toBe('shop');
    expect(ns.description).toBe('2 events');
    expect(order.label).toBe('order_placed');
  });

  it('lists versions newest first, marking what can be published', () => {
    const [newest, oldest] = order.children!;
    expect(newest.label).toBe('1-1-0');
    expect(newest.description).toBe('draft · not published');
    // Not published, so it can be deleted.
    expect(newest.contextValue).toBe('version file unpublished discardable');
    expect(oldest.contextValue).toBe('version file');
    expect(cart.children![0].contextValue).toBe('version readonly');
    expect(cart.children![0].description).toBe('deprecated · read-only');
  });

  it('lets only the latest draft go in a local registry', () => {
    const local: Catalog = {
      ...catalog,
      registry: { mode: 'local' },
      events: [
        {
          namespace: 'shop',
          name: 'order_placed',
          versions: [
            { version: '1-0-0', status: 'draft', uri: 'file:///a/1-0-0.yaml', readOnly: false },
            { version: '1-1-0', status: 'draft', uri: 'file:///a/1-1-0.yaml', readOnly: false },
          ],
          usage: [],
        },
        {
          namespace: 'shop',
          name: 'cart_viewed',
          versions: [
            { version: '1-0-0', status: 'active', uri: 'file:///b/1-0-0.yaml', readOnly: false },
          ],
          usage: [],
        },
      ],
    };
    const [placed, viewed] = eventNodes(local)[0].children!;
    const [latest, earlier] = placed.children!;
    expect(latest.contextValue).toBe('version file discardable');
    expect(earlier.contextValue).toBe('version file');
    expect(viewed.children![0].contextValue).toBe('version file');
  });

  it('lets the latest version go when its file was never committed, whatever its status', () => {
    const versions = [
      { version: '1-0-0', status: 'active', uri: 'file:///a/1-0-0.yaml', readOnly: false },
      { version: '1-1-0', status: 'deprecated', uri: 'file:///a/1-1-0.yaml', readOnly: false },
    ];
    for (const mode of ['local', 'git']) {
      const c: Catalog = {
        ...catalog,
        registry: { mode },
        events: [{ namespace: 'shop', name: 'order_placed', versions, usage: [] }],
      };
      // Deprecating the event just made 1-1-0: not committed, so not released.
      const [latest, earlier] = eventNodes(c, '', () => 'uncommitted')[0].children![0].children!;
      expect(latest.contextValue).toBe('version file discardable');
      // Only the latest: an earlier version can't go while a later one follows it.
      expect(earlier.contextValue).toBe('version file');
      // Committed, it may have been released, so it stays.
      const committed = eventNodes(c, '', () => 'changed')[0].children![0].children!;
      expect(committed[0].contextValue).toBe('version file');
    }
  });

  it('shows usage per source, with the calls', () => {
    const web = order.children!.find((n) => n.label === 'web')!;
    expect(web.description).toBe('2 calls');
    expect(web.uri).toBe('file:///w/src/a.ts');
    expect(web.line).toBe(3);
    expect(web.children!.map((c) => c.label)).toEqual(['a.ts:3', 'b.ts:9']);
    const ios = order.children!.find((n) => n.label === 'ios')!;
    expect(ios.description).toBe('not called');
  });

  it('tells menus what an event can do', () => {
    expect(order.contextValue).toBe('event local latest-draft');
    // Only in the registry: there is no file to make the next version from.
    expect(cart.contextValue).toBe('event latest-deprecated');
  });

  it('marks an event no source calls', () => {
    expect(order.description).toBe('Order Placed');
    expect(cart.description).toBe('unused');
    expect(cart.color).toBe('list.warningForeground');
  });
});

describe('searching events', () => {
  const [order, cart] = catalog.events;

  it('matches every word in the namespace/name or the event name, ignoring case', () => {
    expect(matchesEvent(order, 'shop/order')).toBe(true);
    expect(matchesEvent(order, 'ORDER placed')).toBe(true); // the event name, Order Placed
    expect(matchesEvent(order, 'order cart')).toBe(false);
    expect(matchesEvent(cart, 'cart')).toBe(true);
  });

  it('lists only the matching events, and no namespace without one', () => {
    const [ns] = eventNodes(catalog, 'cart');
    expect(ns.children!.map((n) => n.label)).toEqual(['cart_viewed']);
    expect(ns.description).toBe('1 event');
    expect(eventNodes(catalog, 'nothing')).toEqual([]);
    expect(eventNodes(catalog, '  ')[0].children).toHaveLength(2);
  });
});

describe('sources and destinations', () => {
  it('describe each by language and provider', () => {
    expect(sourceNodes(catalog)[0]).toMatchObject({
      label: 'web',
      description: 'typescript',
      contextValue: 'source file',
    });
    expect(destinationNodes(catalog)[0]).toMatchObject({
      label: 'amp',
      description: 'amplitude',
      contextValue: 'destination readonly',
    });
  });

  it('mark a file changed since the last commit, or never committed, so it can be reverted', () => {
    const states = (state: string | undefined) => (uri: string) =>
      uri === 'file:///w/sources/web.yaml' ? state : undefined;
    expect(sourceNodes(catalog, states('changed'))[0].contextValue).toBe('source file changed');
    expect(sourceNodes(catalog, states('uncommitted'))[0].contextValue).toBe(
      'source file uncommitted',
    );
    expect(sourceNodes(catalog, states(undefined))[0].contextValue).toBe('source file');
    // A registry's copy is never reverted.
    expect(destinationNodes(catalog, () => 'changed')[0].contextValue).toBe('destination readonly');
  });
});
