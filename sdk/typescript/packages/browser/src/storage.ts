// Storage is localStorage, or memory where that is blocked or full, so that nothing here throws.
export class Storage {
  private readonly memory = new Map<string, string>();

  // works is whether what is written now would still be there after a restart.
  works(): boolean {
    const key = 'event-spec.test';
    try {
      localStorage.setItem(key, key);
      localStorage.removeItem(key);
      return true;
    } catch {
      return false;
    }
  }

  get(key: string): string | undefined {
    const kept = this.memory.get(key);
    if (kept !== undefined) return kept;
    try {
      return localStorage.getItem(key) ?? undefined;
    } catch {
      return undefined;
    }
  }

  // set returns false if it could only keep the value in memory.
  set(key: string, value: string): boolean {
    try {
      localStorage.setItem(key, value);
      this.memory.delete(key);
      return true;
    } catch {
      this.memory.set(key, value);
      return false;
    }
  }

  remove(key: string): void {
    this.memory.delete(key);
    try {
      localStorage.removeItem(key);
    } catch {
      // Nothing can be stored there either.
    }
  }

  // keys returns the keys in localStorage that start with prefix.
  keys(prefix: string): string[] {
    const found: string[] = [];
    try {
      for (let i = 0; i < localStorage.length; i++) {
        const key = localStorage.key(i);
        if (key?.startsWith(prefix)) found.push(key);
      }
    } catch {
      // Blocked: there are none.
    }
    return found;
  }
}
