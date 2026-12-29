// Shortcuts, and where the keyboard goes when the thing that it was on goes away: a screen that was left, a row that was deleted, a
// button that can do no more. By itself it would begin at the top of the admin again, and a screen reader would say
// nothing.

import { useEffect, useRef, type RefObject } from "react";
import { useLocation, useNavigationType } from "react-router-dom";
import { afterPaint } from "./hooks";

export const STOPS = ":is(a[href], button, input, select, textarea, [tabindex='0'], [contenteditable=true]):not(:disabled, [inert] *)";

// isShortcut reports whether the letter is pressed with Ctrl or ⌘. On a keyboard of another alphabet its key has another letter.
export function isShortcut(e: KeyboardEvent, letter: string): boolean {
  const isElsewhere = !/^[a-z]$/i.test(e.key) && e.code === `Key${letter.toUpperCase()}`;
  return (e.ctrlKey || e.metaKey) && !e.altKey && (e.key.toLowerCase() === letter || isElsewhere);
}

// toTitle moves the keyboard to the title of the screen, which a screen reader then says.
export const toTitle = (options?: FocusOptions) => document.querySelector<HTMLElement>("#admin-main h1")?.focus(options);

// useScreenForItself gives the keyboard to a part of the admin that lies over all the others, and back when it is gone. Part
// is one of those that Shell puts side by side.
export function useScreenForItself(isOver: boolean, part: () => HTMLElement, first: () => HTMLElement | null | undefined) {
  useEffect(() => {
    if (!isOver) return;
    const others = [...part().parentElement!.children].filter((other) => other !== part() && other.ariaHidden !== "true") as HTMLElement[]; // not the shade
    const before = document.activeElement as HTMLElement | null;
    for (const other of others) other.inert = true;
    first()?.focus();
    return () => {
      for (const other of others) other.inert = false;
      before?.focus({ preventScroll: true });
    };
  }, [isOver]);
}

// useKeyboardPlace looks after the keyboard in all screens, which are in main.
export function useKeyboardPlace(main: RefObject<HTMLElement | null>) {
  const { key, pathname } = useLocation();
  const isBack = useNavigationType() === "POP"; // also on the first screen
  const place = useRef<ReturnType<typeof watch>>(null);
  useEffect(() => {
    place.current = watch(main.current!); // after a reload another one has the same id: the picture of reload.js
    return () => place.current!.stop();
  }, []);
  useEffect(() => place.current!.arrive(key, pathname, isBack), [key]);
}

const STAY = { preventScroll: true }; // it is close by, and may still be moving to its place

function watch(main: HTMLElement) {
  let last: { el: HTMLElement; row: Element | null; list: Element | null; at: number; nth: number; groups: Element[] } | undefined;
  let [here, shown] = ["", ""];
  let opened: { link?: string } | undefined; // a screen on which the keyboard has no place yet
  let isWaiting = false; // for a button that is off while it works
  let outside: Element | undefined; // where the keyboard is while it is not in main: a message, the preview, a dialog
  const links = new Map<string, string>(); // by a key of the history, the link that led away from there

  const remember = ({ target }: FocusEvent) => {
    const el = target as HTMLElement;
    isWaiting = false;
    outside = main.contains(el) ? undefined : el;
    if (outside) return;
    const row = el.closest("li, tr");
    const list = row?.parentElement ?? null;
    const groups: Element[] = [];
    for (let group = el.closest("[role=group]"); group; group = group.parentElement!.closest("[role=group]")) groups.push(group);
    last = { el, row, list, at: row ? [...list!.children].indexOf(row) : 0, nth: row ? Math.max(0, [...row.querySelectorAll(STOPS)].indexOf(el)) : 0, groups };
  };

  // goOn finds what is nearest: in the same row, in the one that has taken its place, in those around it, or in the same field.
  const goOn = ({ el, row, list, at, nth, groups }: NonNullable<typeof last>) => {
    if (list?.closest("[data-own-keyboard]")) return; // it does so itself
    const rows = list?.isConnected && !el.matches("a[href]") ? [...list.children] : []; // a link leads to something new
    const i = row?.isConnected ? rows.indexOf(row) : Math.min(at, rows.length - 1);
    for (const near of rows.length > 0 ? [rows[i], ...rows.slice(0, i).reverse(), ...rows.slice(i + 1)] : []) {
      const stops = near.querySelectorAll<HTMLElement>(STOPS);
      if (stops.length > 0) return stops[near === row ? Math.min(nth, stops.length - 1) : 0].focus(STAY);
    }
    const stop = groups.find((group) => group.isConnected)?.querySelector<HTMLElement>(STOPS);
    if (stop) stop.focus(STAY);
    else toTitle();
  };

  const look = () => {
    if (!main.isConnected || main.closest("[inert], [aria-hidden=true]")) return; // the admin is gone, or a dialog is open
    const at = document.activeElement;
    if (opened && main.querySelector("h1")) {
      const link = opened.link && main.querySelector<HTMLElement>(`a[href="${CSS.escape(opened.link)}"]`);
      opened = undefined;
      if (main.contains(at)) return; // in a field that wants to be the first
      if (link) link.focus({ preventScroll: true });
      else toTitle({ preventScroll: true });
    } else if (at === document.body && last) {
      if (last.el.isConnected && !last.el.matches(":disabled, [inert] *")) {
        if (isWaiting || outside?.isConnected === false) last.el.focus({ preventScroll: true });
      } else if (last.el.isConnected && !last.row) isWaiting = true;
      else goOn(last);
    }
  };

  document.addEventListener("focusin", remember);
  const watch = new MutationObserver(() => (opened || document.activeElement === document.body) && afterPaint(look)); // whoever has an idea of its own comes first
  watch.observe(document.body, { childList: true, subtree: true, attributeFilter: ["disabled", "inert"] });
  return {
    arrive(key: string, path: string, isBack: boolean) {
      if (last?.el.matches("a[href]")) links.set(here, last.el.getAttribute("href")!);
      const isNew = path !== shown && (shown !== "" || !isBack);
      [here, shown] = [key, path];
      if (!isNew) return;
      opened = { link: isBack ? links.get(key) : undefined };
      afterPaint(look);
    },
    stop() {
      document.removeEventListener("focusin", remember);
      watch.disconnect();
    },
  };
}
