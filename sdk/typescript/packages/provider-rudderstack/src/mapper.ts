import type {
  AliasMessage,
  GroupMessage,
  IdentifyMessage,
  MessageContext,
  PageMessage,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';

// QueuedMessage is one call waiting in the queue.
export type QueuedMessage =
  | { op: 'track'; msg: TrackMessage }
  | { op: 'identify'; msg: IdentifyMessage }
  | { op: 'group'; msg: GroupMessage }
  | { op: 'page'; msg: PageMessage }
  | { op: 'alias'; msg: AliasMessage };

// Encoded is one call, encoded when it was made as the JSON of its RudderStack message
// around its sentAt, which is set when the message is sent: head ends with "sentAt": and
// tail starts with the comma after it. bytes is the message's size once sentAt is in.
export interface Encoded {
  head: string;
  tail: string;
  bytes: number;
}

// SENT_AT_BYTES is the size of a sentAt value as JSON: an ISO 8601 time in quotes.
const SENT_AT_BYTES = '"2006-01-02T15:04:05.000Z"'.length;

// encodeMessage encodes a queued call as a RudderStack message, in the Go provider's field
// order: type, messageId, channel, originalTimestamp and sentAt, then the IDs and the
// call's own fields, then context. As RudderStack's own SDKs do, it carries the call's time
// as originalTimestamp and the send time as sentAt, from which RudderStack corrects the
// time for the sender's clock skew; it sets no timestamp, which RudderStack would keep as
// sent. properties and traits are set, to an object, only for the calls that carry them;
// the other optional fields are left out when empty.
export function encodeMessage(q: QueuedMessage, channel: string): Encoded {
  const m = q.msg;
  const before = {
    type: q.op,
    messageId: m.messageId || randomUuid(),
    channel,
    originalTimestamp: timestamp(m.timestamp),
  };
  const after: Record<string, unknown> = {};
  const set = (k: string, v: string | undefined) => {
    if (v) after[k] = v;
  };
  set('userId', m.userId);
  switch (q.op) {
    case 'identify':
      set('anonymousId', q.msg.anonymousId);
      after.traits = q.msg.traits ?? {};
      break;
    case 'group':
      set('anonymousId', q.msg.anonymousId);
      set('groupId', q.msg.groupId);
      after.traits = q.msg.traits ?? {};
      break;
    case 'page':
      set('anonymousId', q.msg.anonymousId);
      set('name', q.msg.name);
      after.properties = q.msg.properties ?? {};
      break;
    case 'alias':
      set('previousId', q.msg.previousId);
      break;
    default:
      set('anonymousId', q.msg.anonymousId);
      set('event', q.msg.eventName);
      after.properties = q.msg.properties ?? {};
  }
  after.context = contextObject(m.context);
  const head = `${encode(before).slice(0, -1)},"sentAt":`;
  const tail = `,${encode(after).slice(1)}`;
  return { head, tail, bytes: byteLength(head) + SENT_AT_BYTES + byteLength(tail) };
}

// withSentAt is the message's JSON with its sentAt set.
export function withSentAt(e: Encoded, sentAt: string): string {
  return e.head + JSON.stringify(sentAt) + e.tail;
}

// checkMessage returns why RudderStack would reject a call for want of an ID, or
// undefined.
export function checkMessage(q: QueuedMessage): string | undefined {
  const noId = 'the call has neither a user ID nor an anonymous ID';
  switch (q.op) {
    case 'group':
      if (!q.msg.groupId) return 'group needs a group ID';
      return q.msg.userId || q.msg.anonymousId ? undefined : noId;
    case 'alias':
      return q.msg.userId && q.msg.previousId
        ? undefined
        : 'alias needs a user ID and a previous ID';
    default:
      return q.msg.userId || q.msg.anonymousId ? undefined : noId;
  }
}

// contextObject is the call's context in RudderStack's context object, whose keys and
// sub-keys are the ones the runtime collects: library, app, device, os, network and screen
// as they are, then locale, timezone, userAgent and ip, then the call's extra attributes,
// which don't replace a key already set.
export function contextObject(mc: MessageContext | undefined): Record<string, unknown> {
  const c = mc ?? {};
  const out: Record<string, unknown> = {};
  const maps: [string, Record<string, unknown> | undefined][] = [
    ['library', c.library],
    ['app', c.app],
    ['device', c.device],
    ['os', c.os],
    ['network', c.network],
    ['screen', c.screen],
  ];
  for (const [k, v] of maps) {
    if (v && Object.keys(v).length > 0) out[k] = v;
  }
  const strings: [string, string | undefined][] = [
    ['locale', c.locale],
    ['timezone', c.timezone],
    ['userAgent', c.userAgent],
    ['ip', c.ipAddress],
  ];
  for (const [k, v] of strings) {
    if (v) out[k] = v;
  }
  for (const [k, v] of Object.entries(c.extra ?? {})) {
    if (!Object.prototype.hasOwnProperty.call(out, k)) out[k] = v;
  }
  return out;
}

// timestamp is ISO 8601 in UTC with milliseconds; a missing or invalid time is now.
export function timestamp(t: Date | undefined): string {
  return (t && !Number.isNaN(t.getTime()) ? t : new Date()).toISOString();
}

// randomUuid returns a random UUID version 4, for a call without a message ID.
export function randomUuid(): string {
  const b = new Uint8Array(16);
  globalThis.crypto.getRandomValues(b);
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

// encode writes payload as JSON the way the other SDKs do: U+2028 and U+2029 are escaped,
// as JSON encoders that target JavaScript source do, and <, > and & are left as they are.
export function encode(payload: unknown): string {
  return JSON.stringify(payload)
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029');
}

const utf8 = new TextEncoder();

// byteLength is the size of s in UTF-8, as it is sent.
export function byteLength(s: string): number {
  return utf8.encode(s).length;
}
