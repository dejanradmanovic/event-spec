// Runs the end-to-end suite in a VS Code that @vscode/test-electron downloads, on a copy of
// test/fixture, with the event-spec named by EVENT_SPEC (default: event-spec on PATH).
import { cpSync, mkdirSync, mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import * as path from 'node:path';
import { runTests } from '@vscode/test-electron';

async function main(): Promise<void> {
  const extension = path.resolve(__dirname, '../../..');
  const workspace = mkdtempSync(path.join(tmpdir(), 'event-spec-vscode-'));
  cpSync(path.join(extension, 'test', 'fixture'), workspace, { recursive: true });
  mkdirSync(path.join(workspace, '.vscode'));
  writeFileSync(
    path.join(workspace, '.vscode', 'settings.json'),
    JSON.stringify({ 'eventSpec.server.path': process.env.EVENT_SPEC ?? '' }),
  );
  await runTests({
    version: process.env.VSCODE_VERSION ?? 'stable',
    extensionDevelopmentPath: extension,
    extensionTestsPath: path.join(__dirname, 'suite', 'index.js'),
    launchArgs: [workspace, '--disable-extensions', '--disable-workspace-trust'],
  });
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
