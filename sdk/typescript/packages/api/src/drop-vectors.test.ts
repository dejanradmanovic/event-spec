/// <reference types="node" />
// The drop cases are shared by every SDK: hooks/testdata/drop_vectors.json at the repo root
// (analytics/drop_vectors_test.go runs them for Go). Change them there.
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Client } from './client';
import type { DispatchResult } from './client';
import { EventDroppedError, UnimplementedHook } from './hooks';
import type { EventEnvelope, Hook, HookContext } from './hooks';
import { NoopProvider } from './noop';
import type { IdentifyMessage, TrackMessage } from './provider';

interface DropVector {
  name: string;
  operation: 'track' | 'identify';
  hooks: string[];
  expect: {
    error: boolean;
    dropped: boolean;
    reason: string;
    before_calls: number;
    provider_calls: number;
  };
}

const vectors = JSON.parse(
  readFileSync(
    fileURLToPath(new URL('../../../../../hooks/testdata/drop_vectors.json', import.meta.url)),
    'utf8',
  ),
) as DropVector[];

// CountingProvider counts the calls it is sent.
class CountingProvider extends NoopProvider {
  calls = 0;

  override async track(_msg: TrackMessage): Promise<void> {
    this.calls++;
  }

  override async identify(_msg: IdentifyMessage): Promise<void> {
    this.calls++;
  }
}

// ActingHook acts out one of a vector's actions in before: "pass", "drop:<reason>" or
// "fail:<message>".
class ActingHook extends UnimplementedHook {
  constructor(
    private readonly action: string,
    private readonly counter: { before: number },
  ) {
    super();
  }

  override async before(_hc: HookContext): Promise<EventEnvelope | null> {
    this.counter.before++;
    if (this.action.startsWith('drop:')) throw new EventDroppedError(this.action.slice(5));
    if (this.action.startsWith('fail:')) throw new Error(this.action.slice(5));
    return null;
  }
}

// CompleteRecorder records the error the complete stage receives.
class CompleteRecorder extends UnimplementedHook {
  err?: Error;

  complete(_hc: HookContext, err?: Error): void {
    this.err = err;
  }
}

describe('drop vectors', () => {
  it('loads the shared cases', () => {
    expect(vectors.length).toBeGreaterThan(0);
  });

  for (const v of vectors) {
    it(v.name, async () => {
      const counter = { before: 0 };
      const recorder = new CompleteRecorder();
      const hooks: Hook[] = [recorder, ...v.hooks.map((a) => new ActingHook(a, counter))];
      const provider = new CountingProvider();
      const client = new Client({ providers: [provider], hooks });

      let threw = false;
      let result: DispatchResult | undefined;
      try {
        if (v.operation === 'track') {
          result = await client.trackDetailed({ name: 'Clicked' });
        } else {
          await client.identify('user-1', {});
        }
      } catch {
        threw = true;
      }

      expect(threw).toBe(v.expect.error);
      if (result) {
        expect(result.dropped).toBe(v.expect.dropped);
        expect(result.dropReason).toBe(v.expect.reason);
      }
      expect(recorder.err instanceof EventDroppedError).toBe(v.expect.dropped);
      const reason = recorder.err instanceof EventDroppedError ? recorder.err.reason : '';
      expect(reason).toBe(v.expect.reason);
      expect(counter.before).toBe(v.expect.before_calls);
      expect(provider.calls).toBe(v.expect.provider_calls);
    });
  }
});
