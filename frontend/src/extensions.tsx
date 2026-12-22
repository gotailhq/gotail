// The client half of the admin's extension points (Go: admin_assets.go). The bootstrap
// script there defines window.gotailAdmin and queues the calls that install then repeats.
import * as React from "react";
import { useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { Link, useLocation } from "react-router-dom";
import { toast } from "@heroui/react";

import { api } from "./api";
import { hasPermission, useAuth, type User } from "./auth";
import { NotFoundPage } from "./pages/not-found";

// ActionTarget is one row, or the object a form is editing, as an action sees it.
export type ActionTarget = {
  id: number | string;
  label: string;
  // type is the resource's subtype, such as a page's content type. It may be missing.
  type?: string;
  [key: string]: unknown;
};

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

export type NavSpec = {
  label: string;
  to: string;
  perm?: string;
  group?: "content" | "site";
  // render fills the page the entry opens. Without it the entry links to an existing
  // screen.
  render?: (el: HTMLElement, extras: Extras) => Cleanup;
};

// Cleanup is an optional function a render returns, called when its element goes away.
export type Cleanup = void | (() => void);

export type CardSpec = {
  title: string;
  render: (el: HTMLElement, extras: Extras) => Cleanup;
};

type EditorContext = { value: unknown; onChange: (value: unknown) => void; extras: Extras };

export type BlockEditorSpec = {
  render: (el: HTMLElement, ctx: EditorContext) => Cleanup;
};

// FieldEditorSpec replaces the editor of one field kind in every form.
export type FieldEditorSpec = {
  render: (el: HTMLElement, ctx: EditorContext & { view: unknown }) => Cleanup;
};

export type SlotSpec = (el: HTMLElement, ctx: Record<string, unknown> & Extras) => Cleanup;

// LifecycleEvent names what gotailAdmin.on can listen for: a screen was opened, a page
// draft was saved, or the signed-in account became known.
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

// ActionPlace is where an action is offered: the toolbar above selected pages, a row's
// icons, or a form's action bar.
export type ActionPlace = "toolbar" | "row" | "form";

// ActionSpec is one action on one screen. The registration function names the screen:
// registerPageAction, registerMediaAction and so on.
export type ActionSpec = {
  key: string;
  label: string;
  // description is the button's tooltip and the menu item's second line. A reason from
  // why replaces it.
  description?: string;
  place: ActionPlace | ActionPlace[];
  perm?: string;
  // types limits the action to rows of these types. applies adds a check of your own.
  types?: string[];
  applies?: (target: ActionTarget) => boolean;
  // why returns the reason the action cannot run now, which disables it, or "".
  why?: (ctx: ActionContext) => string;
  // confirm returns a question to ask before running, or "". A row's action never asks.
  confirm?: (ctx: ActionContext) => string;
  // confirmLabel is the text of the dialog's button. The default is label.
  confirmLabel?: string;
  // when returns false to hide the action. Use why for one that is only not usable yet.
  when?: (ctx: ActionContext) => boolean;
  // tone "danger" marks a destructive action.
  tone?: "default" | "danger";
  run: (ctx: ActionContext) => void | { results?: unknown[] } | Promise<void | { results?: unknown[] }>;
};

export type ActionSpecBase = Omit<ActionSpec, "place">;

// BlockActionSpec is an action in a block's header. types limits it to these block types.
export type BlockActionSpec = Omit<ActionSpecBase, "confirm" | "confirmLabel">;

// RichTextActionSpec is an action in every rich text field's toolbar.
export type RichTextActionSpec = Omit<ActionSpecBase, "confirm" | "confirmLabel">;

// RichText is the field a rich text action works on. The editor does not check what an
// action writes.
export type RichText = {
  // name is the form field's name, or "html" inside a block.
  name: string;
  // html is the field's value as it stands, unsaved edits included.
  html: string;
  // selection is the selected text, or "".
  selection: string;
  // setHTML replaces the whole value. insert replaces the selection, or adds at the caret.
  setHTML: (html: string) => void;
  insert: (html: string) => void;
};

// ActionContext is what an action's functions are given. The rows are an array under the
// resource's name: ctx.pages for a page action, ctx.media for a media action.
export type ActionContext = Extras &
  Partial<Record<ActionResource, ActionTarget[]>> & {
    resource: ActionResource;
    place: ActionPlace;
    // refresh reloads the list the action ran from. In a form it does nothing.
    refresh: () => void;
    // data and save are set for a form's action: the current values, unsaved edits
    // included, and the form's own save.
    data?: Record<string, unknown>;
    save?: () => Promise<void>;
    // blocks holds the one block of a block action. Its id is not saved with the page.
    blocks?: ActionTarget[];
    richText?: RichText;
  };

export function actionContext(
  resource: ActionResource,
  place: ActionPlace,
  targets: ActionTarget[],
  opts: { refresh?: () => void; data?: Record<string, unknown>; save?: () => Promise<void> } = {}
): ActionContext {
  return {
    ...extras,
    resource,
    place,
    refresh: opts.refresh ?? (() => {}),
    data: opts.data,
    save: opts.save,
    [resource]: targets,
  };
}

type RegisteredAction = ActionSpec & { resource: ActionResource };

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

function snapshot() {
  return registry;
}

// guard runs a script's function. Its error must not stop the admin.
function guard<T>(what: string, fn: () => T): T | undefined {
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

// Each returns something falsy for arguments it cannot use.
const register: Record<string, (...args: any[]) => unknown> = {
  registerNavItem: (spec) => isText(spec?.label) && isText(spec.to) && registry.nav.push(spec),
  registerDashboardCard: (spec) => isText(spec?.title) && isFunction(spec.render) && registry.cards.push(spec),
  registerBlockEditor: (type, editor) => isText(type) && isFunction(editor?.render) && registry.editors.set(type, editor),
  registerFieldEditor: (kind, editor) => isText(kind) && isFunction(editor?.render) && registry.fieldEditors.set(kind, editor),
  registerBlockAction: (spec) => isAction(spec) && registry.blockActions.push(spec),
  registerRichTextAction: (spec) => isAction(spec) && registry.richTextActions.push(spec),
  registerSlot: (name, slot) => isText(name) && isFunction(slot) && add(registry.slots, name, slot),
  on: (event, fn) => isText(event) && isFunction(fn) && add(registry.listeners, event, fn),
  ready: (fn) => {
    if (!isFunction(fn)) return false;
    if (account) guard("ready", () => fn(extras));
    else waiting.push(fn); // until somebody has signed in
    return true;
  },
};
for (const [resource, name] of ACTION_NAMES) {
  register[`register${name}Action`] = (spec) => isAction(spec) && spec.place && registry.actions.push({ ...spec, resource });
}

let account: User | null = null;
let go: (to: string) => void = () => {};

let waiting: ((extras: Extras) => void)[] = [];

export const extras: Extras = {
  api,
  hasPerm: (perm) => !perm || hasPermission(account, perm),
  navigate: (to) => go(to),
  toast: (kind, text) => (kind === "ok" ? toast.success(text) : toast.danger(text)),
  ui: { mount: mountReact, react: React },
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

export function accountChanged(user: User | null) {
  account = user;
  changed(); // hasPerm answers differently now
  if (!user) return;
  const fns = waiting;
  waiting = [];
  for (const fn of fns) guard("ready", () => fn(extras));
  publish("signIn", { user });
}

function mountReact(el: HTMLElement, node: React.ReactNode): () => void {
  const root = createRoot(el);
  root.render(node);
  return () => root.unmount();
}

// useRegistry re-renders a screen when something registers.
export function useRegistry(): Registry {
  return useSyncExternalStore(subscribe, snapshot);
}

// useHasPerm allows an entry that names no permission.
export function useHasPerm(): (perm?: string) => boolean {
  const { user } = useAuth();
  return (perm?: string) => !perm || hasPermission(user, perm);
}

export type ActionQuery = {
  resource: ActionResource;
  place: ActionPlace;
  targets: ActionTarget[];
  held: (perm?: string) => boolean;
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
  refresh?: () => void;
};

export type ActionView = { spec: ActionSpecBase; why: string; disabled: boolean };

// actionsFor lists the actions of one place. One that does not fit the targets is disabled
// in a toolbar and left out elsewhere. It is not a hook, so a table can call it per row.
export function actionsFor(reg: Registry, q: ActionQuery): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.actions) {
    if (spec.resource !== q.resource || !placesOf(spec).includes(q.place) || !q.held(spec.perm)) continue;
    const ctx = actionContext(q.resource, q.place, q.targets, { data: q.data, save: q.save, refresh: q.refresh });
    if (!askWhen(spec, ctx)) continue;
    const fits = fitsTargets(spec, q.targets);
    if (!fits && q.place !== "toolbar") continue;
    const own = askWhy(spec, ctx);
    const why = fits ? own : reasonFor(spec, q.targets);
    out.push({ spec, why, disabled: !fits || !!own });
  }
  return out;
}

export function useActions(q: Omit<ActionQuery, "held">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  return actionsFor(reg, { ...q, held });
}

export type BlockActionQuery = {
  type: string;
  block: ActionTarget;
  page?: ActionTarget;
  held: (perm?: string) => boolean;
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
};

export function blockContext(
  q: { block: ActionTarget; page?: ActionTarget; data?: Record<string, unknown>; save?: () => Promise<void> },
): ActionContext {
  return {
    ...extras,
    resource: "pages",
    place: "form",
    refresh: () => {},
    data: q.data,
    save: q.save,
    blocks: [q.block],
    ...(q.page ? { pages: [q.page] } : {}),
  };
}

export function blockActionsFor(reg: Registry, q: BlockActionQuery): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.blockActions) {
    if (!q.held(spec.perm)) continue;
    if (spec.types && !spec.types.includes(q.type)) continue;
    const ctx = blockContext(q);
    if (!askWhen(spec, ctx)) continue;
    const why = askWhy(spec, ctx);
    out.push({ spec, why, disabled: !!why });
  }
  return out;
}

export function useBlockActions(q: Omit<BlockActionQuery, "held">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  return blockActionsFor(reg, { ...q, held });
}

export function richTextContext(field: RichText): ActionContext {
  return { ...extras, resource: "pages", place: "form", refresh: () => {}, richText: field };
}

export function richTextActionsFor(
  reg: Registry,
  q: { field: RichText; held: (perm?: string) => boolean; data?: Record<string, unknown> },
): ActionView[] {
  const out: ActionView[] = [];
  for (const spec of reg.richTextActions) {
    if (!q.held(spec.perm)) continue;
    const ctx = richTextContext(q.field);
    if (!askWhen(spec, ctx)) continue;
    const why = askWhy(spec, ctx);
    out.push({ spec, why, disabled: !!why });
  }
  return out;
}

export function useRichTextActions(q: { field: RichText }): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  return richTextActionsFor(reg, { ...q, held });
}

// A when, why or confirm that throws counts as missing, so the action is still offered.
export function askWhen(spec: ActionSpecBase, ctx: ActionContext): boolean {
  return guard(`when of "${spec.key}"`, () => spec.when?.(ctx)) ?? true;
}

export function askWhy(spec: ActionSpecBase, ctx: ActionContext): string {
  return guard(`why of "${spec.key}"`, () => spec.why?.(ctx)) ?? "";
}

export function askConfirm(spec: ActionSpecBase, ctx: ActionContext): string {
  return guard(`confirm of "${spec.key}"`, () => spec.confirm?.(ctx)) ?? "";
}

// invokeAction runs an action and returns its results. A failure is shown as a toast.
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

function fitsTargets(spec: ActionSpec, targets: ActionTarget[]): boolean {
  if (targets.length === 0) return false;
  return targets.every((t) => (!spec.types || spec.types.includes(t.type ?? "")) && (!spec.applies || spec.applies(t)));
}

function reasonFor(spec: ActionSpec, targets: ActionTarget[]): string {
  if (spec.types?.length) {
    const names = spec.types.map(humanizeType).join(", ");
    const all = targets.every((t) => spec.types?.includes(t.type ?? ""));
    return all ? `${spec.label} is unavailable here.` : `Only ${names}.`;
  }
  return `${spec.label} is unavailable here.`;
}

// humanizeType turns "models.ArticlePage" into "Article Page".
function humanizeType(name: string): string {
  const bare = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : name;
  return bare.replace(/([a-z0-9])([A-Z])/g, "$1 $2");
}

// useHost gives a script an element to draw in. It draws once per spec, so that a re-render
// does not throw away what is typed there.
function useHost(what: string, spec: unknown, draw: (el: HTMLElement) => Cleanup) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const host = ref.current;
    if (!host) return;
    const el = host.appendChild(document.createElement("div"));
    const cleanup = guard(what, () => draw(el));
    return () => {
      if (typeof cleanup === "function") guard(what, cleanup);
      el.remove();
    };
  }, [spec]);
  return ref;
}

// Slot is a named place a script can add to. Memoize ctx: a new object clears the slot and
// renders it again.
export function Slot({ name, ctx }: { name: string; ctx?: Record<string, unknown> }) {
  const slots = useRegistry().slots.get(name) ?? [];
  return slots.map((slot, i) => <SlotPart key={i} name={name} slot={slot} ctx={ctx} />);
}

function SlotPart({ name, slot, ctx }: { name: string; slot: SlotSpec; ctx?: Record<string, unknown> }) {
  const spec = useMemo(() => ({ slot, ctx }), [slot, ctx]);
  return <div ref={useHost(`slot "${name}"`, spec, (el) => slot(el, { ...ctx, ...extras }))} />;
}

// ExtensionRoute renders a registered nav entry's page, or the not-found screen.
export function ExtensionRoute() {
  const { pathname } = useLocation();
  const reg = useRegistry();
  const held = useHasPerm();
  const item = reg.nav.find((n) => n.render && stripSlash(n.to) === stripSlash(pathname) && held(n.perm));
  if (!item) return <NotFoundPage />;
  return <ExtensionPage item={item} />;
}

function ExtensionPage({ item }: { item: NavSpec }) {
  const host = useHost(`page "${item.label}"`, item, (el) => item.render?.(el, extras));
  return (
    <div>
      <h1 className="mb-4 text-xl font-semibold">{item.label}</h1>
      <div ref={host} />
    </div>
  );
}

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
  const host = useHost(`card "${card.title}"`, card, (el) => card.render(el, extras));
  return (
    <section className="rounded-xl border border-default-200 p-4">
      <h2 className="mb-3 text-sm font-semibold">{card.title}</h2>
      <div ref={host} />
    </section>
  );
}

export function useBlockEditor(type: string): BlockEditorSpec | undefined {
  const reg = useRegistry();
  return reg.editors.get(type);
}

export function ExtensionBlockEditor({
  spec,
  value,
  onChange,
}: {
  spec: BlockEditorSpec;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const change = useLatest(onChange);
  const host = useHost("block editor", spec, (el) => spec.render(el, { value, onChange: (v) => change.current(v), extras }));
  return <div ref={host} className="mt-1" />;
}

export function useFieldEditor(kind: string): FieldEditorSpec | undefined {
  const reg = useRegistry();
  return reg.fieldEditors.get(kind);
}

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
  const change = useLatest(onChange);
  const host = useHost("field editor", spec, (el) => spec.render(el, { value, view, onChange: (v) => change.current(v), extras }));
  return <div ref={host} />;
}

function useLatest<T>(value: T) {
  const ref = useRef(value);
  ref.current = value;
  return ref;
}

export function useScreenWatch() {
  const { pathname } = useLocation();
  useEffect(() => {
    publish("screen", { path: pathname });
  }, [pathname]);
}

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

// ExtensionIcon marks what a script added.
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
