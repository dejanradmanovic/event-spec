// What git says about the workspace's files, from VS Code's built-in Git extension: whether a
// file differs from the last commit, and putting it back as it was committed. Without the Git
// extension, or outside a repository, no file has changes, so nothing can be reverted.
import * as vscode from 'vscode';

// The parts of the Git extension's API (extensions/git/src/api/git.d.ts, version 1) used here.
const enum Status {
  IndexAdded = 1,
  Untracked = 7,
  IntentToAdd = 9,
}

interface Change {
  readonly uri: vscode.Uri;
  readonly status: number;
}

interface RepositoryState {
  readonly indexChanges: Change[];
  readonly workingTreeChanges: Change[];
  readonly untrackedChanges?: Change[];
  readonly onDidChange: vscode.Event<void>;
}

interface Repository {
  readonly state: RepositoryState;
  // revert resets paths in the index to HEAD; clean discards their working tree changes.
  revert(paths: string[]): Promise<void>;
  clean(paths: string[]): Promise<void>;
  // status reads the repository's status again.
  status(): Promise<void>;
}

interface API {
  readonly repositories: Repository[];
  readonly onDidOpenRepository: vscode.Event<Repository>;
  getRepository(uri: vscode.Uri): Repository | null;
}

interface GitExtension {
  getAPI(version: 1): API;
}

// FileState is how a file differs from the last commit: changed since it, or never committed.
export type FileState = 'changed' | 'uncommitted';

export class GitChanges implements vscode.Disposable {
  private api: API | undefined;
  private readonly states = new Map<string, FileState>();
  private readonly changed = new vscode.EventEmitter<void>();
  private readonly disposables: vscode.Disposable[] = [this.changed];
  readonly onDidChange = this.changed.event;

  // start finds the Git extension; until it is found, and without it, no file has changes.
  async start(): Promise<void> {
    const extension = vscode.extensions.getExtension<GitExtension>('vscode.git');
    if (!extension) return;
    try {
      const git = extension.isActive ? extension.exports : await extension.activate();
      this.api = git.getAPI(1);
    } catch {
      return; // git is disabled, or not installed
    }
    const watch = (repo: Repository) =>
      this.disposables.push(repo.state.onDidChange(() => this.update()));
    this.api.repositories.forEach(watch);
    this.disposables.push(
      this.api.onDidOpenRepository((repo) => {
        watch(repo);
        this.update();
      }),
    );
    this.update();
  }

  // refresh has git read each repository's status again. The Git extension notices changes
  // through a file watcher, which can lag or miss a write: this catches it up, as after a
  // command writes a version file, so the views show it as uncommitted at once.
  async refresh(): Promise<void> {
    await Promise.all(
      (this.api?.repositories ?? []).map((repo) => repo.status().catch(() => undefined)),
    );
  }

  // state is how the file at uri differs from the last commit, if it does.
  state(uri: string): FileState | undefined {
    return this.states.get(key(vscode.Uri.parse(uri)));
  }

  // restore puts the file back as it was in the last commit, in the index and on disk.
  async restore(uri: vscode.Uri): Promise<void> {
    const repo = this.api?.getRepository(uri);
    if (!repo)
      throw new Error(`${vscode.workspace.asRelativePath(uri)} isn't in a git repository.`);
    await repo.revert([uri.fsPath]);
    await repo.clean([uri.fsPath]);
  }

  private update(): void {
    this.states.clear();
    for (const repo of this.api?.repositories ?? []) {
      const { indexChanges, workingTreeChanges, untrackedChanges = [] } = repo.state;
      for (const change of [...indexChanges, ...workingTreeChanges, ...untrackedChanges]) {
        const k = key(change.uri);
        const isNew =
          change.status === Status.Untracked ||
          change.status === Status.IndexAdded ||
          change.status === Status.IntentToAdd;
        // A file added to the index and changed again is still uncommitted.
        if (isNew || !this.states.has(k)) this.states.set(k, isNew ? 'uncommitted' : 'changed');
      }
    }
    this.changed.fire();
  }

  dispose(): void {
    for (const d of this.disposables) d.dispose();
  }
}

// key compares file URIs the way the file system does: on Windows and macOS, case-insensitively.
function key(uri: vscode.Uri): string {
  const p = uri.fsPath;
  return process.platform === 'linux' ? p : p.toLowerCase();
}
