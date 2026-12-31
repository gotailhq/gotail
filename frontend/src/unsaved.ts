// Edits that are not saved: the question before they are lost, and Ctrl+S.

import { useCallback, useEffect, useRef } from "react";
import { useBlocker, useLocation, type BlockerFunction } from "react-router-dom";
import { useCan } from "./auth";
import { useLatest } from "./hooks";
import { isShortcut } from "./keyboard";

export type UnsavedGuard = {
  blocked: boolean;
  proceed: () => void;
  reset: () => void;
  // Lets navigation through for a second, after a save or a delete.
  allow: () => void;
};

const forms = new Set<() => boolean>();

export const hasUnsavedEdits = () => [...forms].some((hasEdits) => hasEdits());

// useStillMay is useCan for a screen that is open. What was typed there stays when the group changes, and can go on being
// edited: the server has the last word, and the right may come back.
export function useStillMay(perm = ""): boolean {
  const { pathname } = useLocation();
  const may = useCan()(perm);
  const allowedAt = useRef("");
  if (may) allowedAt.current = pathname;
  return may || (allowedAt.current === pathname && hasUnsavedEdits());
}

// useEdits tells the screen that something here is not saved yet, such as words in a dialog. It asks before they are lost.
export function useEdits(hasEdits: () => boolean) {
  const ask = useLatest(hasEdits);
  useEffect(() => {
    const hasEdits = () => ask.current();
    forms.add(hasEdits);
    return () => void forms.delete(hasEdits);
  }, []);
}

// Guards unsaved edits with the browser's own prompt on reload or close, and with a dialog on navigation. leave is called when they
// are discarded: the screen is still there for a moment.
export function useUnsavedChanges(hasEdits: () => boolean, leave?: () => void): UnsavedGuard {
  const allowRef = useRef(false);
  useEdits(hasEdits);
  const blocker = useBlocker(
    useCallback<BlockerFunction>(
      // Another page of a list is still the same screen.
      ({ currentLocation, nextLocation }) => !allowRef.current && nextLocation.pathname !== currentLocation.pathname && hasUnsavedEdits(),
      []
    )
  );

  // The blocker stays "blocked" until the next screen is drawn, and to go on twice is an error.
  const left = useRef<typeof blocker>(undefined);
  const goOn = () => {
    if (left.current !== blocker) blocker.proceed?.();
    left.current = blocker;
  };

  // They were saved while the question was open. If they are about to be published as well, they will be.
  useEffect(() => {
    if (blocker.state === "blocked" && !hasUnsavedEdits()) goOn();
  });

  const allow = useCallback(() => {
    allowRef.current = true;
    window.setTimeout(() => {
      allowRef.current = false;
    }, 1000);
  }, []);

  return {
    blocked: blocker.state === "blocked",
    proceed: () => {
      leave?.();
      goOn();
    },
    reset: () => blocker.reset?.(),
    allow,
  };
}

// useSaveShortcut runs save on Ctrl+S. During a save it waits for the end of that one, and
// then saves what was typed meanwhile. In a dialog with a form, such as that of a new entry, it is for that one.
export function useSaveShortcut(save: () => void | Promise<void>, busy: boolean, hasEdits: () => boolean) {
  const latest = useLatest({ save, busy, hasEdits });
  const again = useRef(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isShortcut(e, "s")) return;
      e.preventDefault();
      if (e.repeat) return; // the keys are held down
      setTimeout(() => {
        // The one on top. The keyboard may be on its button, or nowhere after something was chosen in it.
        const dialog = [...document.querySelectorAll(":is(.modal__dialog, .alert-dialog__dialog):not([data-exiting] *)")].at(-1);
        const form = dialog?.querySelector<HTMLButtonElement>("button[type=submit]")?.form;
        if (form) return form.requestSubmit();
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

window.addEventListener("beforeunload", (e) => hasUnsavedEdits() && e.preventDefault());

// A file that misses its place would open here instead of the admin.
function keepOut(e: DragEvent) {
  if (e.defaultPrevented || !e.dataTransfer?.types.includes("Files")) return;
  e.preventDefault();
  e.dataTransfer.dropEffect = "none";
}
window.addEventListener("dragover", keepOut);
window.addEventListener("drop", keepOut);
