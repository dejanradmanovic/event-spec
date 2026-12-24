import type {
  GroupMessage,
  IdentifyMessage,
  MessageContext,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import type { MixpanelApi } from './config';
import { insertId } from './uuid';

// QueuedMessage is one call waiting in the queue.
export type QueuedMessage =
  | { op: 'track'; msg: TrackMessage }
  | { op: 'identify'; msg: IdentifyMessage }
  | { op: 'group'; msg: GroupMessage };

// ImportEvent is one event for /track or /import.
export interface ImportEvent {
  event: string;
  properties: Record<string, unknown>;
}

// Mapped is a batch's calls, split by the API each goes to, each list in call order:
// events for /import, user profile updates for /engage and group profile updates for
// /groups.
export interface Mapped {
  events: ImportEvent[];
  profiles: Record<string, unknown>[];
  groups: Record<string, unknown>[];
}

// checkMessage returns why Mixpanel would reject a call for want of an ID, or undefined.
export function checkMessage(q: QueuedMessage): string | undefined {
  switch (q.op) {
    case 'identify':
      return q.msg.userId ? undefined : 'identify needs a user ID';
    case 'group':
      return q.msg.groupId ? undefined : 'group needs a group ID';
    default:
      return undefined;
  }
}

// mapBatch converts queued calls to Mixpanel requests. For /track, each event carries the
// project token.
export function mapBatch(
  items: QueuedMessage[],
  token: string,
  groupKey: string,
  api: MixpanelApi,
): Mapped {
  const out: Mapped = { events: [], profiles: [], groups: [] };
  for (const q of items) {
    switch (q.op) {
      case 'identify':
        out.profiles.push({
          $token: token,
          $distinct_id: q.msg.userId,
          $set: q.msg.traits ?? {},
        });
        break;
      case 'group':
        out.groups.push({
          $token: token,
          $group_key: groupKey,
          $group_id: q.msg.groupId,
          $set: q.msg.traits ?? {},
        });
        if (q.msg.userId) {
          // Makes the user a member of the group, as Mixpanel's own SDKs do.
          out.profiles.push({
            $token: token,
            $distinct_id: q.msg.userId,
            $union: { [groupKey]: [q.msg.groupId] },
          });
        }
        break;
      default: {
        const ev = trackEvent(q.msg, api);
        if (api === 'track') ev.properties.token = token;
        out.events.push(ev);
      }
    }
  }
  return out;
}

// trackEvent converts a track call to a Mixpanel event.
export function trackEvent(m: TrackMessage, api: MixpanelApi): ImportEvent {
  const props = contextProperties(m.properties, m.context, api);
  const t = m.timestamp && !Number.isNaN(m.timestamp.getTime()) ? m.timestamp : new Date();
  props.time = t.getTime();
  props.distinct_id = m.userId || m.anonymousId || '';
  props.$insert_id = insertId(m.messageId);
  // Simplified ID Merge links the anonymous and the identified user through these.
  if (m.userId) props.$user_id = m.userId;
  if (m.anonymousId) props.$device_id = m.anonymousId;
  return { event: m.eventName, properties: props };
}

// contextProperties copies props and adds the call's context as Mixpanel's default
// properties, and its extra attributes as they are. A property the call sets keeps its
// value: the client has already resolved it by the event's property_priority.
export function contextProperties(
  props: Record<string, unknown> | undefined,
  mc: MessageContext | undefined,
  api: MixpanelApi,
): Record<string, unknown> {
  const out: Record<string, unknown> = { ...(props ?? {}) };
  const c = mc ?? {};
  const standard: [string, unknown][] = [
    ['mp_lib', c.library?.name],
    ['$lib_version', c.library?.version],
    ['$app_version_string', c.app?.version],
    ['$app_build_number', c.app?.build],
    ['$manufacturer', c.device?.manufacturer],
    ['$model', c.device?.model],
    ['$device', c.device?.name],
    ['$os', c.os?.name],
    ['$os_version', c.os?.version],
    ['$screen_width', c.screen?.width],
    ['$screen_height', c.screen?.height],
    ['$wifi', c.network?.wifi],
    ['$carrier', c.network?.carrier],
    ['$mp_user_agent', c.userAgent],
    // Without one, /import would place the event at the sender's address: a server's.
    // /track places it at the request's address, which in a browser is the user's.
    ['ip', c.ipAddress || (api === 'import' ? '0' : undefined)],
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
