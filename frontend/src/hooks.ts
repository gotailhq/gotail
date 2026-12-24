import { useCallback, useEffect, useRef, useState } from "react";
import { NavigationType, useBlocker, useLocation, useNavigationType, useSearchParams, type Blocker } from "react-router-dom";
import { ApiError } from "./api";
import { textOf } from "./blocks/streamfield";
import { tabTitle } from "./brand";

export function useLatest<T>(value: T) {
  const ref = useRef(value);
  ref.current = value;
  return ref;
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

let lastList = "";
const isBelow = (pathname: string, list: string) => pathname.startsWith(`${list.split("?")[0]}/`);

// useLastList forgets the list that was left when another part of the admin is opened.
export function useLastList() {
  const { pathname } = useLocation();
  useEffect(() => {
    if (pathname !== lastList.split("?")[0] && !isBelow(pathname, lastList)) lastList = "";
  }, [pathname]);
}

// backTo is the address of a list as it was left. A search is of every section.
export function backTo(list: string): string {
  const [left, wanted] = [lastList, list].map((address) => new URL(address, "http://admin"));
  const isSame = left.pathname === wanted.pathname && (left.searchParams.has("q") || left.searchParams.get("section") === wanted.searchParams.get("section"));
  return lastList && isSame ? lastList : list;
}

// The search box and the page number of a list, which its address keeps. q follows the box
// after a pause, and starts at page 1 again.
export function useListSearch() {
  const { pathname, search, key } = useLocation();
  const how = useNavigationType();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const page = Math.max(1, Math.trunc(Number(params.get("page"))) || 1);
  const [query, setQuery] = useState(q);
  const go = (q: string, page: number) =>
    setParams(
      (now) => {
        const next = new URLSearchParams(now);
        next.delete("q");
        next.delete("page");
        if (q) next.set("q", q);
        if (page > 1) next.set("page", String(page));
        return next;
      },
      { replace: true }
    );
  useEffect(() => {
    if (!lastList || !isBelow(pathname, lastList)) lastList = pathname + search; // the history of a page is no list to go back to
    if (how !== NavigationType.Replace) setQuery(q); // from a link, or the browser's Back
  }, [key]);
  useEffect(() => {
    if (query.trim() === q) return;
    const t = setTimeout(() => go(query.trim(), 1), 300);
    return () => clearTimeout(t);
  }, [query]);
  return { query, setQuery, q, page, setPage: (page: number) => go(q, page) };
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
  // Shows why an action failed, what the API said or else the fallback, and focuses the refused field.
  show: (err: unknown, fallback?: string) => void;
  clear: () => void;
  dismiss: () => void;
};

const reasonOf = (err: unknown, fallback: string) => (err instanceof ApiError ? err.message : fallback);

export function useFailure(loadError: Error | null, fallback: string): Failure {
  const [action, setAction] = useState({ text: "", field: "" });
  const [dismissed, setDismissed] = useState<Error | null>(null);
  useEffect(() => {
    if (action.field) document.getElementsByName(action.field)[0]?.focus();
  }, [action]);
  const clear = () => setAction({ text: "", field: "" });
  return {
    message: action.text || (loadError && loadError !== dismissed ? reasonOf(loadError, fallback) : ""),
    isLoad: !action.text,
    show: (err, text = "") => {
      if (err instanceof ApiError && err.status === 401) return; // SignInAgain asks
      setAction({ text: typeof err === "string" ? err : reasonOf(err, text), field: err instanceof ApiError ? (err.fields[0] ?? "") : "" });
    },
    clear,
    dismiss: () => {
      clear();
      setDismissed(loadError);
    },
  };
}

export type UnsavedGuard = {
  blocked: boolean;
  proceed: () => void;
  reset: () => void;
  // Lets navigation through for a second, after a save or a delete.
  allow: () => void;
};

// A number field passes on what is typed only when it loses the focus.
function passOn() {
  const input = document.activeElement;
  if (!(input instanceof HTMLInputElement)) return;
  input.blur();
  input.focus();
}

const forms = new Set<() => boolean>();
export function hasUnsavedEdits() {
  passOn();
  return [...forms].some((hasEdits) => hasEdits());
}
window.addEventListener("beforeunload", (e) => hasUnsavedEdits() && e.preventDefault());

// Guards unsaved edits with the browser's own prompt on reload or close, and with a dialog on navigation.
export function useUnsavedChanges(hasEdits: () => boolean): UnsavedGuard {
  const allowRef = useRef(false);
  const ask = useLatest(hasEdits);
  const blocker: Blocker = useBlocker(useCallback(() => !allowRef.current && hasUnsavedEdits(), []));

  useEffect(() => {
    const hasEdits = () => ask.current();
    forms.add(hasEdits);
    return () => void forms.delete(hasEdits);
  }, []);

  const allow = useCallback(() => {
    allowRef.current = true;
    window.setTimeout(() => {
      allowRef.current = false;
    }, 1000);
  }, []);

  return {
    blocked: blocker.state === "blocked",
    proceed: () => {
      if (blocker.state === "blocked") blocker.proceed?.();
    },
    reset: () => {
      if (blocker.state === "blocked") blocker.reset?.();
    },
    allow,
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

let lastInput = Date.now();
for (const kind of ["pointerdown", "pointermove", "keydown"]) window.addEventListener(kind, () => (lastInput = Date.now()), true);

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

// useSaveShortcut runs save on Ctrl+S. During a save it waits for the end of that one, and
// then saves what was typed meanwhile.
export function useSaveShortcut(save: () => void | Promise<void>, busy: boolean, hasEdits: () => boolean) {
  const latest = useLatest({ save, busy, hasEdits });
  const again = useRef(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "s") return;
      e.preventDefault();
      if (e.repeat) return; // the keys are held down
      passOn();
      setTimeout(() => {
        again.current = latest.current.busy;
        if (!again.current) void latest.current.save();
      });
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  useEffect(() => {
    if (busy || !again.current) return;
    again.current = false;
    if (latest.current.hasEdits()) void latest.current.save();
  }, [busy]);
}
