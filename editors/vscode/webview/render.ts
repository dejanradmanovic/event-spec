// Renders the server's form description as controls. It is generic: every form, for every
// kind of file and provider, comes from the same few controls, chosen by each field's type.
import type {
  Finding,
  Form,
  FormAction,
  FormChange,
  FormField,
  PathSegment,
} from '../src/protocol';
import { display, initialValue, parse, summary } from './values';

// Host is what the form asks of the extension.
export interface Host {
  edit(changes: FormChange[]): void;
  run(action: FormAction): void;
  openText(line?: number): void;
  save(): void;
}

type Attrs = Record<string, string | boolean | undefined>;

function el<K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Attrs = {},
  ...children: (Node | string | undefined)[]
): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false) continue;
    if (k === 'class') e.className = String(v);
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children) {
    if (c !== undefined) e.append(c);
  }
  return e;
}

const SaveKey = 'save';

// setDirty enables the Save button while the file has changes not saved yet.
export function setDirty(
  root: HTMLElement,
  dirty: boolean,
  save = byKey<HTMLButtonElement>(root, SaveKey),
): void {
  if (!save) return;
  (save as HTMLButtonElement).disabled = !dirty;
  save.textContent = dirty ? 'Save' : 'Saved';
}

// keyOf identifies a control across renders, to keep focus where it was.
export function keyOf(path: PathSegment[], part = 'value'): string {
  return `${part}:${JSON.stringify(path)}`;
}

// byKey is the control with data-key key, found without a selector: keys hold JSON.
export function byKey<T extends HTMLElement>(root: HTMLElement, key: string): T | null {
  for (const e of root.querySelectorAll<T>('[data-key]')) {
    if (e.getAttribute('data-key') === key) return e;
  }
  return null;
}

interface Context {
  host: Host;
  disabled: boolean;
}

function findingsOf(findings: Finding[] | undefined): HTMLElement | undefined {
  if (!findings?.length) return undefined;
  return el(
    'ul',
    { class: 'findings' },
    ...findings.map((f) => el('li', { class: `finding ${f.severity}` }, f.message)),
  );
}

function countFindings(f: FormField): number {
  let n = f.findings?.length ?? 0;
  for (const c of [...(f.fields ?? []), ...(f.items ?? []), ...(f.entries ?? [])]) {
    n += countFindings(c);
  }
  return n;
}

function heading(f: FormField, tag: 'div' | 'summary' = 'div'): HTMLElement {
  const h = el(
    tag,
    { class: 'label' },
    el('span', { class: 'title' }, f.label || f.key),
    f.required ? el('span', { class: 'required', title: 'Required' }, '*') : undefined,
    f.key && f.label !== f.key ? el('span', { class: 'key' }, f.key) : undefined,
  );
  if (tag === 'summary') {
    const s = summary(f);
    if (s) h.append(el('span', { class: 'summary' }, s));
    const n = countFindings(f);
    if (n) h.append(el('span', { class: 'badge' }, String(n)));
  }
  return h;
}

function description(f: FormField): HTMLElement | undefined {
  if (!f.description && !f.unknown) return undefined;
  return el(
    'div',
    { class: 'description' },
    f.unknown ? 'The schema doesn\u2019t describe this setting.' : f.description,
  );
}

// commit parses raw and sends it, or shows why it can't.
function commit(ctx: Context, f: FormField, path: PathSegment[], raw: string, input: HTMLElement) {
  const p = parse(f, raw);
  const msg = input.parentElement?.querySelector(':scope > .invalid-message');
  msg?.remove();
  if ('error' in p) {
    input.classList.add('invalid');
    input.after(el('div', { class: 'invalid-message' }, p.error));
    return;
  }
  input.classList.remove('invalid');
  if (p.value === null && !f.set) return; // nothing to remove
  if (p.value === f.value) return;
  ctx.host.edit([{ path, value: p.value }]);
}

function removeButton(ctx: Context, path: PathSegment[], what: string): HTMLElement {
  const b = el('button', {
    class: 'icon remove',
    title: `Remove ${what}`,
    'aria-label': `Remove ${what}`,
    disabled: ctx.disabled,
    'data-key': keyOf(path, 'remove'),
  });
  b.textContent = '\u2715';
  b.addEventListener('click', () => ctx.host.edit([{ path, value: null }]));
  return b;
}

// scalarControl is the input or select for a text, number, enum or boolean field.
function scalarControl(ctx: Context, f: FormField, path: PathSegment[]): HTMLElement {
  const disabled = ctx.disabled || !!f.readOnly;
  const current = display(f.value);
  const key = keyOf(path);
  const choices =
    f.type === 'enum' ? (f.enum ?? []) : f.type === 'boolean' ? ['true', 'false'] : undefined;

  if (choices && !(f.allowOther || (f.reference && f.type === 'boolean'))) {
    const select = el('select', { disabled, 'data-key': key, 'aria-label': f.label || f.key });
    const options = [...choices];
    if (current && !options.includes(current)) options.push(current);
    select.append(el('option', { value: '' }, f.required ? 'Choose\u2026' : '(not set)'));
    for (const o of options) select.append(el('option', { value: o, selected: o === current }, o));
    select.value = current;
    select.addEventListener('change', () => commit(ctx, f, path, select.value, select));
    return select;
  }

  if (choices) return otherControl(ctx, f, path, choices);

  const input = el('input', {
    type: 'text',
    value: current,
    disabled,
    'data-key': key,
    'aria-label': f.label || f.key,
    spellcheck: 'false',
    placeholder: f.secret ? '${VAR}' : f.reference ? 'a value or ${VAR}' : undefined,
  });
  input.value = current;
  input.addEventListener('change', () => commit(ctx, f, path, input.value, input));
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') commit(ctx, f, path, input.value, input);
  });
  return input;
}

// OTHER is the select option that reveals a text box, for a value the list doesn't have.
const OTHER = '\u0000other';

// otherControl is the control for an enum that takes other values too, or a boolean that takes
// a reference: a select of every listed value, whatever is set, and Other…, which shows a text
// box for any other value. (A datalist would only suggest values matching the one set.)
function otherControl(
  ctx: Context,
  f: FormField,
  path: PathSegment[],
  choices: string[],
): HTMLElement {
  const disabled = ctx.disabled || !!f.readOnly;
  const current = display(f.value);
  const label = f.label || f.key;
  const custom = current !== '' && !choices.includes(current);
  const select = el('select', { disabled, 'data-key': keyOf(path), 'aria-label': label });
  select.append(el('option', { value: '' }, f.required ? 'Choose\u2026' : '(not set)'));
  for (const o of choices) select.append(el('option', { value: o, selected: o === current }, o));
  select.append(
    el(
      'option',
      { value: OTHER, selected: custom },
      f.reference ? 'A value or ${VAR}\u2026' : 'Other\u2026',
    ),
  );
  select.value = custom ? OTHER : current;

  const input = el('input', {
    type: 'text',
    value: custom ? current : '',
    disabled,
    hidden: !custom,
    'data-key': keyOf(path, 'other'),
    'aria-label': `${label}, other value`,
    spellcheck: 'false',
    placeholder: f.reference ? 'a value or ${VAR}' : 'Value',
  });
  input.value = custom ? current : '';
  select.addEventListener('change', () => {
    if (select.value === OTHER) {
      input.hidden = false;
      input.focus();
      return;
    }
    input.hidden = true;
    commit(ctx, f, path, select.value, select);
  });
  const send = () => {
    if (input.value.trim()) commit(ctx, f, path, input.value, input);
  };
  input.addEventListener('change', send);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') send();
  });
  return el('div', { class: 'combo' }, select, input);
}

// adder is the row that adds a list item or map entry.
function adder(ctx: Context, f: FormField, path: PathSegment[]): HTMLElement {
  const template = f.template;
  const isMap = f.type === 'map';
  const scalarItem =
    !isMap &&
    template &&
    template.type !== 'object' &&
    template.type !== 'list' &&
    template.type !== 'map';
  const row = el('div', { class: 'adder' });
  if (isMap || scalarItem) {
    const input = el('input', {
      type: 'text',
      placeholder: isMap ? 'New key' : 'New item',
      disabled: ctx.disabled,
      'data-key': keyOf(path, 'add'),
      'aria-label': isMap ? `New ${f.label} key` : `New ${f.label} item`,
      spellcheck: 'false',
    });
    const add = () => {
      const raw = input.value.trim();
      if (!raw) return;
      if (isMap) {
        if ((f.entries ?? []).some((e) => e.key === raw)) {
          input.classList.add('invalid');
          return;
        }
        ctx.host.edit([{ path: [...path, raw], value: initialValue(template) }]);
        return;
      }
      const p = parse(template!, raw);
      if ('error' in p) {
        input.classList.add('invalid');
        input.title = p.error;
        return;
      }
      ctx.host.edit([{ path: [...path, f.items?.length ?? 0], value: p.value }]);
    };
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') add();
    });
    const button = el('button', { class: 'secondary', disabled: ctx.disabled }, 'Add');
    button.addEventListener('click', add);

    // What the workspace has, in a select that adds the one picked; Other… shows the text box.
    const taken = new Set(
      isMap ? (f.entries ?? []).map((e) => e.key) : (f.items ?? []).map((i) => display(i.value)),
    );
    const offered = (isMap ? (f.keys ?? []) : (template?.enum ?? [])).filter((v) => !taken.has(v));
    if (offered.length > 0) {
      const select = el('select', {
        disabled: ctx.disabled,
        'data-key': keyOf(path, 'pick'),
        'aria-label': isMap ? `New ${f.label} key` : `New ${f.label} item`,
      });
      select.append(el('option', { value: '' }, isMap ? 'Add\u2026' : 'Add item\u2026'));
      for (const v of offered) select.append(el('option', { value: v }, v));
      select.append(el('option', { value: OTHER }, 'Other\u2026'));
      input.hidden = true;
      button.hidden = true;
      select.addEventListener('change', () => {
        if (select.value === OTHER) {
          input.hidden = false;
          button.hidden = false;
          input.focus();
          return;
        }
        if (!select.value) return;
        input.value = select.value;
        add();
      });
      row.append(select);
    }
    row.append(input, button);
    return row;
  }
  const button = el(
    'button',
    { class: 'secondary', disabled: ctx.disabled, 'data-key': keyOf(path, 'add') },
    'Add item',
  );
  button.addEventListener('click', () =>
    ctx.host.edit([{ path: [...path, f.items?.length ?? 0], value: initialValue(template) }]),
  );
  row.append(button);
  return row;
}

function fieldElement(ctx: Context, f: FormField, depth: number, removable = false): HTMLElement {
  const path = f.path ?? [];
  const container = f.type === 'object' || f.type === 'list' || f.type === 'map';
  // Any optional setting the file has can be removed, which deletes its key.
  const remove =
    removable || (f.set && !f.required && !f.readOnly)
      ? removeButton(ctx, path, f.label || f.key)
      : undefined;

  if (f.unknown) {
    return el(
      'div',
      { class: 'field unknown' },
      el('div', { class: 'row' }, heading(f), remove),
      description(f),
      el('code', { class: 'raw' }, display(f.value)),
      findingsOf(f.findings),
    );
  }

  if (!container) {
    return el(
      'div',
      { class: 'field', 'data-path': JSON.stringify(path) },
      el('div', { class: 'row' }, heading(f), remove),
      description(f),
      scalarControl(ctx, f, path),
      findingsOf(f.findings),
    );
  }

  const body = el('div', { class: 'body' });
  if (f.type === 'object') {
    for (const c of f.fields ?? []) body.append(fieldElement(ctx, c, depth + 1));
  } else {
    const children = f.type === 'list' ? (f.items ?? []) : (f.entries ?? []);
    for (const c of children) {
      const isContainer = c.type === 'object' || c.type === 'list' || c.type === 'map';
      if (isContainer) {
        body.append(fieldElement(ctx, c, depth + 1, true));
      } else {
        const cpath = c.path ?? [];
        body.append(
          el(
            'div',
            { class: 'item' },
            f.type === 'map' ? el('span', { class: 'entry-key' }, c.key) : undefined,
            scalarControl(ctx, c, cpath),
            removeButton(ctx, cpath, f.type === 'map' ? c.key : `item ${c.label}`),
            findingsOf(c.findings),
          ),
        );
      }
    }
    if (!f.readOnly) body.append(adder(ctx, f, path));
  }

  // A setting's object is open; a list item or map entry is collapsed unless it has findings.
  const open = !removable || countFindings(f) > 0;
  const details = el(
    'details',
    { class: `group depth-${Math.min(depth, 3)}`, open, 'data-path': JSON.stringify(path) },
    heading(f, 'summary'),
  );
  const head = el('div', { class: 'group-head' }, description(f), remove);
  details.append(head, findingsOf(f.findings) ?? '', body);
  return details;
}

// renderForm replaces root's content with form, keeping the focused control focused.
export function renderForm(root: HTMLElement, form: Form, host: Host, dirty = false): void {
  const active = document.activeElement as HTMLInputElement | null;
  const focusKey = active?.getAttribute?.('data-key');
  const selection = active && 'selectionStart' in active ? active.selectionStart : null;
  const open = new Map<string, boolean>();
  root.querySelectorAll('details[data-path]').forEach((d) => {
    open.set(d.getAttribute('data-path')!, (d as HTMLDetailsElement).open);
  });

  const ctx: Context = { host, disabled: form.readOnly };
  const file = decodeURIComponent(form.uri.split('/').pop() ?? form.uri);
  const header = el(
    'header',
    {},
    el('div', { class: 'heading' }, el('h1', {}, file), el('span', { class: 'kind' }, form.kind)),
  );
  const buttons = el('div', { class: 'actions' });
  for (const a of form.actions) {
    const b = el('button', { class: form.readOnly ? 'primary' : 'secondary' }, a.title);
    b.addEventListener('click', () => host.run(a));
    buttons.append(b);
  }
  const text = el('button', { class: 'secondary' }, 'Open as Text');
  text.addEventListener('click', () => host.openText());
  buttons.append(text);
  if (!form.readOnly) {
    const save = el(
      'button',
      { class: 'primary', 'data-key': SaveKey, title: 'Save (Ctrl+S)' },
      'Save',
    );
    save.addEventListener('click', () => host.save());
    buttons.append(save);
    setDirty(root, dirty, save);
  }
  header.append(buttons);

  const nodes: Node[] = [header];
  if (form.readOnly) {
    nodes.push(
      el(
        'div',
        { class: 'banner', role: 'status' },
        form.readOnlyReason ?? 'This file is read-only.',
      ),
    );
  }
  const top = findingsOf(form.findings);
  if (top) nodes.push(top);
  const main = el('main', {});
  for (const f of form.fields) main.append(fieldElement(ctx, f, 0));
  nodes.push(main);
  root.replaceChildren(...nodes);

  root.querySelectorAll('details[data-path]').forEach((d) => {
    const was = open.get(d.getAttribute('data-path')!);
    if (was !== undefined) (d as HTMLDetailsElement).open = was;
  });
  if (focusKey) {
    const next = byKey<HTMLInputElement>(root, focusKey);
    if (next) {
      next.focus();
      if (selection !== null && 'setSelectionRange' in next && next.type === 'text') {
        next.setSelectionRange(selection, selection);
      }
    }
  }
}

// renderError shows why there is no form, such as YAML that doesn't parse.
export function renderError(root: HTMLElement, message: string, host: Host): void {
  const text = el('button', { class: 'secondary' }, 'Open as Text');
  text.addEventListener('click', () => host.openText());
  root.replaceChildren(
    el('div', { class: 'banner error', role: 'alert' }, message),
    el('div', { class: 'actions' }, text),
  );
}
