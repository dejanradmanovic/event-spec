import { describe, it, expect } from 'vitest';
import { Client } from './client';
import { NoopProvider } from './noop';

describe('NoopProvider', () => {
  it('reports every capability under the name noop', () => {
    const meta = new NoopProvider().metadata();
    expect(meta.name).toBe('noop');
    expect(meta.capabilities).toEqual({
      track: true,
      identify: true,
      group: true,
      page: true,
      alias: true,
    });
  });

  it('accepts every operation through a client', async () => {
    const client = new Client({ providers: [new NoopProvider()] });
    const result = await client.trackDetailed({
      name: 'Order Completed',
      properties: { total: 1 },
    });
    expect(result.failed).toEqual([]);
    expect(result.success.map((r) => r.providerName)).toEqual(['noop']);
    await client.identify('u1', { plan: 'pro' });
    await client.group('g1', {});
    await client.page('Home', {});
    await client.alias('u1', 'anon');
    await client.flush();
    await client.shutdown();
  });

  it('has no provider hooks', () => {
    expect(new NoopProvider().hooks()).toEqual([]);
  });
});
