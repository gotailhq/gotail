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

// PageRef is as much of a page as an extension's action gets: enough to decide
// what it applies to and to name it in a sentence.
export type PageRef = { id: number; type: string; title: string; live: boolean };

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

export type PageActionPlace = "toolbar" | "row" | "editor";

// PageActionSpec is one action on the pages list or the page editor. pages is
// always an array — the selection, the one row, or the page being edited — so one
// action can be offered in several places without special-casing.
export type PageActionSpec = {
  key: string;
  label: string;
  place: PageActionPlace | PageActionPlace[];
  perm?: string;
  // types and applies decide which pages it is offered for. A list of content
  // type names ("models.ArticlePage") covers the common case; applies adds
  // anything else the row knows.
  types?: string[];
  applies?: (page: PageRef) => boolean;
  why?: (pages: PageRef[]) => string;
  confirm?: (pages: PageRef[]) => string;
  run: (ctx: PageActionContext) => void | { results?: unknown[] } | Promise<void | { results?: unknown[] }>;
};

export type PageActionContext = Extras & {
  place: PageActionPlace;
  pages: PageRef[];
  // refresh reloads the list the action ran from. Empty in the editor, whose
  // form owns its own state.
  refresh: () => void;
  // data and save exist in the editor: the form's current values (unsaved edits
  // included) and the save the framework's own Publish uses.
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
};

export type Registry = {
  nav: NavSpec[];
  cards: CardSpec[];
  editors: Map<string, BlockEditorSpec>;
  fieldEditors: Map<string, FieldEditorSpec>;
  pageActions: PageActionSpec[];
  slots: Map<string, SlotSpec[]>;
  listeners: Map<string, ((ctx: Record<string, unknown>) => void)[]>;
  ready: ((extras: Extras) => void)[];
};

const empty: Registry = {
  nav: [],
  cards: [],
  editors: new Map(),
  fieldEditors: new Map(),
  pageActions: [],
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

// apply adds one registration.
function apply(kind: string, spec: unknown) {
  switch (kind) {
    case "nav":
      if (isNav(spec)) registry.nav.push(spec);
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
    case "pageAction":
      if (isPageAction(spec)) registry.pageActions.push(spec);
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
function isPageAction(spec: unknown): spec is PageActionSpec {
  const s = spec as PageActionSpec;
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
  g.registerPageAction = (spec: PageActionSpec) => apply("pageAction", spec);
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

// pageActionsFor is one place's actions, with the reason each is unavailable. The
// toolbar keeps an action that does not fit the selection — disabled, saying why,
// the way Move already behaves — while a row or the editor hides it, since there
// a disabled button on every page is noise.
//
// It is a plain function as well as a hook's body because a table asks it once per
// row, and a hook cannot be called in a loop.
export function pageActionsFor(
  reg: Registry,
  place: PageActionPlace,
  pages: PageRef[],
  held: (perm?: string) => boolean
): { spec: PageActionSpec; why: string; disabled: boolean }[] {
  const out: { spec: PageActionSpec; why: string; disabled: boolean }[] = [];
  for (const spec of reg.pageActions) {
    if (!placesOf(spec).includes(place) || !held(spec.perm)) continue;
    const fits = fitsPages(spec, pages);
    if (!fits && place !== "toolbar") continue;
    const own = spec.why?.(pages) ?? "";
    const why = fits ? own : reasonFor(spec, pages);
    out.push({ spec, why, disabled: !fits || !!own });
  }
  return out;
}

// usePageActions is the same for one screen's selection.
export function usePageActions(
  place: PageActionPlace,
  pages: PageRef[]
): { spec: PageActionSpec; why: string; disabled: boolean }[] {
  const reg = useRegistry();
  const held = useHasPerm();
  return pageActionsFor(reg, place, pages, held);
}

// invokePageAction runs one action and reports what it returned. A script's
// failure is told to the user rather than left in the console: the button did
// nothing, and silence would read as a bug in the admin.
export async function invokePageAction(spec: PageActionSpec, ctx: PageActionContext): Promise<unknown[] | undefined> {
  try {
    const out = await spec.run(ctx);
    return (out as { results?: unknown[] } | undefined)?.results;
  } catch (err) {
    ctx.toast("err", err instanceof Error ? err.message : `${spec.label} failed`);
    return undefined;
  }
}

function placesOf(spec: PageActionSpec): PageActionPlace[] {
  return Array.isArray(spec.place) ? spec.place : [spec.place];
}

// fitsPages reports whether an action is offered for these pages.
function fitsPages(spec: PageActionSpec, pages: PageRef[]): boolean {
  if (pages.length === 0) return false;
  return pages.every((p) => (!spec.types || spec.types.includes(p.type)) && (!spec.applies || spec.applies(p)));
}

// reasonFor is what a disabled toolbar button says: which page types it wanted.
function reasonFor(spec: PageActionSpec, pages: PageRef[]): string {
  if (spec.types?.length) {
    const names = spec.types.map(humanizeType).join(", ");
    const all = pages.every((p) => spec.types?.includes(p.type));
    return all ? `${spec.label} is unavailable for the selected pages.` : `Only ${names} pages.`;
  }
  return `${spec.label} is unavailable for the selected pages.`;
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
