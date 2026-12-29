// Publishes every package to npmjs, from the tarballs that pnpm packs. Run after `pnpm build`
// and after setting the version. Versions that npmjs already has are skipped, so a release
// that failed halfway can be run again.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const packagesDir = resolve(import.meta.dirname, '..', 'packages');
const registry = (process.env.npm_config_registry ?? 'https://registry.npmjs.org').replace(
  /\/$/,
  '',
);
const dir = mkdtempSync(join(tmpdir(), 'event-spec-publish-'));
const shell = process.platform === 'win32';

const published = async (name, version) => {
  const response = await fetch(`${registry}/${name.replace('/', '%2f')}/${version}`);
  if (response.ok) return true;
  if (response.status === 404) return false;
  throw new Error(`${registry} answered ${response.status} for ${name}@${version}`);
};

try {
  // `api` is the first by name, and the others need it.
  for (const folder of readdirSync(packagesDir).sort()) {
    const cwd = join(packagesDir, folder);
    const { name, version } = JSON.parse(readFileSync(join(cwd, 'package.json'), 'utf8'));
    if (await published(name, version)) {
      console.log(`${name}@${version} is already published`);
      continue;
    }
    const before = new Set(readdirSync(dir));
    // pnpm puts real versions in the place of `workspace:` and `catalog:`, which npm doesn't know.
    execFileSync('pnpm', ['pack', '--pack-destination', dir], { cwd, stdio: 'ignore', shell });
    const tarball = readdirSync(dir).find((file) => !before.has(file));
    execFileSync('npm', ['publish', `./${tarball}`, '--access', 'public'], {
      cwd: dir,
      stdio: 'inherit',
      shell,
    });
  }
} finally {
  rmSync(dir, { recursive: true, force: true });
}
