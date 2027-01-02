// What a script can add to the admin (Go: internal/spa/added.go). The bootstrap script there defines
// window.gotailAdmin and queues the calls that install then repeats.

import * as React from "react";
import { useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import type { ActionResource, BlockActionSpec, RegisteredAction, RichTextActionSpec } from "./actions";
import { api } from "./api";
import type { User } from "./auth";
import { toast } from "./toast";

// Extras is what a script gets: the client, permissions and navigation of the admin's own
// screens. hasPerm only decides what to show; the API authorizes every request.
export type Extras = {
  api: typeof api;
  hasPerm: (perm?: string) => boolean;
  navigate: (to: string) => void;
  toast: (kind: "ok" | "err", text: string) => void;
  ui: {
    // mount renders a React element, created with ui.react, into el and returns a function
    // that unmounts it. A second copy of React breaks hooks and context.
    mount: (el: HTMLElement, node: React.ReactNode) => () => void;
    react: typeof React;
  };
};

// Cleanup is an optional function a render returns, called when its element goes away.
export type Cleanup = void | (() => void);

export type NavSpec = {
  label: string;
  to: string;
  perm?: string;
  group?: "content" | "site";
  // render fills the page the entry opens. Without it the entry links to an existing screen.
  render?: (el: HTMLElement, extras: Extras) => Cleanup;
};

export type CardSpec = {
  title: string;
  render: (el: HTMLElement, extras: Extras) => Cleanup;
};

export type SlotSpec = (el: HTMLElement, ctx: Record<string, unknown> & Extras) => Cleanup;

type EditorContext = { value: unknown; onChange: (value: unknown) => void; extras: Extras };

export type BlockEditorSpec = {
  render: (el: HTMLElement, ctx: EditorContext) => Cleanup;
};

// FieldEditorSpec replaces the editor of one field kind in every form.
export type FieldEditorSpec = {
  render: (el: HTMLElement, ctx: EditorContext & { view: unknown }) => Cleanup;
};

// RichTextEditorSpec draws every rich text field and block, in place of the built-in editor.
export type RichTextEditorSpec = {
  render: (el: HTMLElement, ctx: RichTextContext) => RichTextHandle;
};

export type RichTextContext = {
  // value is what is stored. Config.RichText in Go turns it into HTML for the site.
  value: string;
  onChange: (value: string) => void;
  label: string;
  readOnly: boolean;
  // allows tells whether the field offers a feature, such as "h2" or "bold" (Go: the tag features= or without=).
  allows: (feature: string) => boolean;
  // actions holds the buttons of registerRichTextAction. Put it into the toolbar.
  actions: HTMLElement;
  // The admin's own dialogs, which answer null when nothing was chosen. now is the present
  // address. "page:7", "document:3" and "image:5" stay right when that gets another address.
  chooseLink: (now?: string) => Promise<{ href: string; title: string } | null>;
  chooseImage: (now?: string) => Promise<{ src: string; title: string } | null>;
  // uploadImage puts a file into the images of the site. A refusal is a message to the user, and null. A save waits for it as
  // long as isIn says that the image is still in the text.
  uploadImage: (file: File, isIn?: () => boolean) => Promise<{ src: string; title: string } | null>;
  // lookUp tells what such an address refers to, or null when that is gone.
  // width is for a picture that a browser would make as wide as there is room: an SVG.
  lookUp: (address: string) => Promise<{ title: string; url: string; alt?: string; width?: number } | null>;
  extras: Extras;
};

export type RichTextHandle = {
  // setValue shows a value that was changed elsewhere. It must not call onChange.
  setValue: (value: string) => void;
  // selection returns the selected text, and insert replaces it with a piece of a value.
  selection: () => string;
  insert: (value: string) => void;
  destroy: () => void;
};

// LifecycleEvent: a screen was opened, a page draft was saved, or the signed-in account became known.
export type LifecycleEvent = "screen" | "save" | "signIn";

export type Registry = {
  nav: NavSpec[];
  cards: CardSpec[];
  editors: Map<string, BlockEditorSpec>;
  fieldEditors: Map<string, FieldEditorSpec>;
  actions: RegisteredAction[];
  blockActions: BlockActionSpec[];
  richTextActions: RichTextActionSpec[];
  richTextEditor?: RichTextEditorSpec;
  slots: Map<string, SlotSpec[]>;
  listeners: Map<string, ((ctx: Record<string, unknown>) => void)[]>;
};

let registry: Registry = {
  nav: [],
  cards: [],
  editors: new Map(),
  fieldEditors: new Map(),
  actions: [],
  blockActions: [],
  richTextActions: [],
  slots: new Map(),
  listeners: new Map(),
};

const listeners = new Set<() => void>();

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

function changed() {
  registry = { ...registry };
  for (const l of listeners) l();
}

export function useRegistry(): Registry {
  return useSyncExternalStore(subscribe, () => registry);
}

export const ownTextEditor = () => registry.richTextEditor;

// guard runs a script's function. Its error must not stop the admin.
export function guard<T>(what: string, fn: () => T): T | undefined {
  try {
    return fn();
  } catch (err) {
    console.error(`gotailAdmin: ${what} failed`, err);
  }
}

export function publish(event: LifecycleEvent, ctx: Record<string, unknown>) {
  for (const fn of registry.listeners.get(event) ?? []) guard(`on("${event}")`, () => fn(ctx));
}

const isText = (v: unknown) => typeof v === "string" && v !== "";

const isFunction = (v: unknown) => typeof v === "function";

const isAction = (spec: any) => isText(spec?.key) && isText(spec.label) && isFunction(spec.run);

function add<T>(map: Map<string, T[]>, key: string, value: T) {
  return map.set(key, [...(map.get(key) ?? []), value]);
}

let account: User | null = null;

let held: (perm?: string) => boolean = () => false;

let go: (to: string) => void = () => {};

let waiting: ((extras: Extras) => void)[] = [];

export const extras: Extras = {
  api,
  hasPerm: (perm) => held(perm),
  navigate: (to) => go(to),
  toast,
  ui: { mount: mountReact, react: React },
};

function mountReact(el: HTMLElement, node: React.ReactNode): () => void {
  const root = createRoot(el);
  root.render(node);
  return () => queueMicrotask(() => root.unmount()); // React may still be drawing
}

const ACTION_NAMES: [ActionResource, string][] = [
  ["pages", "Page"],
  ["media", "Media"],
  ["documents", "Document"],
  ["snippets", "Snippet"],
  ["redirects", "Redirect"],
  ["sites", "Site"],
  ["groups", "Group"],
  ["users", "User"],
  ["settings", "Setting"],
];

// Each returns something falsy for arguments it cannot use.
const register: Record<string, (...args: any[]) => unknown> = {
  registerNavItem: (spec) => isText(spec?.label) && isText(spec.to) && registry.nav.push(spec),
  registerDashboardCard: (spec) => isText(spec?.title) && isFunction(spec.render) && registry.cards.push(spec),
  registerBlockEditor: (type, editor) => isText(type) && isFunction(editor?.render) && registry.editors.set(type, editor),
  registerFieldEditor: (kind, editor) => isText(kind) && isFunction(editor?.render) && registry.fieldEditors.set(kind, editor),
  registerBlockAction: (spec) => isAction(spec) && registry.blockActions.push(spec),
  registerRichTextAction: (spec) => isAction(spec) && registry.richTextActions.push(spec),
  registerRichTextEditor: (spec) => isFunction(spec?.render) && (registry.richTextEditor = spec),
  registerSlot: (name, slot) => isText(name) && isFunction(slot) && add(registry.slots, name, slot),
  on: (event, fn) => isText(event) && isFunction(fn) && add(registry.listeners, event, fn),
  ready: (fn) => {
    if (!isFunction(fn)) return false;
    if (account) guard("ready", () => fn(extras));
    else waiting.push(fn); // until somebody has signed in
    return true;
  },
};

// install puts the real functions in place of the bootstrap's and repeats the queued calls.
export function install(navigate: (to: string) => void) {
  go = navigate;
  const g = ((window as any).gotailAdmin ??= {});
  Object.assign(g, extras);
  for (const [name, fn] of Object.entries(register)) {
    g[name] = (...args: unknown[]) => {
      if (!fn(...args)) console.error(`gotailAdmin.${name}: something is missing in`, ...args);
      changed();
    };
  }
  for (const [name, args] of (g.queue ?? []) as [string, unknown[]][]) g[name](...args);
  g.queue = [];
}

export function accountChanged(user: User | null, can: (perm?: string) => boolean) {
  account = user;
  held = can;
  changed(); // hasPerm answers differently now
  if (!user) return;
  const fns = waiting;
  waiting = [];
  for (const fn of fns) guard("ready", () => fn(extras));
  publish("signIn", { user });
}

for (const [resource, name] of ACTION_NAMES) {
  register[`register${name}Action`] = (spec) => isAction(spec) && spec.place && registry.actions.push({ ...spec, resource });
}
