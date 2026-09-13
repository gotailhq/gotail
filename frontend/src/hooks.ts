// Small shared hooks: document titles, the unsaved-changes guard, and caches.

import { useCallback, useEffect, useRef } from "react";
import { useBlocker, type Blocker } from "react-router-dom";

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
  // Lets the next navigation through without prompting (after an explicit
  // action such as deleting the record being edited).
  allow: () => void;
};

// Guards in-progress edits: native prompt on reload/close, an in-app dialog on
// router navigation (render one when `blocked` is true).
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

// Ctrl/Cmd+S runs the screen's save action, like every other editor. The
// listener is registered once and reads the latest callback through a ref, so
// screens do not have to memoize their save function.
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
