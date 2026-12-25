import { describe, it, expect } from 'vitest';
import { Client } from './client';
import { EventDroppedError, UnimplementedHook } from './hooks';
import type { Hook, HookContext, HookHints, EventEnvelope, HookResult } from './hooks';
import type { Provider, ProviderMetadata, TrackMessage, IdentifyMessage } from './provider';

// Every test hook and provider writes to one log, so the order of stages can be checked:
// a stage runs inside a scope when it is logged between that scope's enter and exit.

class LogProvider implements Provider {
  constructor(
    private readonly name: string,
    private readonly log: string[],
    private readonly fails = false,
  ) {}
  metadata(): ProviderMetadata {
    return {
      name: this.name,
      version: '0.0.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }
  hooks(): Hook[] {
    return [];
  }
  private async record(): Promise<void> {
    await Promise.resolve();
    this.log.push(`provider ${this.name}`);
    if (this.fails) throw new Error('down');
  }
  async track(_m: TrackMessage): Promise<void> {
    await this.record();
  }
  async identify(_m: IdentifyMessage): Promise<void> {
    await this.record();
  }
  async group(): Promise<void> {}
  async page(): Promise<void> {}
  async alias(): Promise<void> {}
  async flush(): Promise<void> {}
  async shutdown(): Promise<void> {}
}

class PlainHook extends UnimplementedHook {
  constructor(
    private readonly name: string,
    private readonly log: string[],
    private readonly cancel?: Error,
  ) {
    super();
  }
  override async before(_hc: HookContext, _h?: HookHints): Promise<EventEnvelope | null> {
    this.log.push(`${this.name}:before`);
    if (this.cancel) throw this.cancel;
    return null;
  }
  override async after(hc: HookContext, _r: HookResult): Promise<void> {
    this.log.push(`${this.name}:after ${hc.provider}`);
  }
}

class ScopeHook extends UnimplementedHook {
  constructor(
    private readonly name: string,
    private readonly log: string[],
  ) {
    super();
  }
  override async before(_hc: HookContext): Promise<EventEnvelope | null> {
    this.log.push(`${this.name}:before`);
    return null;
  }
  async withCall<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
    this.log.push(`${this.name}:enter call ${hc.eventName}`);
    try {
      return await run();
    } finally {
      this.log.push(`${this.name}:exit call`);
    }
  }
  async withProvider<T>(hc: HookContext, run: () => Promise<T>): Promise<T> {
    this.log.push(`${this.name}:enter ${hc.provider}`);
    try {
      return await run();
    } finally {
      this.log.push(`${this.name}:exit ${hc.provider}`);
    }
  }
  override error(hc: HookContext, _e: Error): void {
    this.log.push(`${this.name}:error ${hc.provider}`);
  }
  override finally(hc: HookContext, _r: HookResult): void {
    this.log.push(`${this.name}:finally ${hc.provider}`);
  }
  complete(hc: HookContext, err?: Error): void {
    this.log.push(`${this.name}:complete ${hc.eventName} ${err?.message ?? '-'}`);
  }
}

class CompleteOnly extends UnimplementedHook {
  constructor(
    private readonly name: string,
    private readonly log: string[],
  ) {
    super();
  }
  complete(_hc: HookContext, err?: Error): void {
    this.log.push(`${this.name}:complete ${err?.message ?? '-'}`);
  }
}

// The entries logged strictly between `enter` and `exit`. Providers run concurrently, so
// pass `about` to keep only one provider's entries.
function between(log: string[], enter: string, exit: string, about?: string): string[] {
  const start = log.indexOf(enter);
  const end = log.indexOf(exit);
  expect(start).toBeGreaterThanOrEqual(0);
  expect(end).toBeGreaterThan(start);
  const inside = log.slice(start + 1, end);
  return about === undefined ? inside : inside.filter((l) => l.endsWith(` ${about}`));
}

describe('withCall, withProvider and complete', () => {
  it('runs later hooks, every provider and their stages inside the scopes', async () => {
    const log: string[] = [];
    const client = new Client({
      providers: [new LogProvider('ok', log), new LogProvider('failing', log, true)],
      hooks: [new PlainHook('first', log), new ScopeHook('otel', log), new PlainHook('last', log)],
    });

    await client.track({ name: 'Clicked' });

    // Before the scope hook, outside its call scope; everything after it, inside.
    expect(log.slice(0, 3)).toEqual(['first:before', 'otel:before', 'otel:enter call Clicked']);
    const call = between(log, 'otel:enter call Clicked', 'otel:exit call');
    expect(call[0]).toBe('last:before');
    expect(call[call.length - 1]).toBe('otel:complete Clicked -');
    expect(log.filter((l) => l.includes(':complete'))).toHaveLength(1);

    expect(between(log, 'otel:enter ok', 'otel:exit ok', 'ok')).toEqual([
      'provider ok',
      'last:after ok',
      'first:after ok',
      'otel:finally ok',
    ]);
    expect(between(log, 'otel:enter failing', 'otel:exit failing', 'failing')).toEqual([
      'provider failing',
      'otel:error failing',
      'otel:finally failing',
    ]);
  });

  it('completes, in reverse order, only the hooks whose before ran when one cancels', async () => {
    const log: string[] = [];
    const client = new Client({
      providers: [new LogProvider('p', log)],
      hooks: [
        new CompleteOnly('a', log),
        new ScopeHook('b', log),
        new PlainHook('sampler', log, new Error('sampled out')),
        new CompleteOnly('never', log),
      ],
    });

    await expect(client.track({ name: 'Clicked' })).rejects.toThrow('sampled out');
    expect(log).toEqual([
      'b:before',
      'b:enter call Clicked',
      'sampler:before',
      'b:complete Clicked sampled out',
      'a:complete sampled out',
      'b:exit call',
    ]);
  });

  it('a drop inside a withCall scope completes the hooks and resolves the call', async () => {
    const log: string[] = [];
    const client = new Client({
      providers: [new LogProvider('p', log)],
      hooks: [
        new ScopeHook('b', log),
        new PlainHook('consent', log, new EventDroppedError('no consent')),
      ],
    });

    const result = await client.trackDetailed({ name: 'Clicked' });
    expect(result).toMatchObject({ dropped: true, dropReason: 'no consent', success: [] });
    expect(log).toEqual([
      'b:before',
      'b:enter call Clicked',
      'consent:before',
      'b:complete Clicked event dropped: no consent',
      'b:exit call',
    ]);
  });

  it('completes with no providers and for every operation', async () => {
    const log: string[] = [];
    const client = new Client({ hooks: [new CompleteOnly('c', log)] });
    await client.track({ name: 'Clicked' });
    expect(log).toEqual(['c:complete -']);

    log.length = 0;
    client.addProvider(new LogProvider('p', log));
    await client.identify('user-1', {});
    expect(log).toEqual(['provider p', 'c:complete -']);
  });

  it('runs no stage for noop and draft events', async () => {
    const log: string[] = [];
    const client = new Client({
      providers: [new LogProvider('p', log)],
      hooks: [new CompleteOnly('c', log)],
    });
    await client.track({ name: 'Draft', status: 'draft' });
    await client.track({ name: 'Noop' }, { noop: true });
    expect(log).toEqual([]);
  });

  it('a complete that throws does not stop the others or the call', async () => {
    const log: string[] = [];
    class Throws extends UnimplementedHook {
      complete(): void {
        throw new Error('boom');
      }
    }
    const client = new Client({
      providers: [new LogProvider('p', log)],
      hooks: [new CompleteOnly('a', log), new Throws()],
    });
    await expect(client.track({ name: 'Clicked' })).resolves.toBeUndefined();
    expect(log).toEqual(['provider p', 'a:complete -']);
  });
});
