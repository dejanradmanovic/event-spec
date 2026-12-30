// Type-checks an import from every published package in a project outside the workspace,
// installed from the packed tarballs as a user would get them: ESM and CJS, under the
// `bundler` and `node16` module resolution. Run after `pnpm build`.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const root = resolve(import.meta.dirname, '..');
const packagesDir = join(root, 'packages');
const tsc = createRequire(join(packagesDir, 'api', 'package.json')).resolve('typescript/bin/tsc');
const dir = mkdtempSync(join(tmpdir(), 'event-spec-consumer-'));
const shell = process.platform === 'win32';

const run = (cmd, args, cwd, stdio = 'inherit') => execFileSync(cmd, args, { cwd, stdio, shell });

try {
  const dependencies = { '@opentelemetry/api': '^1.0.0' };
  for (const name of readdirSync(packagesDir)) {
    const before = new Set(readdirSync(dir));
    run('pnpm', ['pack', '--pack-destination', dir], join(packagesDir, name), 'ignore');
    const tarball = readdirSync(dir).find((f) => !before.has(f));
    const manifest = createRequire(join(packagesDir, name, 'package.json'))('./package.json');
    dependencies[manifest.name] = `file:./${tarball}`;
  }
  writeFileSync(
    join(dir, 'package.json'),
    JSON.stringify({ name: 'consumer', private: true, dependencies }, null, 2),
  );
  run('npm', ['install', '--no-audit', '--no-fund', '--loglevel=error'], dir);

  const source = `import { Client } from '@event-spec/api';
import type { Hook, Provider } from '@event-spec/api';
import { LoggingHook } from '@event-spec/hooks-logging';
import { BrowserDevice } from '@event-spec/browser';
import { OtelHook } from '@event-spec/hooks-otel';
import { EventSpecProvider } from '@event-spec/provider-event-spec';
import { AmplitudeProvider } from '@event-spec/provider-amplitude';
import { EU_HOST, PostHogProvider } from '@event-spec/provider-posthog';
import { MixpanelProvider } from '@event-spec/provider-mixpanel';
import { SegmentProvider } from '@event-spec/provider-segment';
import { RudderStackProvider } from '@event-spec/provider-rudderstack';

const device = new BrowserDevice({ maxStoredEvents: 100 });
const providers: Provider[] = [
  new AmplitudeProvider({ apiKey: 'key' }),
  new PostHogProvider({ apiKey: 'phc_key', host: EU_HOST }),
  new MixpanelProvider({ apiKey: 'token' }),
  new SegmentProvider({ apiKey: 'write-key' }),
  new RudderStackProvider({ apiKey: 'write-key', dataPlaneUrl: 'https://example.dataplane.rudderstack.com' }),
  new EventSpecProvider({ baseURL: 'https://events.example.com', apiKey: 'key', source: 'web', eventStore: device.eventStore() }),
];
const hooks: Hook[] = [device.hook, new LoggingHook({ level: 'info' }), new OtelHook({ userId: false })];
export const client: Client = new Client({ providers, hooks });

// The declarations are real types, not \`any\`: a missing required option is an error.
// @ts-expect-error apiKey is required
new AmplitudeProvider({});
`;
  for (const file of ['bundler.ts', 'esm.mts', 'cjs.cts']) writeFileSync(join(dir, file), source);

  const compilerOptions = {
    strict: true,
    noEmit: true,
    skipLibCheck: false,
    target: 'ES2022',
    lib: ['ES2022', 'DOM'],
    types: [],
  };
  const configs = {
    'tsconfig.bundler.json': {
      compilerOptions: { ...compilerOptions, module: 'esnext', moduleResolution: 'bundler' },
      files: ['bundler.ts'],
    },
    'tsconfig.node16.json': {
      compilerOptions: { ...compilerOptions, module: 'node16', moduleResolution: 'node16' },
      files: ['esm.mts', 'cjs.cts'],
    },
  };
  for (const [file, config] of Object.entries(configs)) {
    writeFileSync(join(dir, file), JSON.stringify(config, null, 2));
    console.log(`tsc -p ${file}`);
    run(process.execPath, [tsc, '-p', file], dir);
  }
  console.log('Every package type-checks from a consumer project.');
} finally {
  rmSync(dir, { recursive: true, force: true });
}
