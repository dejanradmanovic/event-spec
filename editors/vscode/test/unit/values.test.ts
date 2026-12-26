import { describe, expect, it } from 'vitest';
import type { FormField } from '../../src/protocol';
import { display, initialValue, parse, summary } from '../../webview/values';

const field = (f: Partial<FormField>): FormField => ({
  path: ['x'],
  key: 'x',
  label: 'X',
  type: 'text',
  required: false,
  value: null,
  set: false,
  ...f,
});

describe('parse', () => {
  it.each<[Partial<FormField>, string, unknown]>([
    [{}, 'hello', 'hello'],
    [{}, '', null],
    [{ required: true }, '', ''],
    [{ type: 'number' }, ' 42 ', 42],
    [{ type: 'number', reference: true }, '${BATCH}', '${BATCH}'],
    [{ type: 'boolean' }, 'false', false],
    [{ type: 'boolean', reference: true }, '${DEBUG}', '${DEBUG}'],
    [{ type: 'enum' }, 'active', 'active'],
    [{ secret: true }, '${AMPLITUDE_API_KEY}', '${AMPLITUDE_API_KEY}'],
    [{ secret: true }, '', null],
  ])('%o %j', (f, raw, want) => expect(parse(field(f), raw)).toEqual({ value: want }));

  it.each<[Partial<FormField>, string, string]>([
    [{ secret: true }, 'sk_live_123', '"${VAR}" reference'],
    [{ type: 'number' }, 'many', 'Enter a number.'],
    [{ type: 'number', reference: true }, 'many', 'or a "${VAR}" reference'],
    [{ type: 'boolean' }, 'yes', 'true or false'],
  ])('refuses %o %j', (f, raw, want) => {
    const p = parse(field(f), raw);
    expect('error' in p && p.error).toContain(want);
  });
});

describe('initialValue', () => {
  it('fills an object with its required enums', () => {
    const template = field({
      type: 'object',
      fields: [
        field({ key: 'type', type: 'enum', required: true, enum: ['string', 'number'] }),
        field({ key: 'description' }),
      ],
    });
    expect(initialValue(template)).toEqual({ type: 'string' });
  });
  it.each([
    ['list', []],
    ['map', {}],
    ['number', 0],
    ['text', ''],
  ] as const)('%s', (type, want) => expect(initialValue(field({ type }))).toEqual(want));
});

describe('display and summary', () => {
  it('shows values as text', () => {
    expect(display(null)).toBe('');
    expect(display(3)).toBe('3');
    expect(display(['a'])).toBe('["a"]');
  });
  it('summarises the set scalars', () => {
    const f = field({
      type: 'object',
      fields: [
        field({ key: 'type', set: true, value: 'number' }),
        field({ key: 'enum', type: 'list', set: true, value: ['a'] }),
        field({ key: 'required', type: 'boolean', set: true, value: true }),
        field({ key: 'pattern' }),
      ],
    });
    expect(summary(f)).toBe('type: number · required: true');
  });
});
