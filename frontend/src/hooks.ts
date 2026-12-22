import { useCallback, useEffect, useRef, useState } from "react";
import { useBlocker, type Blocker } from "react-router-dom";
import { ApiError } from "./api";

// The search box and the page number of a list. q follows the box after a pause, and starts
// at page 1 again.
export function useListSearch() {
  const [query, setQuery] = useState("");
  const [at, setAt] = useState({ q: "", page: 1 });
  useEffect(() => {
    const t = setTimeout(() => setAt((a) => (a.q === query.trim() ? a : { q: query.trim(), page: 1 })), 300);
    return () => clearTimeout(t);
  }, [query]);
  const setPage = useCallback((page: number) => setAt((a) => ({ ...a, page })), []);
  return { query, setQuery, ...at, setPage };
}

// Sets the browser tab title: "Pages · goTail admin".
export function useDocumentTitle(title?: string) {
  useEffect(() => {
    if (!title) return;
    const previous = document.title;
    document.title = `${title} · goTail admin`;
    return () => {
      document.title = previous;
    };
  }, [title]);
}

export type Failure = {
  message: string;
  // Shows why an action failed: what the API said, or else the fallback.
  show: (err: unknown, fallback?: string) => void;
  clear: () => void;
  dismiss: () => void;
};

const reasonOf = (err: unknown, fallback: string) => (err instanceof ApiError ? err.message : fallback);

export function useFailure(loadError: Error | null, fallback: string): Failure {
  const [action, setAction] = useState("");
  const [dismissed, setDismissed] = useState<Error | null>(null);
  return {
    message: action || (loadError && loadError !== dismissed ? reasonOf(loadError, fallback) : ""),
    show: (err, text = "") => setAction(typeof err === "string" ? err : reasonOf(err, text)),
    clear: () => setAction(""),
    dismiss: () => {
      setAction("");
      setDismissed(loadError);
    },
  };
}

export type UnsavedGuard = {
  // True while a blocked navigation is waiting for the user's choice.
  blocked: boolean;
  proceed: () => void;
  reset: () => void;
  // Lets navigation through for a second, after a save or a delete.
  allow: () => void;
};

// Guards unsaved edits: the browser's own prompt on reload or close, and blocked for a
// dialog on router navigation.
export function useUnsavedChanges(dirty: boolean): UnsavedGuard {
  const allowRef = useRef(false);
  const shouldBlock = useCallback(() => dirty && !allowRef.current, [dirty]);
  const blocker: Blocker = useBlocker(shouldBlock);

  useEffect(() => {
    if (!dirty) return;
    const handler = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      // Legacy browsers need returnValue set to show the prompt.
      e.returnValue = "";
    };
    window.addEventListener("beforeunload", handler);
    return () => window.removeEventListener("beforeunload", handler);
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

// Runs save on Ctrl/Cmd+S. save does not need to be memoized.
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
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}
