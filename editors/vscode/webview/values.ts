// Converts between a form field's value and the text its control shows.
import type { FormField } from '../src/protocol';

export const varReference = /^\$\{[A-Za-z_][A-Za-z0-9_]*\}$/;

export type Parsed = { value: unknown } | { error: string };

// display is the text a control shows for value.
export function display(value: unknown): string {
  if (value === null || value === undefined) return '';
  if (typeof value === 'object') return JSON.stringify(value);
  return String(value);
}

// parse turns what the user entered into the field's value. An empty optional field is
// removed from the file (null).
export function parse(field: FormField, raw: string): Parsed {
  const text = field.type === 'text' || field.type === 'enum' ? raw : raw.trim();
  if (text === '') {
    return { value: field.required && field.type === 'text' && !field.secret ? '' : null };
  }
  if (field.secret) {
    return varReference.test(text)
      ? { value: text }
      : { error: 'Enter a "${VAR}" reference, and set the variable in the environment.' };
  }
  switch (field.type) {
    case 'number': {
      if (field.reference && varReference.test(text)) return { value: text };
      const n = Number(text);
      return Number.isFinite(n)
        ? { value: n }
        : {
            error: field.reference ? 'Enter a number or a "${VAR}" reference.' : 'Enter a number.',
          };
    }
    case 'boolean':
      if (text === 'true') return { value: true };
      if (text === 'false') return { value: false };
      if (field.reference && varReference.test(text)) return { value: text };
      return { error: 'Choose true or false.' };
    default:
      return { value: text };
  }
}

// initialValue is what a new list item or map entry described by template starts as: an
// object gets its required settings that have an obvious first value.
export function initialValue(template: FormField | undefined): unknown {
  switch (template?.type) {
    case 'object': {
      const out: Record<string, unknown> = {};
      for (const f of template.fields ?? []) {
        if (f.required && f.type === 'enum' && f.enum?.length) out[f.key] = f.enum[0];
      }
      return out;
    }
    case 'list':
      return [];
    case 'map':
      return {};
    case 'enum':
      return template.enum?.[0] ?? '';
    case 'boolean':
      return false;
    case 'number':
      return 0;
    default:
      return '';
  }
}

// summary describes an object by its first few set scalar settings, such as
// "type: number · required: true", for a collapsed entry.
export function summary(field: FormField): string {
  const parts: string[] = [];
  for (const f of field.fields ?? []) {
    if (!f.set || f.value === null || typeof f.value === 'object') continue;
    if (f.type === 'list' || f.type === 'map' || f.type === 'object') continue;
    parts.push(`${f.key}: ${display(f.value)}`);
    if (parts.length === 3) break;
  }
  return parts.join(' · ');
}
