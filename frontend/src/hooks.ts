import { useCallback, useEffect, useRef, useState } from "react";
import { useBlocker, type Blocker } from "react-router-dom";

// The value, once it has not changed for ms.
export function useDebouncedValue<T>(value: T, ms = 300): T {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return settled;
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
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        void ref.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
}
