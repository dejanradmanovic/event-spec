import type {
  AliasMessage,
  GroupMessage,
  IdentifyMessage,
  MessageContext,
  PageMessage,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import { eventUuid } from './uuid';

// QueuedMessage is one call waiting in the queue.
export type QueuedMessage =
  | { op: 'track'; msg: TrackMessage }
  | { op: 'identify'; msg: IdentifyMessage }
  | { op: 'group'; msg: GroupMessage }
  | { op: 'page'; msg: PageMessage }
  | { op: 'alias'; msg: AliasMessage };

// PostHogEvent is one PostHog event, in the field order PostHog's own SDKs write.
export interface PostHogEvent {
  event: string;
  uuid: string;
  distinct_id: string;
  timestamp: string;
  properties: Record<string, unknown>;
}

// timestamp formats d in UTC with millisecond precision, as 2026-01-01T12:00:00.123Z.
export function timestamp(d: Date | undefined): string {
  return (d && !Number.isNaN(d.getTime()) ? d : new Date()).toISOString();
}

function distinctId(userId: string | undefined, anonymousId: string | undefined): string {
  return userId || anonymousId || '';
}

// checkMessage returns why PostHog would drop a call for want of an ID, or undefined.
export function checkMessage(q: QueuedMessage): string | undefined {
  switch (q.op) {
    case 'identify':
      return q.msg.userId ? undefined : 'identify needs a user ID';
    case 'group':
      return q.msg.groupId ? undefined : 'group needs a group ID';
    case 'alias':
      return q.msg.userId && q.msg.previousId
        ? undefined
        : 'alias needs a user ID and a previous ID';
    default:
      return distinctId(q.msg.userId, q.msg.anonymousId)
        ? undefined
        : 'the call has neither a user ID nor an anonymous ID';
  }
}

// mapMessage converts a queued call to a PostHog event.
export function mapMessage(q: QueuedMessage, groupType: string): PostHogEvent {
  const ev = (event: string, id: string, properties: Record<string, unknown>): PostHogEvent => ({
    event,
    uuid: eventUuid(q.msg.messageId),
    distinct_id: id,
    timestamp: timestamp(q.msg.timestamp),
    properties,
  });
  switch (q.op) {
    case 'identify': {
      const m = q.msg;
      const props = contextProperties(undefined, m.context);
      props.$set = m.traits ?? {};
      if (m.userId && m.anonymousId && m.anonymousId !== m.userId) {
        // Merges the anonymous person into the identified one.
        props.$anon_distinct_id = m.anonymousId;
      }
      return ev('$identify', distinctId(m.userId, m.anonymousId), props);
    }
    case 'group': {
      const m = q.msg;
      const props = contextProperties(undefined, m.context);
      props.$group_type = groupType;
      props.$group_key = m.groupId;
      props.$group_set = m.traits ?? {};
      return ev(
        '$groupidentify',
        distinctId(m.userId, m.anonymousId) || `$${groupType}_${m.groupId}`,
        props,
      );
    }
    case 'page': {
      const m = q.msg;
      const props = contextProperties(m.properties, m.context);
      const url = m.properties?.url;
      if (typeof url === 'string' && url) setDefault(props, '$current_url', url);
      const path = m.properties?.path;
      if (typeof path === 'string' && path) setDefault(props, '$pathname', path);
      if (m.name) setDefault(props, 'name', m.name);
      return ev('$pageview', distinctId(m.userId, m.anonymousId), props);
    }
    case 'alias': {
      const m = q.msg;
      const props = contextProperties(undefined, m.context);
      props.alias = m.previousId;
      return ev('$create_alias', m.userId, props);
    }
    default: {
      const m = q.msg;
      return ev(
        m.eventName,
        distinctId(m.userId, m.anonymousId),
        contextProperties(m.properties, m.context),
      );
    }
  }
}

// contextProperties copies props and adds the call's context as PostHog's standard
// properties, and its extra attributes as they are. A property the call sets keeps its
// value: the client has already resolved it by the event's property_priority.
export function contextProperties(
  props: Record<string, unknown> | undefined,
  mc: MessageContext | undefined,
): Record<string, unknown> {
  const out: Record<string, unknown> = { ...(props ?? {}) };
  const c = mc ?? {};
  const standard: [string, unknown][] = [
    ['$lib', c.library?.name],
    ['$lib_version', c.library?.version],
    ['$app_name', c.app?.name],
    ['$app_version', c.app?.version],
    ['$app_build', c.app?.build],
    ['$app_namespace', c.app?.namespace],
    ['$device_manufacturer', c.device?.manufacturer],
    ['$device_model', c.device?.model],
    ['$device_name', c.device?.name],
    ['$device_type', c.device?.type],
    ['$os_name', c.os?.name],
    ['$os_version', c.os?.version],
    ['$screen_width', c.screen?.width],
    ['$screen_height', c.screen?.height],
    ['$network_wifi', c.network?.wifi],
    ['$network_cellular', c.network?.cellular],
    ['$network_carrier', c.network?.carrier],
    ['$locale', c.locale],
    ['$timezone', c.timezone],
    ['$raw_user_agent', c.userAgent],
    ['$ip', c.ipAddress],
  ];
  for (const [k, v] of standard) {
    if (v !== undefined && v !== null && v !== '') setDefault(out, k, v);
  }
  for (const [k, v] of Object.entries(c.extra ?? {})) setDefault(out, k, v);
  return out;
}

function setDefault(m: Record<string, unknown>, k: string, v: unknown): void {
  if (!Object.prototype.hasOwnProperty.call(m, k)) m[k] = v;
}

// encode writes payload as JSON the way the other SDKs do: U+2028 and U+2029 are escaped,
// as JSON encoders that target JavaScript source do, and <, > and & are left as they are.
export function encode(payload: unknown): string {
  return JSON.stringify(payload)
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029');
}
