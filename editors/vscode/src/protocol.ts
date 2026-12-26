// The language server's requests and results beyond the Language Server Protocol, as
// `event-spec lsp` documents them. This file has no vscode import, so the webview and the
// unit tests share it.

export const MethodCatalog = 'event-spec/catalog';
export const MethodDocument = 'event-spec/document';
export const MethodCatalogChanged = 'event-spec/catalogChanged';
export const MethodChoices = 'event-spec/choices';
export const MethodForm = 'event-spec/form';
export const MethodFormEdit = 'event-spec/formEdit';

// The server's commands, run with workspace/executeCommand.
export const ServerCommand = {
  validate: 'event-spec.validate',
  generate: 'event-spec.generate',
  pull: 'event-spec.pull',
  publish: 'event-spec.publish',
  init: 'event-spec.init',
  newEvent: 'event-spec.new.event',
  newSource: 'event-spec.new.source',
  newDestination: 'event-spec.new.destination',
  newVersion: 'event-spec.new.version',
} as const;

// The URI scheme of a registry item without a file, read with event-spec/document.
export const DocumentScheme = 'event-spec';

export interface Catalog {
  registry: CatalogRegistry;
  events: CatalogEvent[];
  sources: CatalogSource[];
  destinations: CatalogDestination[];
}

export interface CatalogRegistry {
  mode: 'local' | 'git' | 'server' | string;
  remote?: string;
  ref?: string;
  commit?: string;
  url?: string;
  error?: string;
}

export interface CatalogEvent {
  namespace: string;
  name: string;
  eventName?: string;
  versions: CatalogVersion[];
  usage: CatalogUsage[];
}

export interface CatalogVersion {
  version: string;
  status: string;
  uri: string;
  readOnly: boolean;
  published?: boolean;
}

export interface CatalogUsage {
  source: string;
  used: boolean;
  locations: { uri: string; line: number }[];
}

export interface CatalogSource {
  name: string;
  language: string;
  events: string[];
  uri: string;
  readOnly: boolean;
}

export interface CatalogDestination {
  name: string;
  provider: string;
  uri: string;
  readOnly: boolean;
}

export interface Choices {
  registryModes: string[];
  languages: string[];
  providers: string[];
  eventTypes: string[];
  statuses: string[];
  bumps: string[];
}

// What a scaffolding command returns: the file it wrote.
export interface ScaffoldResult {
  path: string;
  uri: string;
}

export type FieldType = 'text' | 'enum' | 'boolean' | 'number' | 'list' | 'map' | 'object';
export type PathSegment = string | number;

export interface Finding {
  severity: 'error' | 'warning' | 'note' | string;
  message: string;
  line?: number;
}

export interface FormField {
  path: PathSegment[] | null;
  key: string;
  label: string;
  type: FieldType;
  description?: string;
  required: boolean;
  enum?: string[];
  allowOther?: boolean;
  value: unknown;
  set: boolean;
  secret?: boolean;
  reference?: boolean;
  readOnly?: boolean;
  unknown?: boolean;
  fields?: FormField[];
  items?: FormField[];
  entries?: FormField[];
  template?: FormField;
  // The keys a map's new entry is offered; it takes others too.
  keys?: string[];
  findings?: Finding[];
}

export interface FormAction {
  title: string;
  command: string;
  arguments: unknown[];
}

export interface Form {
  uri: string;
  kind: 'event' | 'source' | 'destination' | 'workspace' | string;
  readOnly: boolean;
  readOnlyReason?: string;
  actions: FormAction[];
  fields: FormField[];
  findings: Finding[];
}

export interface FormChange {
  path: PathSegment[];
  value: unknown;
}

// Messages between the extension and the form editor's webview.
// dirty: the document has changes not saved yet.
export type ToWebview =
  | { type: 'form'; form: Form; dirty: boolean }
  | { type: 'error'; message: string }
  | { type: 'dirty'; dirty: boolean };
export type FromWebview =
  | { type: 'ready' }
  | { type: 'save' }
  | { type: 'edit'; changes: FormChange[] }
  | { type: 'run'; action: FormAction }
  | { type: 'openText'; line?: number };
