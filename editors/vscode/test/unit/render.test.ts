// @vitest-environment happy-dom
import { beforeEach, describe, expect, it } from 'vitest';
import type { Form, FormAction, FormChange, FormField } from '../../src/protocol';
import { byKey, keyOf, renderForm, setDirty, type Host } from '../../webview/render';

const f = (x: Partial<FormField> & Pick<FormField, 'path' | 'key'>): FormField => ({
  label: x.key,
  type: 'text',
  required: false,
  value: null,
  set: false,
  ...x,
});

function destination(): Form {
  return {
    uri: 'file:///w/destinations/amp.yaml',
    kind: 'destination',
    readOnly: false,
    actions: [],
    findings: [{ severity: 'error', message: 'about no one field' }],
    fields: [
      f({ path: ['name'], key: 'name', label: 'Name', required: true, set: true, value: 'amp' }),
      f({
        path: ['provider'],
        key: 'provider',
        type: 'enum',
        enum: ['amplitude', 'posthog'],
        allowOther: true,
        set: true,
        value: 'amplitude',
      }),
      f({
        path: ['config'],
        key: 'config',
        type: 'object',
        set: true,
        fields: [
          f({
            path: ['config', 'api_key'],
            key: 'api_key',
            label: 'API key',
            secret: true,
            required: true,
            set: true,
            value: '${AMP}',
          }),
          f({ path: ['config', 'debug'], key: 'debug', type: 'boolean' }),
          f({
            path: ['config', 'region'],
            key: 'region',
            type: 'enum',
            enum: ['us', 'eu'],
            findings: [{ severity: 'warning', message: 'region is odd' }],
          }),
        ],
      }),
      f({
        path: ['tags'],
        key: 'tags',
        type: 'list',
        set: true,
        items: [f({ path: ['tags', 0], key: '', label: '1', set: true, value: 'funnel' })],
        template: f({ path: null, key: '' }),
      }),
      f({
        path: ['properties'],
        key: 'properties',
        type: 'map',
        set: true,
        entries: [
          f({
            path: ['properties', 'total'],
            key: 'total',
            type: 'object',
            set: true,
            fields: [
              f({
                path: ['properties', 'total', 'type'],
                key: 'type',
                type: 'enum',
                enum: ['string', 'number'],
                required: true,
                set: true,
                value: 'number',
              }),
            ],
          }),
        ],
        template: f({
          path: null,
          key: '',
          type: 'object',
          fields: [
            f({
              path: null,
              key: 'type',
              type: 'enum',
              enum: ['string', 'number'],
              required: true,
            }),
          ],
        }),
      }),
      f({ path: ['legacy'], key: 'legacy', unknown: true, set: true, value: { a: 1 } }),
    ],
  };
}

let root: HTMLElement;
let edits: FormChange[][];
let runs: FormAction[];
let saves: number;
let host: Host;

beforeEach(() => {
  document.body.innerHTML = '<div id="root"></div>';
  root = document.getElementById('root')!;
  edits = [];
  runs = [];
  saves = 0;
  host = {
    edit: (c) => edits.push(c),
    run: (a) => runs.push(a),
    openText: () => undefined,
    save: () => saves++,
  };
});

const control = <T extends HTMLElement>(path: (string | number)[], part = 'value') =>
  byKey<T>(root, keyOf(path, part))!;

function change(el: HTMLInputElement | HTMLSelectElement, value: string) {
  el.value = value;
  el.dispatchEvent(new Event('change'));
}

describe('renderForm', () => {
  it('chooses a control by type', () => {
    renderForm(root, destination(), host);
    expect(control<HTMLInputElement>(['name']).value).toBe('amp');
    expect(control(['config', 'debug']).tagName).toBe('SELECT');
    expect(control(['config', 'region']).tagName).toBe('SELECT');
    // An enum that takes other values lists every value, whatever is set, and Other….
    const provider = control<HTMLSelectElement>(['provider']);
    expect(provider.tagName).toBe('SELECT');
    expect([...provider.options].map((o) => o.textContent)).toEqual([
      '(not set)',
      'amplitude',
      'posthog',
      'Other\u2026',
    ]);
    expect(provider.value).toBe('amplitude');
    expect(control<HTMLInputElement>(['provider'], 'other').hidden).toBe(true);
    expect(control<HTMLInputElement>(['config', 'api_key']).placeholder).toBe('${VAR}');
    expect(root.textContent).toContain('API key');
    expect(root.querySelector('.required')).not.toBeNull();
  });

  it('shows findings on their fields and the form', () => {
    renderForm(root, destination(), host);
    const findings = [...root.querySelectorAll('.finding')].map((e) => e.textContent);
    expect(findings).toEqual(['about no one field', 'region is odd']);
  });

  it('sends a changed value by path', () => {
    renderForm(root, destination(), host);
    change(control(['name']), 'amplitude-prod');
    change(control(['config', 'debug']), 'true');
    change(control(['config', 'region']), 'eu');
    expect(edits).toEqual([
      [{ path: ['name'], value: 'amplitude-prod' }],
      [{ path: ['config', 'debug'], value: true }],
      [{ path: ['config', 'region'], value: 'eu' }],
    ]);
  });

  it('sends nothing for an unchanged value or an unset one left empty', () => {
    renderForm(root, destination(), host);
    change(control(['name']), 'amp');
    change(control(['config', 'region']), '');
    expect(edits).toEqual([]);
  });

  it('keeps a secret a reference', () => {
    renderForm(root, destination(), host);
    const key = control<HTMLInputElement>(['config', 'api_key']);
    change(key, 'sk_live_123');
    expect(edits).toEqual([]);
    expect(key.classList.contains('invalid')).toBe(true);
    expect(root.querySelector('.invalid-message')?.textContent).toContain('${VAR}');
    change(key, '${AMPLITUDE_API_KEY}');
    expect(edits).toEqual([[{ path: ['config', 'api_key'], value: '${AMPLITUDE_API_KEY}' }]]);
    expect(root.querySelector('.invalid-message')).toBeNull();
  });

  it('adds and removes list items and map entries', () => {
    renderForm(root, destination(), host);
    const item = control<HTMLInputElement>(['tags'], 'add');
    item.value = 'checkout';
    item.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    control(['tags', 0], 'remove').click();
    const key = control<HTMLInputElement>(['properties'], 'add');
    key.value = 'total'; // taken
    key.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    key.value = 'currency';
    key.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    control(['properties', 'total'], 'remove').click();
    control(['legacy'], 'remove').click();
    expect(edits).toEqual([
      [{ path: ['tags', 1], value: 'checkout' }],
      [{ path: ['tags', 0], value: null }],
      [{ path: ['properties', 'currency'], value: { type: 'string' } }],
      [{ path: ['properties', 'total'], value: null }],
      [{ path: ['legacy'], value: null }],
    ]);
  });

  it('takes a value the list does not have', () => {
    renderForm(root, destination(), host);
    change(control(['provider']), 'posthog');
    const other = control<HTMLInputElement>(['provider'], 'other');
    change(control(['provider']), '\u0000other');
    expect(other.hidden).toBe(false);
    change(other, 'acme-analytics');
    expect(edits).toEqual([
      [{ path: ['provider'], value: 'posthog' }],
      [{ path: ['provider'], value: 'acme-analytics' }],
    ]);

    // A value the list doesn't have shows in the text box.
    const form = destination();
    form.fields[1].value = 'acme-analytics';
    renderForm(root, form, host);
    expect(control<HTMLSelectElement>(['provider']).value).toBe('\u0000other');
    expect(control<HTMLInputElement>(['provider'], 'other').value).toBe('acme-analytics');
  });

  it('adds what the workspace offers, or any other value', () => {
    const form: Form = {
      uri: 'file:///w/sources/app.yaml',
      kind: 'source',
      readOnly: false,
      actions: [],
      findings: [],
      fields: [
        f({
          path: ['events'],
          key: 'events',
          type: 'list',
          set: true,
          items: [
            f({
              path: ['events', 0],
              key: '',
              type: 'enum',
              set: true,
              value: 'shop/**',
              enum: ['shop/**', 'shop/order_placed'],
              allowOther: true,
            }),
          ],
          template: f({
            path: null,
            key: '',
            type: 'enum',
            enum: ['shop/**', 'shop/order_placed'],
            allowOther: true,
          }),
        }),
        f({
          path: ['version_pinning'],
          key: 'version_pinning',
          type: 'map',
          set: true,
          entries: [],
          keys: ['shop/order_placed'],
          template: f({ path: null, key: '' }),
        }),
      ],
    };
    renderForm(root, form, host);
    // What the list has already isn't offered again.
    const pick = control<HTMLSelectElement>(['events'], 'pick');
    expect([...pick.options].map((o) => o.value)).toEqual(['', 'shop/order_placed', '\u0000other']);
    expect(control<HTMLInputElement>(['events'], 'add').hidden).toBe(true);
    change(pick, 'shop/order_placed');
    change(control(['version_pinning'], 'pick'), 'shop/order_placed');
    change(pick, '\u0000other');
    const other = control<HTMLInputElement>(['events'], 'add');
    expect(other.hidden).toBe(false);
    other.value = 'auth/*';
    other.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
    expect(edits).toEqual([
      [{ path: ['events', 1], value: 'shop/order_placed' }],
      [{ path: ['version_pinning', 'shop/order_placed'], value: '' }],
      [{ path: ['events', 1], value: 'auth/*' }],
    ]);
  });

  it('saves, while the file has changes', () => {
    renderForm(root, destination(), host);
    const save = byKey<HTMLButtonElement>(root, 'save')!;
    expect(save.disabled).toBe(true);
    expect(save.textContent).toBe('Saved');
    setDirty(root, true);
    expect(save.disabled).toBe(false);
    save.click();
    expect(saves).toBe(1);
    renderForm(root, destination(), host, true);
    expect(byKey<HTMLButtonElement>(root, 'save')!.textContent).toBe('Save');
    // A read-only file has nothing to save.
    renderForm(root, { ...destination(), readOnly: true }, host);
    expect(byKey(root, 'save')).toBeNull();
  });

  it('removes any optional setting the file has', () => {
    renderForm(root, destination(), host);
    control(['provider'], 'remove').click();
    control(['config'], 'remove').click();
    expect(edits).toEqual([
      [{ path: ['provider'], value: null }],
      [{ path: ['config'], value: null }],
    ]);
    // Not a required one, nor one the file doesn't have.
    expect(byKey(root, keyOf(['name'], 'remove'))).toBeNull();
    expect(byKey(root, keyOf(['config', 'api_key'], 'remove'))).toBeNull();
    expect(byKey(root, keyOf(['config', 'region'], 'remove'))).toBeNull();
  });

  it('collapses map entries and keeps what the user opened', () => {
    renderForm(root, destination(), host);
    const entry = () =>
      root.querySelector<HTMLDetailsElement>(`details[data-path='["properties","total"]']`)!;
    expect(entry().open).toBe(false);
    expect(entry().querySelector('summary')?.textContent).toContain('type: number');
    entry().open = true;
    renderForm(root, destination(), host);
    expect(entry().open).toBe(true);
  });

  it('keeps focus across a render', () => {
    renderForm(root, destination(), host);
    control<HTMLInputElement>(['config', 'api_key']).focus();
    renderForm(root, destination(), host);
    expect(document.activeElement).toBe(control(['config', 'api_key']));
  });

  it('disables a read-only form and offers its actions', () => {
    const form = destination();
    form.kind = 'event';
    form.readOnly = true;
    form.readOnlyReason = '1-0-0 is published: a change to it goes in a new version';
    form.actions = [
      {
        title: 'New version',
        command: 'event-spec.new.version',
        arguments: [{ file: 'file:///x' }],
      },
    ];
    renderForm(root, form, host);
    expect(root.querySelector('.banner')?.textContent).toContain('1-0-0 is published');
    expect(control<HTMLInputElement>(['name']).disabled).toBe(true);
    expect(control<HTMLButtonElement>(['tags', 0], 'remove').disabled).toBe(true);
    const button = [...root.querySelectorAll('button')].find(
      (b) => b.textContent === 'New version',
    )!;
    expect(button.className).toBe('primary');
    button.click();
    expect(runs).toEqual([form.actions[0]]);
  });

  it('disables read-only fields', () => {
    const form = destination();
    form.fields[0].readOnly = true;
    renderForm(root, form, host);
    expect(control<HTMLInputElement>(['name']).disabled).toBe(true);
    expect(control<HTMLInputElement>(['provider']).disabled).toBe(false);
  });
});
