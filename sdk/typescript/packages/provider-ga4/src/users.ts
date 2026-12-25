// Users keeps each identified user's traits, to send as user_properties with the user's
// later events. A user is keyed by user ID, or by anonymous ID when there is none. Past
// max users, the one identified or seen longest ago is forgotten.
export class Users {
  // In use order: the first key is the one used longest ago.
  readonly #props = new Map<string, Record<string, unknown>>();

  constructor(private readonly max: number) {}

  // merge adds traits to the user's, a trait replacing one of the same name.
  merge(key: string, traits: Record<string, unknown>): void {
    if (!key || Object.keys(traits).length === 0) return;
    const next = { ...this.#props.get(key), ...traits };
    this.#touch(key, next);
  }

  // get returns the user's traits, which the caller must not change.
  get(key: string): Record<string, unknown> | undefined {
    if (!key) return undefined;
    const p = this.#props.get(key);
    if (p) this.#touch(key, p);
    return p;
  }

  get size(): number {
    return this.#props.size;
  }

  #touch(key: string, props: Record<string, unknown>): void {
    this.#props.delete(key);
    this.#props.set(key, props);
    while (this.#props.size > this.max) {
      const oldest = this.#props.keys().next().value as string;
      this.#props.delete(oldest);
    }
  }
}

export function userKey(userId: string, anonymousId: string): string {
  if (userId) return `u:${userId}`;
  if (anonymousId) return `a:${anonymousId}`;
  return '';
}
