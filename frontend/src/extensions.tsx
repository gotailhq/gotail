// The client half of the admin's extension points (Go: admin_assets.go). The bootstrap
// script there defines window.gotailAdmin and queues registrations; install applies them.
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
  render?: (el: HTMLElement, extras: Extras) => void;
};

export type CardSpec = {
  title: string;
  render: (el: HTMLElement, extras: Extras) => void;
};

export type BlockEditorSpec = {
  render: (el: HTMLElement, ctx: { value: unknown; onChange: (value: unknown) => void; extras: Extras }) => void;
};

// FieldEditorSpec replaces the editor of one field kind in every form.
export type FieldEditorSpec = {
  render: (el: HTMLElement, ctx: { value: unknown; onChange: (value: unknown) => void; view: unknown; extras: Extras }) => void;
};

export type SlotSpec = (el: HTMLElement, ctx: Record<string, unknown> & Extras) => void | (() => void);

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

export function publish(event: LifecycleEvent, ctx: Record<string, unknown>) {
  const handlers = registry.listeners.get(event);
  if (!handlers) return;
  for (const h of handlers) {
    try {
      h(ctx);
    } catch (err) {
      // A script's error must not stop the admin.
      console.error(`gotailAdmin.on("${event}") failed`, err);
    }
  }
}

// apply adds one registration. An action's kind names its screen, as in "action:pages".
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

// install applies the queued registrations and sets the helpers. It runs again when the
// account changes, because hasPerm depends on it.
export function install(helpers: { user: User | null; navigate: (to: string) => void }) {
  const g = (window as unknown as { gotailAdmin?: Record<string, unknown> }).gotailAdmin;
  if (!g) return; // no bootstrap: served without the Go shell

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
    g[`register${name}Action`] = (spec: ActionSpec) => apply(`action:${resource}`, spec);
  }
  g.registerSlot = (name: string, slot: SlotSpec) => apply("slot", { name, slot });
  g.on = (event: LifecycleEvent, fn: (ctx: Record<string, unknown>) => void) => apply("on", { event, fn });
  g.ready = (fn: (e: Extras) => void) => apply("ready", fn);

  // Replace the bootstrap's stubs, which throw.
  Object.assign(g, extras);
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

// useExtras returns the helpers, or null before install has run.
export function useExtras(): Extras | null {
  return extras;
}

// useHasPerm allows an entry that names no permission.
export function useHasPerm(): (perm?: string) => boolean {
  const { user } = useAuth();
  return (perm?: string) => !perm || hasPermission(user, perm);
}

export function useSlots(name: string): SlotSpec[] {
  const reg = useRegistry();
  return reg.slots.get(name) ?? [];
}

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

// actionsFor lists the actions of one place. One that does not fit the targets is disabled
// in a toolbar and left out elsewhere. It is not a hook, so a table can call it per row.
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

export function useActions(q: Omit<ActionQuery, "held" | "helpers">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return actionsFor(reg, { ...q, held, helpers });
}

export type BlockActionQuery = {
  type: string;
  block: ActionTarget;
  page?: ActionTarget;
  held: (perm?: string) => boolean;
  helpers: Extras;
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
};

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

export function useBlockActions(q: Omit<BlockActionQuery, "held" | "helpers">): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return blockActionsFor(reg, { ...q, held, helpers });
}

export function richTextContext(helpers: Extras, field: RichText): ActionContext {
  return { ...helpers, resource: "pages", place: "form", refresh: () => {}, richText: field };
}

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

export function useRichTextActions(q: { field: RichText }): ActionView[] {
  const reg = useRegistry();
  const held = useHasPerm();
  const helpers = useExtras();
  if (!helpers) return [];
  return richTextActionsFor(reg, { ...q, held, helpers });
}

// A when, why or confirm that throws must not break the screen, so the action is offered
// as if the function were missing.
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

export function askConfirm(spec: ActionSpecBase, ctx: ActionContext): string {
  try {
    return spec.confirm?.(ctx) ?? "";
  } catch (err) {
    console.error(`gotailAdmin: confirm of "${spec.key}" failed`, err);
    return "";
  }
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

// Slot is a named place a script can add to. Memoize ctx: a new object clears the slot and
// renders it again.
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
  const host = useExtrasHost(item.render);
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
  const host = useExtrasHost(card.render);
  return (
    <section className="rounded-xl border border-default-200 p-4">
      <h2 className="mb-3 text-sm font-semibold">{card.title}</h2>
      <div ref={host} />
    </section>
  );
}

function useExtrasHost(render?: (el: HTMLElement, extras: Extras) => void) {
  const ref = useRef<HTMLDivElement>(null);
  const helpers = useExtras();
  useEffect(() => {
    if (!ref.current || !render || !helpers) return;
    render(ref.current, helpers);
  }, [render, helpers]);
  return ref;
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
  const mount = useScriptHost(spec.render, value, onChange);
  return <div ref={mount} className="mt-1" />;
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

// useScriptHost calls render once and then only swaps onChange, so that a re-render does
// not throw away the script's editor and what is typed in it.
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

export function useScreenWatch() {
  const { pathname } = useLocation();
  useEffect(() => {
    publish("screen", { path: pathname });
  }, [pathname]);
}

export function useSignInWatch() {
  const { user } = useAuth();
  useEffect(() => {
    if (user) publish("signIn", { user });
  }, [user]);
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
