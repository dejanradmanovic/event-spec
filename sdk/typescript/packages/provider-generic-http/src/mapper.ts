import type {
  AliasMessage,
  GroupMessage,
  IdentifyMessage,
  MessageContext,
  PageMessage,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import type { Operation } from './config';

// QueuedMessage is one call waiting in the queue.
export type QueuedMessage =
  | { op: 'track'; msg: TrackMessage }
  | { op: 'identify'; msg: IdentifyMessage }
  | { op: 'group'; msg: GroupMessage }
  | { op: 'page'; msg: PageMessage }
  | { op: 'alias'; msg: AliasMessage };

// WireEvent is one event as the HTTP contract defines it, with its fields in the contract's
// order. Fields an operation doesn't have are left out.
export type WireEvent = Record<string, unknown> & { type: Operation };

// timestamp formats d in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z.
function timestamp(d: Date | undefined): string {
  return (d && !Number.isNaN(d.getTime()) ? d : new Date()).toISOString();
}

// put sets key unless value is an empty string or undefined.
function put(ev: Record<string, unknown>, key: string, value: string | undefined): void {
  if (value) ev[key] = value;
}

export function mapMessage(q: QueuedMessage): WireEvent {
  const ev: WireEvent = { type: q.op };
  put(ev, 'message_id', q.msg.messageId);
  ev.timestamp = timestamp(q.msg.timestamp);
  switch (q.op) {
    case 'track':
      put(ev, 'event_name', q.msg.eventName);
      put(ev, 'user_id', q.msg.userId);
      put(ev, 'anonymous_id', q.msg.anonymousId);
      ev.properties = q.msg.properties ?? {};
      break;
    case 'identify':
      put(ev, 'user_id', q.msg.userId);
      put(ev, 'anonymous_id', q.msg.anonymousId);
      ev.traits = q.msg.traits ?? {};
      break;
    case 'group':
      put(ev, 'user_id', q.msg.userId);
      put(ev, 'anonymous_id', q.msg.anonymousId);
      put(ev, 'group_id', q.msg.groupId);
      ev.traits = q.msg.traits ?? {};
      break;
    case 'page':
      ev.name = q.msg.name ?? '';
      put(ev, 'user_id', q.msg.userId);
      put(ev, 'anonymous_id', q.msg.anonymousId);
      ev.properties = q.msg.properties ?? {};
      break;
    case 'alias':
      put(ev, 'user_id', q.msg.userId);
      put(ev, 'previous_id', q.msg.previousId);
      break;
  }
  ev.context = mapContext(q.msg.context ?? {});
  return ev;
}

// mapContext flattens the message context into one object. Its standard fields keep their
// usual names (library, app, device, os, network, screen, locale, timezone, user_agent, ip);
// any other context property sits beside them under its own key, and a standard field wins
// over a property of the same name.
export function mapContext(mc: MessageContext): Record<string, unknown> {
  const out: Record<string, unknown> = { ...(mc.extra ?? {}) };
  const objects: Record<string, Record<string, unknown> | undefined> = {
    library: mc.library,
    app: mc.app,
    device: mc.device,
    os: mc.os,
    network: mc.network,
    screen: mc.screen,
  };
  for (const [k, v] of Object.entries(objects)) {
    if (v && Object.keys(v).length > 0) out[k] = v;
  }
  const strings: Record<string, string | undefined> = {
    locale: mc.locale,
    timezone: mc.timezone,
    user_agent: mc.userAgent,
    ip: mc.ipAddress,
  };
  for (const [k, v] of Object.entries(strings)) {
    if (v) out[k] = v;
  }
  return out;
}

// encode writes payload as JSON the way the other SDKs do: U+2028 and U+2029 are escaped,
// as JSON encoders that target JavaScript source do, and <, > and & are left as they are.
export function encode(payload: unknown): string {
  return JSON.stringify(payload)
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029');
}
