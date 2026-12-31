// The actions of scripts: what one is, where and when it is offered, and what it is given.

import { createContext, useContext, useEffect, useReducer } from "react";
import { useCan } from "./auth";
import { extras, type Extras, guard, useRegistry } from "./extensions";
import type { FormState } from "./formstate";
import { useLatest } from "./hooks";

// ActionTarget is one row, or the object a form is editing, as an action sees it.
export type ActionTarget = {
  id: number | string;
  label: string;
  // type is the resource's subtype, such as a page's content type. It may be missing.
  type?: string;
  [key: string]: unknown;
};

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

export type RegisteredAction = ActionSpec & { resource: ActionResource };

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

export type ActionQuery = {
  resource: ActionResource;
  place: ActionPlace;
  targets: ActionTarget[];
  data?: Record<string, unknown>;
  save?: () => Promise<void>;
  refresh?: () => void;
};

export const actionContext = ({ targets, refresh = () => {}, ...query }: ActionQuery): ActionContext => ({ ...extras, ...query, refresh, [query.resource]: targets });

// FormScope is the form on screen, as its actions see it. read gives what is in it now.
export type FormScope = {
  resource: ActionResource;
  read: () => { targets: ActionTarget[]; data?: Record<string, unknown> };
  form?: Pick<FormState, "observe" | "expect" | "discards">;
  save?: () => Promise<void>;
};

export const FormScopeContext = createContext<FormScope>({ resource: "pages", read: () => ({ targets: [] }) });

export function scopeContext({ resource, read, save }: FormScope, extra: Partial<ActionContext> = {}): ActionContext {
  const { targets, data } = read();
  return { ...actionContext({ resource, place: "form", targets, data, save }), ...extra };
}

export type ActionView = { spec: ActionSpecBase; why: string; disabled: boolean };

export function useActions(query: ActionQuery): ActionView[] {
  const { resource, place, targets } = query;
  const reg = useRegistry();
  const held = useCan();
  const ctx = actionContext(query);
  return reg.actions
    .filter((spec) => spec.resource === resource && placesOf(spec).includes(place))
    .flatMap((spec) => viewOf(spec, ctx, held, targets, place === "toolbar"));
}

// useHasActions reports whether scripts have anything here for the account, whatever is selected.
export function useHasActions(resource: ActionResource, place: ActionPlace): boolean {
  const held = useCan();
  return useRegistry().actions.some((spec) => spec.resource === resource && placesOf(spec).includes(place) && held(spec.perm));
}

type Watch = (listener: () => void) => () => void;

const answersOf = (views: ActionView[]) => JSON.stringify(views.map(({ spec, why }) => [spec.key, why]));

// useScopedActions asks the actions again whenever the form changes, or what else is watched. It draws its component again
// only when one of them answers something else: there may be a hundred blocks with buttons.
function useScopedActions(scope: FormScope, specs: ActionSpecBase[], extra: () => Partial<ActionContext>, targetsOf: (ctx: ActionContext) => ActionTarget[] | undefined, other?: Watch): ActionView[] {
  const held = useCan();
  const isUsed = specs.length > 0;
  const observe = scope.form?.observe;
  const [, draw] = useReducer((n: number) => n + 1, 0);
  const ask = () => {
    if (!isUsed) return [];
    const ctx = scopeContext(scope, extra());
    return specs.flatMap((spec) => viewOf(spec, ctx, held, targetsOf(ctx)));
  };
  const views = ask();
  // Not useSyncExternalStore: a why that says the time answers something else whenever it is asked, and React gives up.
  const look = useLatest(() => answersOf(ask()) !== answersOf(views) && draw());
  useEffect(() => {
    if (!isUsed) return;
    const stops = [observe, other].map((watch) => watch?.(() => look.current()));
    return () => stops.forEach((stop) => stop?.());
  }, [isUsed, observe, other]);
  return views;
}

export function useFormActions(scope: FormScope): ActionView[] {
  const specs = useRegistry().actions.filter((spec) => spec.resource === scope.resource && placesOf(spec).includes("form"));
  return useScopedActions(scope, specs, () => ({}), (ctx) => ctx[scope.resource]);
}

export const useBlockActions = (read: () => ActionTarget) =>
  useScopedActions(useContext(FormScopeContext), useRegistry().blockActions, () => ({ blocks: [read()] }), (ctx) => ctx.blocks);

// A when or why may depend on the selected text, or on where the caret is.
export const useRichTextActions = (build: () => RichText) =>
  useScopedActions(useContext(FormScopeContext), useRegistry().richTextActions, () => ({ richText: build() }), () => undefined, onSelection);

// The editor hears of a new selection as well, and has to know it first.
function onSelection(listener: () => void) {
  let frame = 0;
  const later = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(listener);
  };
  document.addEventListener("selectionchange", later);
  return () => {
    cancelAnimationFrame(frame);
    document.removeEventListener("selectionchange", later);
  };
}

// viewOf says how an action is offered. One that does not fit the targets is left out, or
// disabled with the reason when unfit is set.
function viewOf(spec: ActionSpecBase, ctx: ActionContext, held: (perm?: string) => boolean, targets?: ActionTarget[], unfit = false): ActionView[] {
  if (!held(spec.perm)) return [];
  const fits = !targets || fitsTargets(spec, targets);
  if ((!fits && !unfit) || !askWhen(spec, ctx)) return [];
  const why = fits ? askWhy(spec, ctx) : reasonFor(spec, targets);
  return [{ spec, why, disabled: !!why }];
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
