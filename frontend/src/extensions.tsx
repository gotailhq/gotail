// The client half of the admin's extension points (Go: admin_assets.go). The bootstrap
// script there defines window.gotailAdmin and queues the calls that install then repeats.
import * as React from "react";
import { createContext, useContext, useEffect, useMemo, useRef, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { Link, useLocation } from "react-router-dom";
import { Card, toast } from "@heroui/react";

import { api } from "./api";
import { hasPermission, useAuth, useCan, type User } from "./auth";
import type { FormState } from "./formstate";
import { useLatest, useOutside } from "./hooks";
import { NotFoundPage } from "./pages/not-found";
import type { FieldView } from "./types";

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
  // render fills the page the entry opens. Without it the entry links to an existing screen.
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
  // allows tells whether the field offers a feature, such as "h2" or "bold" (Go: richtext.Without).
  allows: (feature: string) => boolean;
  // actions holds the buttons of registerRichTextAction. Put it into the toolbar.
  actions: HTMLElement;
  // The admin's own dialogs, which answer null when nothing was chosen. now is the present
  // address. "page:7", "document:3" and "image:5" stay right when that gets another address.
  chooseLink: (now?: string) => Promise<{ href: string; title: string } | null>;
  chooseImage: (now?: string) => Promise<{ src: string; title: string } | null>;
  // lookUp tells what such an address refers to, or null when that is gone.
  lookUp: (address: string) => Promise<{ title: string; url: string; alt?: string } | null>;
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

export type SlotSpec = (el: HTMLElement, ctx: Record<string, unknown> & Extras) => Cleanup;

// LifecycleEvent: a screen was opened, a page draft was saved, or the signed-in account became known.
export type LifecycleEvent = "screen" | "save" | "signIn";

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

// ActionSpec is an action on the screen that its function names, such as registerPageAction.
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
  // confirm returns a question to ask before running, or "".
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

export type BlockActionSpec = ActionSpecBase;

export type RichTextActionSpec = Omit<ActionSpecBase, "types" | "applies">;

export type RichText = {
  // name is the form field's name, or "html" inside a block.
  name: string;
  // html is the field's value as it stands, unsaved edits included.
  html: string;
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
    // data and save are set in a form, also for its blocks and rich text: the current
    // values, unsaved edits included, and the form's own save.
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

function snapshot() {
  return registry;
}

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
  return () => queueMicrotask(() => root.unmount()); // React may still be drawing
}

export function useRegistry(): Registry {
  return useSyncExternalStore(subscribe, snapshot);
}

export type ActionQuery = {
  resource: ActionResource;
  place: ActionPlace;
  targets: ActionTarget[];
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
  refresh?: () => void;
};

export type ActionView = { spec: ActionSpecBase; why: string; disabled: boolean };

// viewOf says how an action is offered. One that does not fit the targets is left out, or
// disabled with the reason when unfit is set.
function viewOf(spec: ActionSpecBase, ctx: ActionContext, held: (perm?: string) => boolean, targets?: ActionTarget[], unfit = false): ActionView[] {
  if (!held(spec.perm)) return [];
  const fits = !targets || fitsTargets(spec, targets);
  if ((!fits && !unfit) || !askWhen(spec, ctx)) return [];
  const why = fits ? askWhy(spec, ctx) : reasonFor(spec, targets);
  return [{ spec, why, disabled: !!why }];
}

export function useActions({ resource, place, targets, ...opts }: ActionQuery): ActionView[] {
  const reg = useRegistry();
  const held = useCan();
  const ctx = actionContext(resource, place, targets, opts);
  return reg.actions
    .filter((spec) => spec.resource === resource && placesOf(spec).includes(place))
    .flatMap((spec) => viewOf(spec, ctx, held, targets, place === "toolbar"));
}

// FormScope is the form on screen, as its actions see it. read gives what is in it now.
export type FormScope = {
  resource: ActionResource;
  read: () => { targets: ActionTarget[]; data?: Record<string, unknown> };
  form?: Pick<FormState, "observe" | "values">;
  save?: () => Promise<void>;
};

export const FormScopeContext = createContext<FormScope>({ resource: "pages", read: () => ({ targets: [] }) });

export function scopeContext({ resource, read, save }: FormScope, extra: Partial<ActionContext> = {}): ActionContext {
  const { targets, data } = read();
  return { ...actionContext(resource, "form", targets, { data, save }), ...extra };
}

const still = () => () => {};

// useScopedActions asks the actions again whenever the form changes. Without any it does nothing.
function useScopedActions(scope: FormScope, specs: ActionSpecBase[], extra: Partial<ActionContext>, targetsOf: (ctx: ActionContext) => ActionTarget[] | undefined): ActionView[] {
  const held = useCan();
  const isUsed = specs.length > 0;
  useSyncExternalStore((isUsed && scope.form?.observe) || still, () => isUsed && scope.form?.values);
  if (!isUsed) return [];
  const ctx = scopeContext(scope, extra);
  return specs.flatMap((spec) => viewOf(spec, ctx, held, targetsOf(ctx)));
}

export function useFormActions(scope: FormScope): ActionView[] {
  const specs = useRegistry().actions.filter((spec) => spec.resource === scope.resource && placesOf(spec).includes("form"));
  return useScopedActions(scope, specs, {}, (ctx) => ctx[scope.resource]);
}

export const useBlockActions = (block: ActionTarget) =>
  useScopedActions(useContext(FormScopeContext), useRegistry().blockActions, { blocks: [block] }, () => [block]);

export const useRichTextActions = (richText: RichText) =>
  useScopedActions(useContext(FormScopeContext), useRegistry().richTextActions, { richText }, () => undefined);

// A when or why that throws counts as missing, so the action is still offered.
function askWhen(spec: ActionSpecBase, ctx: ActionContext): boolean {
  return guard(`when of "${spec.key}"`, () => spec.when?.(ctx)) ?? true;
}

function askWhy(spec: ActionSpecBase, ctx: ActionContext): string {
  return guard(`why of "${spec.key}"`, () => spec.why?.(ctx)) ?? "";
}

export function askConfirm(spec: ActionSpecBase, ctx: ActionContext): string {
  if (!spec.confirm) return "";
  return guard(`confirm of "${spec.key}"`, () => spec.confirm?.(ctx) || "") ?? `Run “${spec.label}”?`;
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

function fitsTargets(spec: ActionSpecBase, targets: ActionTarget[]): boolean {
  if (targets.length === 0) return false;
  const applies = (t: ActionTarget) => !spec.applies || !!guard(`applies of "${spec.key}"`, () => spec.applies?.(t));
  return targets.every((t) => (!spec.types || spec.types.includes(t.type ?? "")) && applies(t));
}

function reasonFor(spec: ActionSpecBase, targets: ActionTarget[]): string {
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

// useHost gives a script an element to draw in, once per spec and turn: a re-render keeps what is typed there.
function useHost(what: string, spec: unknown, draw: (el: HTMLElement) => Cleanup, turn = 0) {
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
  }, [spec, turn]);
  return ref;
}

// useEditorHost draws a script's editor, and draws it again when value has changed elsewhere.
function useEditorHost(what: string, spec: BlockEditorSpec | FieldEditorSpec, value: unknown, onChange: (v: unknown) => void, view?: FieldView) {
  const [changes, sent] = useOutside(value);
  const send = useLatest((v: unknown) => {
    const next = view?.kind === "checkbox" ? (v ? "1" : "") : view ? (v ?? "") : v; // as the form keeps it
    sent(next);
    onChange(next);
  });
  return useHost(what, spec, (el) => spec.render(el, { value, view, onChange: (v) => send.current(v), extras }), changes);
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
  const held = useCan();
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
    <Card>
      <Card.Header>
        <Card.Title>{card.title}</Card.Title>
      </Card.Header>
      <Card.Content>
        <div ref={host} />
      </Card.Content>
    </Card>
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
  return <div ref={useEditorHost("block editor", spec, value, onChange)} className="mt-1" />;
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
  view: FieldView;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  return <div ref={useEditorHost("field editor", spec, value, onChange, view)} />;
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
