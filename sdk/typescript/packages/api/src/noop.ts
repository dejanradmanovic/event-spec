import type { Hook } from './hooks';
import type {
  AliasMessage,
  GroupMessage,
  IdentifyMessage,
  PageMessage,
  Provider,
  ProviderMetadata,
  TrackMessage,
} from './provider';

// NoopProvider accepts every call and discards it. Use it as a safe default when
// analytics is disabled, in local development, or in tests that only exercise hooks.
export class NoopProvider implements Provider {
  metadata(): ProviderMetadata {
    return {
      name: 'noop',
      version: '0.1.0',
      capabilities: { track: true, identify: true, group: true, page: true, alias: true },
    };
  }

  hooks(): Hook[] {
    return [];
  }

  async track(_msg: TrackMessage): Promise<void> {}

  async identify(_msg: IdentifyMessage): Promise<void> {}

  async group(_msg: GroupMessage): Promise<void> {}

  async page(_msg: PageMessage): Promise<void> {}

  async alias(_msg: AliasMessage): Promise<void> {}

  async flush(): Promise<void> {}

  async shutdown(): Promise<void> {}
}
