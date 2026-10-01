// The client half of the admin's extension points (Go: admin_assets.go).
//
// The shell loads a bootstrap script that defines window.gotailAdmin and a queue;
// scripts the app or a library registered push into that queue. This module
// drains it, keeps what was registered, and installs the helpers the SPA is able
// to provide. Registration therefore works whether a script runs before or after
// the bundle, and a script that registers after mount is picked up too.
import * as React from "react";
import { useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { Link, useLocation } from "react-router-dom";
import { toast } from "@heroui/react";

import { api } from "./api";
import { hasPermission, useAuth, type User } from "./auth";
import { NotFoundPage } from "./pages/not-found";

// ActionTarget is as much of one row — or of the object a form is editing — as an
// extension's action gets: an id to act on, a label to name it with, and whatever
// else that screen happens to know about it.
export type ActionTarget = {
  id: number | string;
  label: string;
  // type is the resource's own subtype: a page's content type, an image's mime
  // type, a snippet's table. Empty where the resource has none.
  type?: string;
  [key: string]: unknown;
};

// Extras is what a script gets when it runs: the same client, permissions and
// navigation the admin's own screens use. Nothing here authorizes anything — the
// API decides — these only keep an extension consistent with the UI around it.
export type Extras = {
  api: typeof api;
  hasPerm: (perm?: string) => boolean;
  navigate: (to: string) => void;
  toast: (kind: "ok" | "err", text: string) => void;
  ui: {
    // mount renders a React element into an element, using the framework's own
    // React: a script that brings its own copy breaks hooks and context.
    mount: (el: HTMLElement, node: React.ReactNode) => () => void;
    react: typeof React;
  };
};

export type NavSpec = {
  label: string;
  to: string;
  perm?: string;
  group?: "content" | "site";
  // render fills the page the entry opens. Without it the entry links to a
  // screen the framework already has.
  render?: (el: HTMLElement, extras: Extras) => void;
};

export type CardSpec = {
  title: string;
  render: (el: HTMLElement, extras: Extras) => void;
};

export type BlockEditorSpec = {
  render: (el: HTMLElement, ctx: { value: unknown; onChange: (value: unknown) => void; extras: Extras }) => void;
};

// FieldEditorSpec is the same for one field kind of a page or snippet form. The
// framework renders kinds it knows and a plain input for the rest; a project's
// own field type gets its editor here.
export type FieldEditorSpec = {
  render: (el: HTMLElement, ctx: { value: unknown; onChange: (value: unknown) => void; view: unknown; extras: Extras }) => void;
};

export type SlotSpec = (el: HTMLElement, ctx: Record<string, unknown> & Extras) => void | (() => void);

// LifecycleEvent names what a script can be told about. They describe the object
// the admin is showing — the screen it is on, a form it saved, the account that
// signed in — rather than which widget happened to open.
export type LifecycleEvent = "screen" | "save" | "signIn";

// ActionResource names the screens an action can be registered for.
export type ActionResource =
  | "pages"
  | "media"
  | "documents"
  | "snippets"
  | "redirects"
  | "sites"
  | "groups"
  | "users"
  | "settings";

// ActionPlace is where an action is offered: the selection toolbar, the row's own
// icons, or the action bar of the form a screen shows.
export type ActionPlace = "toolbar" | "row" | "form";

// ActionSpec is one action on one screen. Which screen is the registration
// function a script calls — registerPageAction, registerMediaAction and so on — so
// the spec says only what to show and what to do. targets is always an array: the
// selection, the one row, or the object being edited.
export type ActionSpec = {
  key: string;
  label: string;
  // description is what the action does, in one sentence: the button's tooltip, and
  // the second line of its menu item. Where why has something to say, that wins —
  // why it cannot run matters more than what it would have done.
  description?: string;
  place: ActionPlace | ActionPlace[];
  perm?: string;
  // types and applies decide which rows it is offered for. types compares the
  // resource's own subtype — a page's content type, an image's mime type, a
  // snippet's table — and applies adds anything else the row knows.
  types?: string[];
  applies?: (target: ActionTarget) => boolean;
  // why is the reason the action cannot be used here: any text disables it and is
  // shown as the reason, an empty string leaves it enabled. Leaving it out is the
  // same as returning "". It is given the same context run is — the rows, the place
  // the action is being offered in, and in a form the values being edited — so one
  // registration can answer differently in a toolbar, a row and a form.
  why?: (ctx: ActionContext) => string;
  // confirm, when it returns text, asks before running: the dialog shows that text
  // and the action runs only if it is confirmed. Offered in a toolbar and a form; a
  // row's icon button has no room for a question.
  confirm?: (ctx: ActionContext) => string;
  // confirmLabel is what the dialog's button says, when the action's own label is
  // not an instruction — "Run the audit" rather than "Audit site".
  confirmLabel?: string;
  // when decides whether the action is offered here at all: false and there is no
  // button, no menu item and nothing to read. It is given the same context why is —
  // the rows, the place, and in a form the values being edited — so a registration can
  // be offered in a form and not in a row. Leaving it out offers the action everywhere
  // it fits. For "offered, but not usable yet" use why instead: a disabled button
  // teaches the editor what would make it available, a hidden one teaches nothing.
  when?: (ctx: ActionContext) => boolean;
  // tone marks a destructive action, the way the framework draws its own.
  tone?: "default" | "danger";
  run: (ctx: ActionContext) => void | { results?: unknown[] } | Promise<void | { results?: unknown[] }>;
};

// ActionSpecBase is an action without the place it is offered in. A block action is
// offered on a block, beside that block's own move and remove buttons, so it has no
// place to name — and everything that reads an action only needs these fields.
export type ActionSpecBase = Omit<ActionSpec, "place">;

// BlockActionSpec is one action on one block. types picks which kinds of block it is
// offered on, the same field a screen's action uses for a page's content type; an action
// with no types is offered on every block. There is no confirm: the block header only
// has room for an icon button, which cannot ask a question.
export type BlockActionSpec = Omit<ActionSpecBase, "confirm" | "confirmLabel">;

// RichTextActionSpec is one action in a rich text field's toolbar. Like a block action it
// is a button with a tooltip, so it has neither a place nor a confirm.
export type RichTextActionSpec = Omit<ActionSpecBase, "confirm" | "confirmLabel">;

// RichText is what a rich text action is handed: the field it sits in, and what it can do
// to it. Writing is deliberate — an action that could only read would have nothing to
// do — and whether a write is safe is the script author's call, not the field's.
export type RichText = {
  // name is the field's name, the key its value is stored under.
  name: string;
  // html is the field's value as it stands, unsaved edits included.
  html: string;
  // selection is the text the editor has selected, or "".
  selection: string;
  // setHTML replaces the whole value; insert drops markup in at the caret, replacing the
  // selection — which is what wrapping the selected text in something wants.
  setHTML: (html: string) => void;
  insert: (html: string) => void;
};

// ActionContext is what run is called with. The rows travel under the resource's
// own name — pages for a page action, media for a media action — so a script reads
// ctx.pages, the same word as in registerPageAction.
export type ActionContext = Extras &
  Partial<Record<ActionResource, ActionTarget[]>> & {
    resource: ActionResource;
    place: ActionPlace;
    // refresh reloads the list the action ran from. Empty in a form, which owns
    // its own state.
    refresh: () => void;
    // data and save exist in a form: the current values (unsaved edits included)
    // and the save the framework's own buttons use.
    data?: Record<string, unknown>;
    save?: () => Promise<void>;
    // blocks is the block a block action is offered on: one entry, the block being
    // edited, whose id is the editor's own handle for it.
    blocks?: ActionTarget[];
    // richText is the field a rich text action sits in.
    richText?: RichText;
  };

// actionContext builds that context: one place knows how a resource's name maps
// onto the rows it acts on.
export function actionContext(
  helpers: Extras,
  resource: ActionResource,
  place: ActionPlace,
  targets: ActionTarget[],
  opts: { refresh?: () => void; data?: Record<string, unknown>; save?: () => Promise<void> } = {}
): ActionContext {
  return {
    ...helpers,
    resource,
    place,
    refresh: opts.refresh ?? (() => {}),
    data: opts.data,
    save: opts.save,
    [resource]: targets,
  };
}

// An action as the registry keeps it: the spec plus the screen its registration
// function was for.
type RegisteredAction = ActionSpec & { resource: ActionResource };

// The registration functions, one per screen: a script says which screen it means by
// the name it calls.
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

export type Registry = {
  nav: NavSpec[];
  cards: CardSpec[];
  editors: Map<string, BlockEditorSpec>;
  fieldEditors: Map<string, FieldEditorSpec>;
  actions: RegisteredAction[];
  blockActions: BlockActionSpec[];
  richTextActions: RichTextActionSpec[];
  slots: Map<string, SlotSpec[]>;
  listeners: Map<string, ((ctx: Record<string, unknown>) => void)[]>;
  ready: ((extras: Extras) => void)[];
};

const empty: Registry = {
  nav: [],
  cards: [],
  editors: new Map(),
  fieldEditors: new Map(),
  actions: [],
  blockActions: [],
  richTextActions: [],
  slots: new Map(),
  listeners: new Map(),
  ready: [],
};
let registry: Registry = empty;
let extras: Extras | null = null;
const listeners = new Set<() => void>();

function emit() {
  registry = { ...registry, slots: new Map(registry.slots), listeners: new Map(registry.listeners) };
  for (const l of listeners) l();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

function snapshot() {
  return registry;
}

// publish tells every script listening for an event what the admin is showing.
export function publish(event: LifecycleEvent, ctx: Record<string, unknown>) {
  const handlers = registry.listeners.get(event);
  if (!handlers) return;
  for (const h of handlers) {
    try {
      h(ctx);
    } catch (err) {
      // One broken listener must not stop the admin: it is a script's bug, and
      // the console is where a script's bugs belong.
      console.error(`gotailAdmin.on("${event}") failed`, err);
    }
  }
}

// apply adds one registration. The screen an action is for travels in the queue
// kind ("action:pages"), so one path serves every registration function.
function apply(kind: string, spec: unknown) {
  if (kind.startsWith("action:")) {
    const resource = kind.slice("action:".length) as ActionResource;
    if (isAction(spec)) registry.actions.push({ ...spec, resource });
    emit();
    return;
  }
  switch (kind) {
    case "nav":
      if (isNav(spec)) registry.nav.push(spec);
      break;
    case "blockAction":
      if (isBlockAction(spec)) registry.blockActions.push(spec);
      break;
    case "richTextAction":
      if (isBlockAction(spec)) registry.richTextActions.push(spec);
      break;
    case "card":
      if (isCard(spec)) registry.cards.push(spec);
      break;
    case "blockEditor":
      if (isEditor(spec)) registry.editors.set(spec.type, spec.editor);
      break;
    case "fieldEditor":
      if (isFieldEditor(spec)) registry.fieldEditors.set(spec.kind, spec.editor);
      break;

    case "slot":
      if (isSlot(spec)) registry.slots.set(spec.name, [...(registry.slots.get(spec.name) ?? []), spec.slot]);
      break;
    case "on":
      if (isListener(spec)) {
        const list = registry.listeners.get(spec.event) ?? [];
        registry.listeners.set(spec.event, [...list, spec.fn]);
      }
      break;
    case "ready":
      if (typeof spec === "function") {
        if (extras) (spec as (e: Extras) => void)(extras);
        else registry.ready.push(spec as (e: Extras) => void);
      }
      break;
  }
  emit();
}

function isNav(spec: unknown): spec is NavSpec {
  const s = spec as NavSpec;
  return !!s && typeof s.label === "string" && typeof s.to === "string";
}
function isBlockAction(spec: unknown): spec is BlockActionSpec {
  const s = spec as BlockActionSpec;
  return !!s && typeof s.key === "string" && typeof s.label === "string" && typeof s.run === "function";
}
function isCard(spec: unknown): spec is CardSpec {
  const s = spec as CardSpec;
  return !!s && typeof s.title === "string" && typeof s.render === "function";
}
function isEditor(spec: unknown): spec is { type: string; editor: BlockEditorSpec } {
  const s = spec as { type: string; editor: BlockEditorSpec };
  return !!s && typeof s.type === "string" && !!s.editor && typeof s.editor.render === "function";
}
function isFieldEditor(spec: unknown): spec is { kind: string; editor: FieldEditorSpec } {
  const s = spec as { kind: string; editor: FieldEditorSpec };
  return !!s && typeof s.kind === "string" && !!s.editor && typeof s.editor.render === "function";
}
function isAction(spec: unknown): spec is ActionSpec {
  const s = spec as ActionSpec;
  return !!s && typeof s.key === "string" && typeof s.label === "string" && typeof s.run === "function" && !!s.place;
}
function isSlot(spec: unknown): spec is { name: string; slot: SlotSpec } {
  const s = spec as { name: string; slot: SlotSpec };
  return !!s && typeof s.name === "string" && typeof s.slot === "function";
}
function isListener(spec: unknown): spec is { event: LifecycleEvent; fn: (ctx: Record<string, unknown>) => void } {
  const s = spec as { event: LifecycleEvent; fn: (ctx: Record<string, unknown>) => void };
  return !!s && typeof s.event === "string" && typeof s.fn === "function";
}

// install drains the queue and takes the registration functions over, so a script
// that registers after the admin has mounted is applied at once. It is called
// again when the signed-in account changes, because hasPerm depends on it.
export function install(helpers: { user: User | null; navigate: (to: string) => void }) {
  const g = (window as unknown as { gotailAdmin?: Record<string, unknown> }).gotailAdmin;
  if (!g) return; // no shell bootstrap: the SPA is being served standalone (dev)

  extras = {
    api,
    hasPerm: (perm?: string) => !perm || hasPermission(helpers.user, perm),
    navigate: helpers.navigate,
    toast: (kind, text) => (kind === "ok" ? toast.success(text) : toast.danger(text)),
    ui: {
      mount: mountReact,
      react: React,
    },
  };

  const queue = (g.queue as { kind: string; spec: unknown }[] | undefined) ?? [];
  for (const item of queue) apply(item.kind, item.spec);
  (g.queue as unknown[]) = [];

  g.registerNavItem = (spec: NavSpec) => apply("nav", spec);
  g.registerDashboardCard = (spec: CardSpec) => apply("card", spec);
  g.registerBlockEditor = (type: string, editor: BlockEditorSpec) => apply("blockEditor", { type, editor });
  g.registerFieldEditor = (kind: string, editor: FieldEditorSpec) => apply("fieldEditor", { kind, editor });
  for (const [resource, name] of ACTION_NAMES) {
    // Each function is the same mechanism with the screen already filled in, so a
    // script never passes a resource.
    g[`register${name}Action`] = (spec: ActionSpec) => apply(`action:${resource}`, spec);
  }
  g.registerSlot = (name: string, slot: SlotSpec) => apply("slot", { name, slot });
  g.on = (event: LifecycleEvent, fn: (ctx: Record<string, unknown>) => void) => apply("on", { event, fn });
  g.ready = (fn: (e: Extras) => void) => apply("ready", fn);

  // The helpers a script was told to expect only exist from here on.
  Object.assign(g, extras);
}

// mountReact renders node into el with the framework's React and returns a
// function that unmounts it.
function mountReact(el: HTMLElement, node: React.ReactNode): () => void {
  const root = createRoot(el);
  root.render(node);
  return () => root.unmount();
}

// useRegistry re-renders a screen when something registers.
export function useRegistry(): Registry {
  return useSyncExternalStore(subscribe, snapshot);
}

// useExtras is the helper set, once the admin has installed it.
export function useExtras(): Extras | null {
  return extras;
}

// useHasPerm hides what the account's group cannot open, the same way the
// admin's own entries are hidden.
export function useHasPerm(): (perm?: string) => boolean {
  const { user } = useAuth();
  return (perm?: string) => !perm || hasPermission(user, perm);
}

// useSlots is what was registered for one named place.
export function useSlots(name: string): SlotSpec[] {
  const reg = useRegistry();
  return reg.slots.get(name) ?? [];
}

// actionsFor is one place's actions for one resource, with the reason each is
// unavailable. A toolbar keeps an action that does not fit the selection —
// disabled, saying why, the way Move already behaves — while a row or a form hides
// it, since there a disabled button on every row or screen is noise.
//
// It is a plain function as well as a hook's body because a table asks it once per
// row, and a hook cannot be called in a loop.
// ActionQuery is what a screen asks with: which screen and place, which rows, what
// the account may do, and — in a form — the values being edited.
export type ActionQuery = {
  resource: ActionResource;
  place: ActionPlace;
  targets: ActionTarget[];
  held: (perm?: string) => boolean;
  helpers: Extras;
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
  refresh?: () => void;
};

export type ActionView = { spec: ActionSpecBase; why: string; disabled: boolean };

export function actionsFor(reg: Registry, q: ActionQuery): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.actions) {
    if (spec.resource !== q.resource || !placesOf(spec).includes(q.place) || !q.held(spec.perm)) continue;
    const ctx = actionContext(q.helpers, q.resource, q.place, q.targets, { data: q.data, save: q.save, refresh: q.refresh });
    if (!askWhen(spec, ctx)) continue;
    const fits = fitsTargets(spec, q.targets);
    if (!fits && q.place !== "toolbar") continue;
    const own = askWhy(spec, ctx);
    const why = fits ? own : reasonFor(spec, q.targets);
    out.push({ spec, why, disabled: !fits || !!own });
  }
  return out;
}

// useActions is the same for one screen, with the helpers and the account's
// permissions filled in.
export function useActions(q: Omit<ActionQuery, "held" | "helpers">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return actionsFor(reg, { ...q, held, helpers });
}

// BlockActionQuery is what one block asks: which block it is, which page it is on, and
// the form it sits in.
export type BlockActionQuery = {
  type: string;
  block: ActionTarget;
  page?: ActionTarget;
  held: (perm?: string) => boolean;
  helpers: Extras;
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
};

// blockContext is the context a block action runs with — the same one its why and when
// were asked with, so an action cannot be told one thing and handed another.
export function blockContext(
  helpers: Extras,
  q: { block: ActionTarget; page?: ActionTarget; data?: Record<string, unknown>; save?: () => Promise<void> },
): ActionContext {
  return {
    ...helpers,
    resource: "pages",
    place: "form",
    refresh: () => {},
    data: q.data,
    save: q.save,
    blocks: [q.block],
    ...(q.page ? { pages: [q.page] } : {}),
  };
}

// blockActionsFor answers with the same view a screen's actions produce, so a block's
// buttons carry the same reasons and the same disabled state. The block action has no
// screen of its own, so its context says what it is: a block on the page being edited.
export function blockActionsFor(reg: Registry, q: BlockActionQuery): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.blockActions) {
    if (!q.held(spec.perm)) continue;
    if (spec.types && !spec.types.includes(q.type)) continue;
    const ctx = blockContext(q.helpers, q);
    if (!askWhen(spec, ctx)) continue;
    const why = askWhy(spec, ctx);
    out.push({ spec, why, disabled: !!why });
  }
  return out;
}

// useBlockActions is blockActionsFor for one block, with the helpers and the account's
// permissions filled in.
export function useBlockActions(q: Omit<BlockActionQuery, "held" | "helpers">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return blockActionsFor(reg, { ...q, held, helpers });
}

// richTextContext is the context a rich text action runs with.
export function richTextContext(helpers: Extras, field: RichText): ActionContext {
  return { ...helpers, resource: "pages", place: "form", refresh: () => {}, richText: field };
}

// richTextActionsFor answers with the same view a screen's actions produce, so the
// field's buttons carry the same reasons and the same disabled state.
export function richTextActionsFor(
  reg: Registry,
  q: { field: RichText; held: (perm?: string) => boolean; helpers: Extras; data?: Record<string, unknown> },
): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.richTextActions) {
    if (!q.held(spec.perm)) continue;
    const ctx = richTextContext(q.helpers, q.field);
    if (!askWhen(spec, ctx)) continue;
    const why = askWhy(spec, ctx);
    out.push({ spec, why, disabled: !!why });
  }
  return out;
}

// useRichTextActions is richTextActionsFor for one field, with the helpers and the
// account's permissions filled in.
export function useRichTextActions(q: { field: RichText }): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return richTextActionsFor(reg, { ...q, held, helpers });
}

// askWhy asks an action why it cannot run. A script''s own bug must not take the
// screen down with it: a throw is treated as "no reason" and left in the console.
// askWhen asks whether an action is offered here at all. A script that throws while
// answering is taken to mean yes, so its own bug cannot take an action away from the
// editor without saying so.
export function askWhen(spec: ActionSpecBase, ctx: ActionContext): boolean {
  try {
    return spec.when?.(ctx) ?? true;
  } catch (e) {
    console.error(`gotail: the when of action ${spec.key} threw`, e);
    return true;
  }
}

export function askWhy(spec: ActionSpecBase, ctx: ActionContext): string {
  try {
    return spec.why?.(ctx) ?? "";
  } catch (err) {
    console.error(`gotailAdmin: why of "${spec.key}" failed`, err);
    return "";
  }
}

// askConfirm is the same for the text a confirmation dialog shows.
export function askConfirm(spec: ActionSpecBase, ctx: ActionContext): string {
  try {
    return spec.confirm?.(ctx) ?? "";
  } catch (err) {
    console.error(`gotailAdmin: confirm of "${spec.key}" failed`, err);
    return "";
  }
}
// invokeAction runs one action and reports what it returned. A script's failure is
// told to the user rather than left in the console: the button did nothing, and
// silence would read as a bug in the admin.
export async function invokeAction(spec: ActionSpecBase, ctx: ActionContext): Promise<unknown[] | undefined> {
  try {
    const out = await spec.run(ctx);
    return (out as { results?: unknown[] } | undefined)?.results;
  } catch (err) {
    ctx.toast("err", err instanceof Error ? err.message : `${spec.label} failed`);
    return undefined;
  }
}

function placesOf(spec: ActionSpec): ActionPlace[] {
  return Array.isArray(spec.place) ? spec.place : [spec.place];
}

// fitsTargets reports whether an action is offered for these rows.
function fitsTargets(spec: ActionSpec, targets: ActionTarget[]): boolean {
  if (targets.length === 0) return false;
  return targets.every((t) => (!spec.types || spec.types.includes(t.type ?? "")) && (!spec.applies || spec.applies(t)));
}

// reasonFor is what a disabled button says: which types it wanted.
function reasonFor(spec: ActionSpec, targets: ActionTarget[]): string {
  if (spec.types?.length) {
    const names = spec.types.map(humanizeType).join(", ");
    const all = targets.every((t) => spec.types?.includes(t.type ?? ""));
    return all ? `${spec.label} is unavailable here.` : `Only ${names}.`;
  }
  return `${spec.label} is unavailable here.`;
}

// humanizeType turns a content type name into something to read: "models.
// ArticlePage" is "ArticlePage", and a bare name is spaced out.
function humanizeType(name: string): string {
  const bare = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : name;
  return bare.replace(/([a-z0-9])([A-Z])/g, "$1 $2");
}

// Slot is a named place a script can add to. render is called with the element
// to fill and whatever the screen knows; a caller that passes changing context
// memoizes it, so the effect runs when the data does.
export function Slot({ name, ctx }: { name: string; ctx?: Record<string, unknown> }) {
  const slots = useSlots(name);
  const helpers = useExtras();
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = ref.current;
    if (!host || !helpers || slots.length === 0) return;
    host.replaceChildren();
    const cleanups: (() => void)[] = [];
    for (const slot of slots) {
      const child = document.createElement("div");
      host.appendChild(child);
      const out = slot(child, { ...ctx, ...helpers });
      if (typeof out === "function") cleanups.push(out);
    }
    return () => {
      for (const c of cleanups) c();
      host.replaceChildren();
    };
  }, [slots, helpers, ctx]);
  if (slots.length === 0) return null;
  return <div ref={ref} />;
}

// ExtensionRoute renders the page a registered nav entry opens, and the admin's
// not-found screen for a path nothing registered.
export function ExtensionRoute() {
  const { pathname } = useLocation();
  const reg = useRegistry();
  const held = useHasPerm();
  const item = reg.nav.find((n) => n.render && stripSlash(n.to) === stripSlash(pathname) && held(n.perm));
  if (!item) return <NotFoundPage />;
  return <ExtensionPage item={item} />;
}

function ExtensionPage({ item }: { item: NavSpec }) {
  const host = useExtrasHost(item.render);
  return (
    <div>
      <h1 className="mb-4 text-xl font-semibold">{item.label}</h1>
      <div ref={host} />
    </div>
  );
}

// ExtensionCards renders what a script registered for the dashboard.
export function ExtensionCards() {
  const reg = useRegistry();
  if (reg.cards.length === 0) return null;
  return (
    <div className="mb-8 grid gap-4">
      {reg.cards.map((card) => (
        <ExtensionCard key={card.title} card={card} />
      ))}
    </div>
  );
}

function ExtensionCard({ card }: { card: CardSpec }) {
  const host = useExtrasHost(card.render);
  return (
    <section className="rounded-xl border border-default-200 p-4">
      <h2 className="mb-3 text-sm font-semibold">{card.title}</h2>
      <div ref={host} />
    </section>
  );
}

// useExtrasHost gives a script the element to fill, and calls it once the
// helpers exist.
function useExtrasHost(render?: (el: HTMLElement, extras: Extras) => void) {
  const ref = useRef<HTMLDivElement>(null);
  const helpers = useExtras();
  useEffect(() => {
    if (!ref.current || !render || !helpers) return;
    render(ref.current, helpers);
  }, [render, helpers]);
  return ref;
}

// useBlockEditor is a script's editor for one block type, when it registered one.
export function useBlockEditor(type: string): BlockEditorSpec | undefined {
  const reg = useRegistry();
  return reg.editors.get(type);
}

// ExtensionBlockEditor hands one block's editing surface to a script: that is how
// a library gives its own block type a real editor instead of the raw-JSON
// fallback. The script reads the stored value once and writes changes back
// through onChange, and the framework keeps the block's own chrome around it.
export function ExtensionBlockEditor({
  spec,
  value,
  onChange,
}: {
  spec: BlockEditorSpec;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const mount = useScriptHost(spec.render, value, onChange);
  return <div ref={mount} className="mt-1" />;
}

// useFieldEditor is a script's editor for one field kind, when it registered one.
export function useFieldEditor(kind: string): FieldEditorSpec | undefined {
  const reg = useRegistry();
  return reg.fieldEditors.get(kind);
}

// ExtensionFieldEditor is the same handover for a form field.
export function ExtensionFieldEditor({
  spec,
  view,
  value,
  onChange,
}: {
  spec: FieldEditorSpec;
  view: unknown;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const helpers = useExtras();
  const initial = useRef(value);
  const viewRef = useRef(view);
  viewRef.current = view;
  const change = useRef(onChange);
  change.current = onChange;
  useEffect(() => {
    if (!ref.current || !helpers) return;
    spec.render(ref.current, {
      value: initial.current,
      view: viewRef.current,
      onChange: (v) => change.current(v),
      extras: helpers,
    });
  }, [spec, helpers]);
  return <div ref={ref} />;
}

// useScriptHost mounts an editing surface once and keeps the latest onChange: the
// editing belongs to the script from there, so neither a re-render nor a new
// callback may tear it down and start over.
function useScriptHost(
  render: (el: HTMLElement, ctx: { value: unknown; onChange: (v: unknown) => void; extras: Extras }) => void,
  value: unknown,
  onChange: (v: unknown) => void
) {
  const ref = useRef<HTMLDivElement>(null);
  const helpers = useExtras();
  const initial = useRef(value);
  const change = useRef(onChange);
  change.current = onChange;
  useEffect(() => {
    if (!ref.current || !helpers) return;
    render(ref.current, { value: initial.current, onChange: (v) => change.current(v), extras: helpers });
  }, [render, helpers]);
  return ref;
}

// useScreenWatch tells scripts which screen the admin is on.
export function useScreenWatch() {
  const { pathname } = useLocation();
  useEffect(() => {
    publish("screen", { path: pathname });
  }, [pathname]);
}

// useSignInWatch tells scripts who signed in, once the account is known.
export function useSignInWatch() {
  const { user } = useAuth();
  useEffect(() => {
    if (user) publish("signIn", { user });
  }, [user]);
}

// ExtensionNavItem is a registered sidebar entry.
export function ExtensionNavItem({ item, active, onNavigate }: { item: NavSpec; active: boolean; onNavigate: () => void }) {
  return (
    <Link
      to={item.to}
      onClick={onNavigate}
      className={`flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors ${
        active ? "bg-white/10 text-white" : "text-zinc-400 hover:bg-white/10 hover:text-white"
      }`}
    >
      <ExtensionIcon />
      <span className="truncate">{item.label}</span>
    </Link>
  );
}

// ExtensionIcon marks an entry as coming from the app rather than the framework.
export function ExtensionIcon({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" className={className ?? "size-4"} aria-hidden="true">
      <path d="M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z" strokeLinejoin="round" />
    </svg>
  );
}

function stripSlash(p: string) {
  return p.replace(/\/+$/, "");
}
