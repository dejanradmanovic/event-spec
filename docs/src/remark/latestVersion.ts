import { readFileSync } from 'node:fs';
import { join } from 'node:path';

/**
 * Pages write `@@VERSION@@` wherever they need the current release ("0.5.2", without a
 * leading v). It is replaced at build time, in prose, inline code, code blocks and link
 * URLs, so install snippets never go stale.
 */
export const VERSION_TOKEN = '@@VERSION@@';

const REPO = 'dejanradmanovic/event-spec';
const SEMVER = /^\d+\.\d+\.\d+$/;

/**
 * Resolves the version the docs show, in this order:
 * 1. `EVENT_SPEC_VERSION`, when set (the deploy workflow can pass the version it released)
 * 2. the latest GitHub release, so the docs show what is actually published
 * 3. the newest released section of CHANGELOG.md, so an offline build still works
 */
export async function resolveLatestVersion(): Promise<string> {
  const fromEnv = process.env.EVENT_SPEC_VERSION?.replace(/^v/, '');
  if (fromEnv) {
    if (!SEMVER.test(fromEnv)) {
      throw new Error(`EVENT_SPEC_VERSION must be MAJOR.MINOR.PATCH, got "${fromEnv}"`);
    }
    return report(fromEnv, 'EVENT_SPEC_VERSION');
  }

  try {
    const token = process.env.GITHUB_TOKEN;
    const res = await fetch(`https://api.github.com/repos/${REPO}/releases/latest`, {
      headers: {
        Accept: 'application/vnd.github+json',
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      signal: AbortSignal.timeout(10_000),
    });
    if (res.ok) {
      const tag = String(((await res.json()) as { tag_name?: string }).tag_name ?? '');
      const version = tag.replace(/^v/, '');
      if (SEMVER.test(version)) return report(version, 'latest GitHub release');
    }
    console.warn(`[latest-version] GitHub releases API returned ${res.status}; using CHANGELOG.md`);
  } catch (err) {
    console.warn(`[latest-version] GitHub releases API unreachable (${String(err)}); using CHANGELOG.md`);
  }

  const changelog = readFileSync(join(__dirname, '..', '..', '..', 'CHANGELOG.md'), 'utf8');
  const match = changelog.match(/^## \[(\d+\.\d+\.\d+)\]/m);
  if (!match) throw new Error('no released version found in CHANGELOG.md');
  return report(match[1], 'CHANGELOG.md');
}

function report(version: string, source: string): string {
  console.log(`[latest-version] docs show version ${version} (from ${source})`);
  return version;
}

type Node = { type: string; value?: string; url?: string; children?: Node[] };

/**
 * Remark plugin replacing VERSION_TOKEN throughout a page. `options.version` is read when a
 * page is transformed, not when the plugin is registered: the config fills it in after
 * resolving the version.
 */
export function remarkLatestVersion(options: { version: string }) {
  const replace = (s: string) => {
    if (!options.version) throw new Error('remarkLatestVersion: version was not resolved');
    return s.split(VERSION_TOKEN).join(options.version);
  };
  const walk = (node: Node) => {
    if (typeof node.value === 'string' && node.value.includes(VERSION_TOKEN)) {
      node.value = replace(node.value);
    }
    if (typeof node.url === 'string' && node.url.includes(VERSION_TOKEN)) {
      node.url = replace(node.url);
    }
    node.children?.forEach(walk);
  };
  return (tree: Node) => walk(tree);
}
