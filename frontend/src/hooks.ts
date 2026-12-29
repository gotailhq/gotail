// Small hooks that any screen may use.

import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { ApiError } from "./api";
import { textOf } from "./blocks/streamfield";
import { tabTitle } from "./brand";

export function useLatest<T>(value: T) {
  const ref = useRef(value);
  ref.current = value;
  return ref;
}

// useSettled follows a value once it has stayed the same for a second.
export function useSettled<T>(value: T): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), 1000);
    return () => clearTimeout(timer);
  }, [value]);
  return settled;
}

// useLate is true once isOn has lasted that long, in milliseconds.
export function useLate(isOn: boolean, after: number) {
  const [isLate, setLate] = useState(false);
  useEffect(() => {
    if (!isOn) return setLate(false);
    const timer = setTimeout(() => setLate(true), after);
    return () => clearTimeout(timer);
  }, [isOn]);
  return isLate;
}

// useMedia says whether the window fits a media query, also after somebody has turned a phone.
export function useMedia(query: string): boolean {
  const watch = (changed: () => void) => {
    const media = matchMedia(query);
    media.addEventListener("change", changed);
    return () => media.removeEventListener("change", changed);
  };
  return useSyncExternalStore(watch, () => matchMedia(query).matches);
}

// afterPaint runs next once the browser has drawn what is changing now.
export function afterPaint(next: () => void) {
  let isDone = false;
  const run = () => {
    if (!isDone) next();
    isDone = true;
  };
  requestAnimationFrame(() => setTimeout(run));
  setTimeout(run, 100); // a tab in the background draws nothing
}

export function useDocumentTitle(title?: string) {
  useEffect(() => {
    if (!title) return;
    const previous = document.title;
    document.title = `${title} · ${tabTitle}`;
    return () => {
      document.title = previous;
    };
  }, [title]);
}

export type Failure = {
  message: string;
  isLoad: boolean; // loading failed, and not an action
  // Shows why an action failed, what the API said or else the fallback, and focuses the refused field, unless somebody types on.
  show: (err: unknown, fallback?: string) => void;
  of: (field: string) => string; // why this one was refused, if it was
  clear: () => void;
  dismiss: () => void;
};

// enter puts the keyboard into a field, or the first of a form: where one types, or else on the button that opens something. The
// buttons of a text editor come before its text, and those that fold and move a block before what is in it.
export function enter(field?: Element | null) {
  const typed = "input:not([type=hidden]), textarea, [role=textbox], [role=spinbutton]"; // a text on a long page has no editor yet
  const button = "button:not([tabindex='-1'])";
  for (const what of [typed, `.ring-room ${button}`, button]) {
    const found = [...(field?.querySelectorAll<HTMLElement>(what) ?? [])].find(isReachable);
    if (found) return found.focus();
  }
}

const isReachable = (el: Element) => !el.closest("[inert]"); // and not in a block that is folded

export const reasonOf = (err: unknown, fallback: string) => (err instanceof ApiError ? err.message : fallback);

// Stopped is an error that nobody needs to hear of: somebody has called the thing off, or the screen shows why.
export class Stopped extends Error {}

export function useFailure(loadError: Error | null, fallback: string): Failure {
  const [action, setAction] = useState({ text: "", fields: [] as string[], asked: 0 });
  const [dismissed, setDismissed] = useState<Error | null>(null);
  useEffect(() => {
    // A dialog with a form of its own comes after the others, and a block after the one around it. Who has gone on writing since the
    // request would write the rest of the sentence into another field.
    if (action.fields.length > 0 && lastTyped <= action.asked) enter([...document.querySelectorAll(`[data-field="${CSS.escape(action.fields[0])}"]`)].filter(isReachable).at(-1));
  }, [action]);
  const clear = () => setAction({ text: "", fields: [], asked: 0 });
  return {
    message: action.text || (loadError && loadError !== dismissed ? reasonOf(loadError, fallback) : ""),
    isLoad: !action.text,
    show: (err, text = "") => {
      if (err instanceof Stopped || (err instanceof ApiError && err.status === 401)) return; // for that one, SignInAgain asks
      setAction({ text: reasonOf(err, text), ...(err instanceof ApiError ? { fields: err.fields, asked: err.asked } : { fields: [], asked: 0 }) });
    },
    of: (field) => (!action.fields.includes(field) ? "" : action.fields.length > 1 ? "This is required." : action.text),
    clear,
    dismiss: () => {
      clear();
      setDismissed(loadError);
    },
  };
}

// useOutside counts how often value has become something that the editor itself has not sent.
export function useOutside(value: unknown): [number, (sent: unknown) => void] {
  const text = textOf(value);
  const known = useRef({ text, changes: 0 }).current;
  if (text !== known.text) Object.assign(known, { text, changes: known.changes + 1 });
  return [known.changes, (sent) => void (known.text = textOf(sent))];
}

// useIsOpen tells, also after an await, whether the screen is still there.
export function useIsOpen() {
  const isOpen = useRef(false);
  useEffect(() => {
    isOpen.current = true;
    return () => void (isOpen.current = false);
  }, []);
  return isOpen;
}

let lastTyped = 0;
window.addEventListener("input", () => void (lastTyped = Date.now()), true);

let lastInput = Date.now();

// somebodyIsHere counts as a touch of the screen, for what people wait for without one.
export const somebodyIsHere = () => void (lastInput = Date.now());

// usePoll repeats run while somebody is at the screen: an open tab alone must not keep the session.
export function usePoll(run: () => unknown, seconds: number) {
  const latest = useLatest(run);
  useEffect(() => {
    const timer = setInterval(() => {
      if (!document.hidden && Date.now() - lastInput < 5 * 60_000) latest.current();
    }, seconds * 1000);
    return () => clearInterval(timer);
  }, [seconds]);
}

const looks = new Set<() => void>();
let clock: ReturnType<typeof setInterval> | undefined;

function watchClock(look: () => void) {
  looks.add(look);
  clock ??= setInterval(() => looks.forEach((look) => look()), 1000);
  return () => {
    looks.delete(look);
    if (looks.size > 0) return;
    clearInterval(clock);
    clock = undefined;
  };
}

// useClock returns what read makes of the time, and draws its component again only when that has changed. One clock
// looks for all of them. It looks every second, so that nothing is late at the time itself or after the computer has slept.
export const useClock = <T extends string | boolean>(read: () => T): T => useSyncExternalStore(watchClock, read);

for (const kind of ["pointerdown", "pointermove", "keydown"]) window.addEventListener(kind, somebodyIsHere, true);
