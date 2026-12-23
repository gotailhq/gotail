import { useCallback, useEffect, useRef, useState } from "react";
import { NavigationType, useBlocker, useLocation, useNavigationType, useSearchParams, type Blocker } from "react-router-dom";
import { ApiError } from "./api";
import { tabTitle } from "./brand";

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

let unsaved = 0;
export const hasUnsavedEdits = () => unsaved > 0;

// Guards unsaved edits: the browser's own prompt on reload or close, and blocked for a
// dialog on router navigation.
export function useUnsavedChanges(dirty: boolean): UnsavedGuard {
  const allowRef = useRef(false);
  const shouldBlock = useCallback(() => dirty && !allowRef.current, [dirty]);
  const blocker: Blocker = useBlocker(shouldBlock);

  useEffect(() => {
    if (!dirty) return;
    unsaved++;
    const handler = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", handler);
    return () => {
      unsaved--;
      window.removeEventListener("beforeunload", handler);
    };
  }, [dirty]);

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
  const text = JSON.stringify(value);
  const [known, setKnown] = useState({ text, changes: 0 });
  if (text !== known.text) setKnown({ text, changes: known.changes + 1 });
  return [known.changes, (sent) => setKnown((k) => ({ ...k, text: JSON.stringify(sent) }))];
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
  const latest = useRef(run);
  useEffect(() => {
    latest.current = run;
  });
  useEffect(() => {
    const timer = setInterval(() => {
      if (!document.hidden && Date.now() - lastInput < 5 * 60_000) latest.current();
    }, seconds * 1000);
    return () => clearInterval(timer);
  }, [seconds]);
}

export function useSaveShortcut(save: () => void | Promise<void>) {
  const ref = useRef(save);
  useEffect(() => {
    ref.current = save;
  });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "s") return;
      e.preventDefault();
      // A number field passes on what is typed when it loses the focus.
      const input = document.activeElement;
      if (input instanceof HTMLInputElement) {
        input.blur();
        input.focus();
      }
      setTimeout(() => void ref.current());
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
}
