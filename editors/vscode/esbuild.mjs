// Bundles the extension (Node, for the extension host) and the form editor's webview script
// (a browser IIFE). --production minifies; --watch rebuilds on change; --e2e also compiles the
// end-to-end tests into test/e2e/out.
import * as esbuild from 'esbuild';

const production = process.argv.includes('--production');
const watch = process.argv.includes('--watch');

if (process.argv.includes('--e2e')) {
  await esbuild.build({
    entryPoints: ['test/e2e/run.ts', 'test/e2e/suite/*.ts'],
    outbase: 'test/e2e',
    outdir: 'test/e2e/out',
    platform: 'node',
    format: 'cjs',
    target: 'es2022',
    logLevel: 'info',
  });
}

const builds = [
  {
    entryPoints: ['src/extension.ts'],
    outfile: 'dist/extension.js',
    platform: 'node',
    format: 'cjs',
    external: ['vscode'],
  },
  {
    entryPoints: ['webview/main.ts'],
    outfile: 'dist/webview.js',
    platform: 'browser',
    format: 'iife',
  },
];

for (const options of builds) {
  const ctx = await esbuild.context({
    ...options,
    bundle: true,
    minify: production,
    sourcemap: !production,
    target: 'es2022',
    logLevel: 'info',
  });
  if (watch) {
    await ctx.watch();
  } else {
    await ctx.rebuild();
    await ctx.dispose();
  }
}
