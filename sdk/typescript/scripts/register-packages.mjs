// Prepares packages that npmjs doesn't have yet for their first release. npm only lets the
// release workflow publish a package that exists, so this publishes an empty version 0.0.0 of
// it and then trusts the workflow. Needs npm 11.15 or later, and `npm login` as an owner of the
// @event-spec organization. The first release has to follow within 2 days.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout } from 'node:timers/promises';

const packagesDir = resolve(import.meta.dirname, '..', 'packages');
const registry = (process.env.npm_config_registry ?? 'https://registry.npmjs.org').replace(
  /\/$/,
  '',
);
const shell = process.platform === 'win32';
const npm = (args, cwd) => execFileSync('npm', args, { cwd, stdio: 'inherit', shell });

const untrusted = [];
for (const folder of readdirSync(packagesDir).sort()) {
  const manifest = JSON.parse(readFileSync(join(packagesDir, folder, 'package.json'), 'utf8'));
  const { name, description, license, homepage, repository } = manifest;
  const response = await fetch(`${registry}/${name.replace('/', '%2f')}`);
  if (!response.ok && response.status !== 404) {
    throw new Error(`${registry} answered ${response.status} for ${name}`);
  }
  const versions = response.ok ? Object.keys((await response.json()).versions) : [];
  if (versions.some((version) => version !== '0.0.0')) {
    console.log(`${name} has releases already`);
    continue;
  }

  const dir = mkdtempSync(join(tmpdir(), 'event-spec-register-'));
  try {
    if (versions.length === 0) {
      const placeholder = { name, version: '0.0.0', description, license, homepage, repository };
      writeFileSync(join(dir, 'package.json'), JSON.stringify(placeholder, null, 2));
      writeFileSync(join(dir, 'README.md'), `# ${name}\n\nThe first release follows shortly.\n`);
      npm(['publish', '--access', 'public'], dir);
    }
    const trust = [
      '--repo',
      'dejanradmanovic/event-spec',
      '--file',
      'release.yml',
      '--allow-publish',
    ];
    try {
      npm(['trust', 'github', name, ...trust, '--yes'], dir);
    } catch {
      untrusted.push(name); // Also when an earlier run did it already.
    }
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
  await setTimeout(2000); // npm asks for this between calls.
}
if (untrusted.length > 0) {
  console.error(`npm didn't accept the workflow for these. Check them with npm trust list <name>:`);
  console.error(untrusted.join('\n'));
  process.exitCode = 1;
}
