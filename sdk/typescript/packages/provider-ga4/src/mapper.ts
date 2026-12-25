import type {
  IdentifyMessage,
  MessageContext,
  PageMessage,
  TrackMessage,
} from '@dejanradmanovic/event-spec-api';
import { MAX_PARAMS } from './config';

const MAX_NAME_LENGTH = 40;
const MAX_USER_PROPERTY_NAME_LENGTH = 24;
const MAX_USER_PROPERTY_VALUE_LENGTH = 36;

// The form of an event, parameter and user property name.
const NAME = /^[A-Za-z][A-Za-z0-9_]*$/;

// The event names GA4 reserves.
const RESERVED_EVENTS = new Set([
  'ad_activeview',
  'ad_click',
  'ad_exposure',
  'ad_query',
  'ad_reward',
  'adunit_exposure',
  'app_clear_data',
  'app_exception',
  'app_install',
  'app_remove',
  'app_store_refund',
  'app_update',
  'app_upgrade',
  'dynamic_link_app_open',
  'dynamic_link_app_update',
  'dynamic_link_first_open',
  'error',
  'firebase_campaign',
  'firebase_in_app_message_action',
  'firebase_in_app_message_dismiss',
  'firebase_in_app_message_impression',
  'first_open',
  'first_visit',
  'notification_dismiss',
  'notification_foreground',
  'notification_open',
  'notification_receive',
  'notification_send',
  'os_update',
  'session_start',
  'user_engagement',
]);

// Event names allowed only for app data streams.
const APP_ONLY_EVENTS = new Set(['ad_impression', 'in_app_purchase', 'screen_view']);

// The prefixes GA4 reserves. A leading underscore is reserved too, which NAME already rules
// out.
const RESERVED_PREFIXES = ['firebase_', 'ga_', 'google_'];
const RESERVED_USER_PROPERTIES = new Set([
  'first_open_time',
  'first_visit_time',
  'last_deep_link_referrer',
  'user_id',
  'first_open_after_install',
]);

// QueuedMessage is a call waiting in the queue.
export type QueuedMessage =
  | { op: 'track'; msg: TrackMessage }
  | { op: 'page'; msg: PageMessage }
  | { op: 'identify'; msg: IdentifyMessage };

// Head is the part of a request that is the same for every event in it, so events are
// batched by it.
export interface Head {
  client_id?: string;
  app_instance_id?: string;
  user_id?: string;
  ip_override?: string;
  user_properties?: Record<string, { value: unknown }>;
}

// GA4Event is one entry of a request's events.
export interface GA4Event {
  name: string;
  params?: Record<string, unknown>;
  timestamp_micros: number;
}

export interface Mapped {
  head: Head;
  event: GA4Event;
}

// mapCall converts a track or page call, and throws for one GA4 would drop. web is whether
// the stream is a web data stream; maxValue is the longest a nested value's JSON may be.
export function mapCall(
  q: Exclude<QueuedMessage, { op: 'identify' }>,
  web: boolean,
  maxValue: number,
): Mapped {
  const head: Head = {};
  let event: GA4Event;
  let anonymousId: string;
  let ctx: MessageContext;
  if (q.op === 'page') {
    const c = q.msg;
    anonymousId = c.anonymousId;
    ctx = c.context;
    if (c.userId) head.user_id = c.userId;
    // url, referrer and title are renamed, replacing a property of the new name.
    const renames: Record<string, string> = {
      url: 'page_location',
      referrer: 'page_referrer',
      title: 'page_title',
    };
    const props = c.properties ?? {};
    const params: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(props)) {
      if (!(k in renames)) params[k] = v;
    }
    for (const [from, to] of Object.entries(renames)) {
      if (Object.prototype.hasOwnProperty.call(props, from)) params[to] = props[from];
    }
    if (c.name) params.page_title = c.name;
    event = { name: 'page_view', params, timestamp_micros: micros(c.timestamp) };
  } else {
    const c = q.msg;
    anonymousId = c.anonymousId;
    ctx = c.context;
    if (c.userId) head.user_id = c.userId;
    event = { name: c.eventName, params: c.properties, timestamp_micros: micros(c.timestamp) };
    checkEventName(c.eventName, web);
  }
  if (!anonymousId) {
    const field = web ? 'client_id' : 'app_instance_id';
    throw new Error(`ga4: the ${q.op} call has no anonymous ID; GA4 needs one as the ${field}`);
  }
  if (web) head.client_id = anonymousId;
  else head.app_instance_id = anonymousId;
  if (ctx?.ipAddress) head.ip_override = ctx.ipAddress;
  const params = checkParams(q.op, event.params ?? {}, maxValue);
  if (params) event.params = params;
  else delete event.params;
  return { head, event };
}

function checkEventName(name: string, web: boolean): void {
  checkName('event name', name, MAX_NAME_LENGTH);
  if (RESERVED_EVENTS.has(name))
    throw new Error(`ga4: the event name "${name}" is reserved by GA4`);
  if (web && APP_ONLY_EVENTS.has(name)) {
    throw new Error(`ga4: the event "${name}" is only allowed for app data streams`);
  }
}

// checkName throws for a name GA4 would drop: too long, or not a letter followed by
// letters, digits and underscores.
function checkName(what: string, name: string, maxLength: number): void {
  if (name.length > maxLength) {
    throw new Error(
      `ga4: the ${what} "${name}" is ${name.length} characters; GA4 takes at most ${maxLength}`,
    );
  }
  if (!NAME.test(name)) {
    throw new Error(
      `ga4: the ${what} "${name}" must start with a letter and hold only letters, digits and underscores`,
    );
  }
}

function reservedPrefix(name: string): boolean {
  return RESERVED_PREFIXES.some((p) => name.startsWith(p));
}

// checkParams checks an event's parameters and returns them as GA4 gets them: without the
// null and undefined ones, which carry nothing, and with each object or array other than
// items as its JSON, a string of at most maxValue characters. It returns undefined when
// none are left.
function checkParams(
  op: string,
  params: Record<string, unknown>,
  maxValue: number,
): Record<string, unknown> | undefined {
  const out: Record<string, unknown> = {};
  let n = 0;
  for (const k of Object.keys(params).sort()) {
    const v = params[k];
    if (v === null || v === undefined) continue;
    checkName('parameter name', k, MAX_NAME_LENGTH);
    if (reservedPrefix(k) || k === 'firebase_conversion') {
      throw new Error(`ga4: the parameter name "${k}" is reserved by GA4`);
    }
    out[k] =
      k === 'items'
        ? checkItems(op, v, maxValue)
        : paramValue(`the ${op} call's parameter "${k}"`, v, maxValue);
    n++;
  }
  if (n > MAX_PARAMS) {
    throw new Error(`ga4: the ${op} call has ${n} parameters; GA4 takes at most ${MAX_PARAMS}`);
  }
  return n === 0 ? undefined : out;
}

// checkItems checks an ecommerce items array: objects whose values are strings, numbers
// and booleans, or nested values sent as their JSON.
function checkItems(op: string, v: unknown, maxValue: number): Record<string, unknown>[] {
  if (!Array.isArray(v)) {
    throw new Error(
      `ga4: the ${op} call's items parameter is ${kind(v)}; GA4 takes an array of objects`,
    );
  }
  return v.map((item: unknown, i) => {
    if (!isPlainObject(item)) {
      throw new Error(`ga4: the ${op} call's items[${i}] is ${kind(item)}; GA4 takes an object`);
    }
    const clean: Record<string, unknown> = {};
    for (const k of Object.keys(item).sort()) {
      const iv = item[k];
      if (iv === null || iv === undefined) continue;
      checkName('item parameter name', k, MAX_NAME_LENGTH);
      clean[k] = paramValue(`the ${op} call's items[${i}].${k}`, iv, maxValue);
    }
    return clean;
  });
}

// checkUserProperties checks identify traits as GA4 user properties and returns them as
// GA4 gets them: without the null and undefined ones, a boolean as "true" or "false", and
// an object or array as its JSON. GA4 takes only strings and numbers, a string of at most
// 36 characters.
export function checkUserProperties(traits: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const k of Object.keys(traits ?? {}).sort()) {
    let v = traits[k];
    if (v === null || v === undefined) continue;
    checkName('user property name', k, MAX_USER_PROPERTY_NAME_LENGTH);
    if (RESERVED_USER_PROPERTIES.has(k) || reservedPrefix(k)) {
      throw new Error(`ga4: the user property name "${k}" is reserved by GA4`);
    }
    if (typeof v === 'boolean') {
      v = String(v);
    } else if (nested(v)) {
      try {
        v = encode(v);
      } catch (err) {
        throw new Error(`ga4: the user property "${k}" can't be sent as JSON: ${reason(err)}`);
      }
    } else if (!scalar(v)) {
      throw new Error(
        `ga4: the user property "${k}" is ${kind(v)}; GA4 takes a string or a number`,
      );
    }
    if (typeof v === 'string') {
      const n = characters(v);
      if (n > MAX_USER_PROPERTY_VALUE_LENGTH) {
        throw new Error(
          `ga4: the user property "${k}" is ${n} characters; GA4 takes at most ${MAX_USER_PROPERTY_VALUE_LENGTH}`,
        );
      }
    }
    out[k] = v;
  }
  return out;
}

// paramValue returns v as a parameter value: a string, a boolean or a number as it is, and
// an object or array as its JSON, which must be at most maxValue characters. what names
// the value in errors.
function paramValue(what: string, v: unknown, maxValue: number): unknown {
  if (scalar(v)) return v;
  if (!nested(v)) {
    throw new Error(`ga4: ${what} is ${kind(v)}; GA4 takes strings, numbers and booleans`);
  }
  let s: string;
  try {
    s = encode(v);
  } catch (err) {
    throw new Error(`ga4: ${what} can't be sent as JSON: ${reason(err)}`);
  }
  const n = characters(s);
  if (n > maxValue) {
    throw new Error(
      `ga4: ${what} is ${n} characters as JSON; GA4 takes at most ${maxValue}. ` +
        'Send its fields as parameters of their own with dotted paths in provider_overrides',
    );
  }
  return s;
}

// nested reports whether v is an object or an array, which GA4 gets as its JSON.
function nested(v: unknown): v is object {
  return Array.isArray(v) || isPlainObject(v);
}

// scalar reports whether v is a string, a boolean, a finite number or a bigint.
function scalar(v: unknown): boolean {
  switch (typeof v) {
    case 'string':
    case 'boolean':
    case 'bigint':
      return true;
    case 'number':
      return Number.isFinite(v);
  }
  return false;
}

function kind(v: unknown): string {
  if (Array.isArray(v)) return 'an array';
  if (isPlainObject(v)) return 'an object';
  if (typeof v === 'number') return Number.isFinite(v) ? 'a number' : 'not a finite number';
  if (v === null || v === undefined) return 'null';
  if (typeof v === 'object') return `a ${v.constructor?.name ?? 'object'}`;
  return `a ${typeof v}`;
}

function isPlainObject(v: unknown): v is Record<string, unknown> {
  if (typeof v !== 'object' || v === null) return false;
  const proto = Object.getPrototypeOf(v);
  return proto === Object.prototype || proto === null;
}

// characters counts code points, as GA4 counts a value's length.
function characters(s: string): number {
  return Array.from(s).length;
}

function reason(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

function micros(t: Date): number {
  const ms = t instanceof Date && !Number.isNaN(t.getTime()) ? t.getTime() : Date.now();
  return ms * 1000;
}

// userPropertiesObject is a user property map in GA4's {"name": {"value": v}} form.
export function userPropertiesObject(
  props: Record<string, unknown> | undefined,
): Head['user_properties'] {
  if (!props) return undefined;
  const keys = Object.keys(props);
  if (keys.length === 0) return undefined;
  return Object.fromEntries(keys.map((k) => [k, { value: props[k] }]));
}

// encode writes v as compact JSON as the Go provider does: object keys sorted, <, > and &
// as they are, U+2028 and U+2029 escaped, and a lone surrogate as U+FFFD. A value JSON
// can't hold, such as a number that isn't finite or a cycle, throws.
export function encode(v: unknown): string {
  const seen = new Set<object>();
  const write = (x: unknown, inArray: boolean): string | undefined => {
    if (x === null) return 'null';
    switch (typeof x) {
      case 'string':
        return encodeString(x);
      case 'boolean':
        return x ? 'true' : 'false';
      case 'number':
        if (!Number.isFinite(x)) throw new Error(`unsupported value: ${x}`);
        return String(x);
      case 'bigint':
        return x.toString();
      case 'undefined':
      case 'function':
      case 'symbol':
        if (inArray) return 'null';
        return undefined;
    }
    const obj = x as object;
    if (seen.has(obj)) throw new Error('the value holds a cycle');
    if (!Array.isArray(obj) && !isPlainObject(obj)) {
      const toJSON = (obj as { toJSON?: () => unknown }).toJSON;
      if (typeof toJSON === 'function') return write(toJSON.call(obj), inArray);
      throw new Error(`unsupported value: ${kind(obj)}`);
    }
    seen.add(obj);
    let out: string;
    if (Array.isArray(obj)) {
      out = `[${obj.map((e) => write(e, true)).join(',')}]`;
    } else {
      const rec = obj as Record<string, unknown>;
      const parts: string[] = [];
      for (const k of Object.keys(rec).sort()) {
        const e = write(rec[k], false);
        if (e !== undefined) parts.push(`${encodeString(k)}:${e}`);
      }
      out = `{${parts.join(',')}}`;
    }
    seen.delete(obj);
    return out;
  };
  return write(v, false) ?? 'null';
}

const LONE_SURROGATE = /[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/g;

function encodeString(s: string): string {
  return JSON.stringify(s.replace(LONE_SURROGATE, '\ufffd'))
    .replace(/\u2028/g, '\\u2028')
    .replace(/\u2029/g, '\\u2029');
}
