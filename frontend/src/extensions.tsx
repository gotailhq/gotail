// The client half of the admin's extension points (Go: admin_assets.go).
//
// The shell loads a bootstrap script that defines window.gotailAdmin and a queue;
// scripts the app or a library registered push into that queue. This module
// drains it, keeps what was registered, and installs the helpers the SPA is able
// to provide. Registration therefore works whether a script runs before or after
// the bundle, and a script that registers after mount is picked up too.
import * as React from "react";
import { useEffect, useRef, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { Link, useLocation } from "react-router-dom";
import { toast } from "@heroui/react";

import { api } from "./api";
import { hasPermission, useAuth, type User } from "./auth";
import { NotFoundPage } from "./pages/not-found";

// Extras is what a script gets when it runs: the same client, permissions and
// navigation the admin's own screens use. Nothing here authorizes anything — the
// API decides — these only keep an extension consistent with the UI around it.
export type Extras = {
  api: typeof api;
  hasPerm: (perm: string) => boolean;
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

type Registry = {
  nav: NavSpec[];
  cards: CardSpec[];
  editors: Map<string, BlockEditorSpec>;
  ready: ((extras: Extras) => void)[];
};

const empty: Registry = { nav: [], cards: [], editors: new Map(), ready: [] };
let registry: Registry = empty;
let extras: Extras | null = null;
const listeners = new Set<() => void>();

function emit() {
  registry = { ...registry };
  for (const l of listeners) l();
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => listeners.delete(l);
}

function snapshot() {
  return registry;
}

// apply adds one registration. An entry without a page is still a page entry if
// something already renders that path.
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

// install drains the queue and takes the registration functions over, so a script
// that registers after the admin has mounted is applied at once. It is called
// again when the signed-in account changes, because hasPerm depends on it.
export function install(helpers: { user: User | null; navigate: (to: string) => void }) {
  const g = (window as unknown as { gotailAdmin?: Record<string, unknown> }).gotailAdmin;
  if (!g) return; // no shell bootstrap: the SPA is being served standalone (dev)

  extras = {
    api,
    hasPerm: (perm: string) => hasPermission(helpers.user, perm),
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
  const ref = useRef<HTMLDivElement>(null);
  const helpers = useExtras();
  // The value as it was when the editor mounted, and the latest onChange: the
  // editing surface belongs to the script from here, so neither re-rendering nor
  // a new callback may tear it down and start over.
  const initial = useRef(value);
  const change = useRef(onChange);
  change.current = onChange;
  useEffect(() => {
    if (!ref.current || !helpers) return;
    spec.render(ref.current, {
      value: initial.current,
      onChange: (v) => change.current(v),
      extras: helpers,
    });
  }, [spec, helpers]);
  return <div ref={ref} className="mt-1" />;
}

// ExtensionNavLink is a registered sidebar entry.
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
