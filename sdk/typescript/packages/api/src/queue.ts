export type OverflowPolicy = 'drop_oldest' | 'drop_newest';

export interface QueueOptions {
  maxSize?: number;
  batchSize?: number;
  flushIntervalMs?: number;
  overflowPolicy?: OverflowPolicy;
}

export type FlushCallback<T> = (items: T[]) => Promise<void>;

// EventQueue is a generic event buffer with configurable batching and overflow policies.
// Provider implementations use this to buffer events before sending them in batches.
export class EventQueue<T> {
  private readonly items: T[] = [];
  private readonly maxSize: number;
  private readonly batchSize: number;
  private readonly flushIntervalMs: number;
  private readonly overflowPolicy: OverflowPolicy;
  private readonly onFlush: FlushCallback<T>;
  private timer: ReturnType<typeof setInterval> | undefined;
  // Batches taken from items whose onFlush hasn't settled yet.
  private readonly sending = new Set<Promise<void>>();

  constructor(onFlush: FlushCallback<T>, opts: QueueOptions = {}) {
    this.onFlush = onFlush;
    this.maxSize = opts.maxSize ?? 10000;
    this.batchSize = opts.batchSize ?? 100;
    this.flushIntervalMs = opts.flushIntervalMs ?? 10000;
    this.overflowPolicy = opts.overflowPolicy ?? 'drop_oldest';

    if (this.flushIntervalMs > 0) {
      this.timer = setInterval(() => {
        this.background(this.flushAll());
      }, this.flushIntervalMs);
    }
  }

  enqueue(item: T): void {
    if (this.items.length >= this.maxSize) {
      if (this.overflowPolicy === 'drop_oldest') {
        this.items.shift();
      } else {
        return;
      }
    }
    this.items.push(item);
    if (this.items.length >= this.batchSize) {
      this.background(this.flush());
    }
  }

  // background runs a flush nobody waits for. Its failure is dropped, as the batch is: an
  // unhandled rejection would end a Node process. flush() and flushAll() still throw.
  private background(p: Promise<void>): void {
    p.catch(() => {});
  }

  async flush(): Promise<void> {
    if (this.items.length === 0) return;
    const sent = this.onFlush(this.items.splice(0, this.batchSize));
    this.sending.add(sent);
    try {
      await sent;
    } finally {
      this.sending.delete(sent);
    }
  }

  // flushAll sends everything buffered, and waits for batches already on their way as well,
  // so a process can end after it. It throws only for the batches it sent itself.
  async flushAll(): Promise<void> {
    while (this.items.length > 0) {
      await this.flush();
    }
    await Promise.allSettled(this.sending);
  }

  // drain takes everything buffered out of the queue without sending it.
  drain(): T[] {
    return this.items.splice(0);
  }

  async shutdown(): Promise<void> {
    if (this.timer !== undefined) {
      clearInterval(this.timer);
      this.timer = undefined;
    }
    await this.flushAll();
  }

  get size(): number {
    return this.items.length;
  }
}
