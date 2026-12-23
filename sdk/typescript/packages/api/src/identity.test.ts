import { afterEach, describe, it, expect } from 'vitest';
import { Client, setGlobalContext } from './client';
import { UnimplementedHook } from './hooks';
import type { Hook, HookContext, HookResult, EventEnvelope } from './hooks';
import type { AliasMessage, IdentifyMessage, Provider, ProviderMetadata } from './provider';

class CaptureProvider implements Provider {
  identifies: IdentifyMessage[] = [];
  aliases: AliasMessage[] = [];
  metadata(): ProviderMetadata {
    return {
      name: 'capture',
      version: '0.0.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }
  hooks(): Hook[] {
    return [];
  }
  async track(): Promise<void> {}
  async identify(m: IdentifyMessage): Promise<void> {
    this.identifies.push(m);
  }
  async group(): Promise<void> {}
  async page(): Promise<void> {}
  async alias(m: AliasMessage): Promise<void> {
    this.aliases.push(m);
  }
  async flush(): Promise<void> {}
  async shutdown(): Promise<void> {}
}

// Records the user ID each stage sees.
class UserHook extends UnimplementedHook {
  seenBefore: (string | undefined)[] = [];
  seenMessage: (string | undefined)[] = [];
  seenAfter: (string | undefined)[] = [];
  override async before(hc: HookContext): Promise<EventEnvelope | null> {
    this.seenBefore.push(hc.context.userId);
    this.seenMessage.push((hc.message as EventEnvelope).context.userId);
    return null;
  }
  override async after(hc: HookContext, _r: HookResult): Promise<void> {
    this.seenAfter.push(hc.context.userId);
  }
}

describe('identify and alias', () => {
  afterEach(() => setGlobalContext({}));

  it('give hooks the identified user when no context names one', async () => {
    const provider = new CaptureProvider();
    const hook = new UserHook();
    const client = new Client({ providers: [provider], hooks: [hook] });

    await client.identify('user-1', { plan: 'pro' });
    await client.alias('user-2', 'anon-1');
    await client.track({ name: 'Clicked' });

    for (const seen of [hook.seenBefore, hook.seenMessage, hook.seenAfter]) {
      expect(seen).toEqual(['user-1', 'user-2', undefined]);
    }
    expect(provider.identifies[0]?.userId).toBe('user-1');
    expect(provider.aliases[0]?.userId).toBe('user-2');
  });

  it('keep an ambient user', async () => {
    const provider = new CaptureProvider();
    const hook = new UserHook();
    const client = new Client({
      providers: [provider],
      hooks: [hook],
      context: { userId: 'ambient' },
    });

    await client.identify('user-1', {});
    await client.alias('user-2', 'anon-1');

    expect(hook.seenBefore).toEqual(['ambient', 'ambient']);
    // As before: identify sends the ambient user, alias the explicit one.
    expect(provider.identifies[0]?.userId).toBe('ambient');
    expect(provider.aliases[0]?.userId).toBe('user-2');
  });
});
