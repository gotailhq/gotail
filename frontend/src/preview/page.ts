// What the panel does with a page in its frame. The page is the project's own, and knows nothing
// of the admin.

import { isShortcut } from "../keyboard";

// When somebody last clicked in a page, and when they did anything there. The browser's own
// userActivation would count what is typed into the form, too.
const clicked = new WeakMap<Document, number>();
const touched = new WeakMap<Document, number>();
const isRecent = (at = -Infinity, ms: number) => performance.now() - at < ms;

export const wasClicked = (page: Document) => isRecent(clicked.get(page), 1000);

// mayOpen lets a script answer a click or a key with one tab. It has as long for that as in a browser.
function mayOpen(page: Document) {
  const isAnswer = isRecent(touched.get(page), 5000);
  touched.delete(page);
  return isAnswer;
}

const prepared = new WeakSet<object>();

// prepare is best called with the empty page of a new frame: its window becomes the one of the
// page, before the first script runs. Somebody is typing in the form beside it, so the page may
// move the focus, but not take it. It opens nothing by itself, and leaves no steps to go back.
export function prepare(page: Document) {
  const view = page.defaultView as (Window & typeof globalThis) | null;
  if (!view || prepared.has(view.HTMLElement)) return;
  prepared.add(view.HTMLElement);
  for (const { prototype } of [view.HTMLElement, view.SVGElement]) {
    const { focus } = prototype;
    prototype.focus = function (options) {
      if (this.ownerDocument.hasFocus()) focus.call(this, options);
    };
  }
  const { open } = view;
  view.open = (...to) => (mayOpen(view.document) ? open.apply(view, to) : null);
  view.History.prototype.pushState = view.History.prototype.replaceState;
}

// takePlace scrolls the new version of a page to where the old one is, with every box in it.
export function takePlace(before: Document, after: Document) {
  for (const old of [before.documentElement, ...before.documentElement.querySelectorAll("*")]) {
    const { scrollTop: top, scrollLeft: left } = old;
    if (top || left) sameIn(after, old)?.scrollTo({ top, left, behavior: "instant" });
  }
}

// sameIn finds an element of the old version in the new one: by its id, or by its place.
function sameIn(page: Document, old: Element): Element | null | undefined {
  if (old.id) return page.getElementById(old.id);
  const { parentElement: parent } = old;
  return parent ? sameIn(page, parent)?.children[[...parent.children].indexOf(old)] : page.documentElement;
}

// stayHere keeps a click or a script from putting another page into the frame, and a form from
// being sent. Ctrl+S saves the form of the admin from here, too.
export function stayHere(page: Document, { onEscape, onSubmit }: { onEscape: () => void; onSubmit: () => void }) {
  prepare(page); // it may have loaded itself again
  const open = (address: string) => void window.open(address, "_blank", "noopener");
  const note = (e: Event) => {
    if (!e.isTrusted) return;
    touched.set(page, performance.now());
    if (e.type !== "keydown") clicked.set(page, performance.now()); // the form may have lost a key to the page
  };
  for (const kind of ["pointerdown", "mousedown", "click", "keydown"]) page.defaultView?.addEventListener(kind, note, true);
  page.addEventListener("click", (e) => {
    const link = (e.target as Element).closest?.("a, area");
    const href = link?.getAttribute("href") ?? link?.getAttribute("xlink:href");
    if (!href || e.defaultPrevented || !URL.canParse(href, page.baseURI)) return;
    const to = new URL(href, page.baseURI);
    if (!/^https?:$/.test(to.protocol)) return;
    e.preventDefault();
    const here = new URL(page.URL);
    const isHere = to.origin + to.pathname === here.origin + here.pathname && ["", here.search].includes(to.search);
    if (!isHere || !to.href.includes("#")) return open(to.href);
    // Not by the browser, for which it would be a step to go back.
    const name = to.hash.slice(1);
    const place = page.getElementById(name) ?? page.getElementById(decode(name)) ?? page.getElementsByName(name)[0];
    if (place) place.scrollIntoView();
    else if (!name || name === "top") page.documentElement.scrollIntoView();
  });
  // Not every browser has this. Without it the panel notices afterwards that the page is gone.
  page.defaultView?.navigation?.addEventListener("navigate", (e) => {
    if (e.hashChange || e.destination.sameDocument || e.navigationType === "reload" || !e.cancelable) return;
    e.preventDefault();
    if (mayOpen(page)) open(e.destination.url);
  });
  page.defaultView?.addEventListener(
    "submit",
    (e) => {
      e.preventDefault();
      e.stopImmediatePropagation();
      onSubmit();
    },
    true
  );
  page.addEventListener("keydown", (e) => {
    if (e.key === "Escape") onEscape();
    if (!isShortcut(e, "s")) return;
    e.preventDefault();
    const { key, code, ctrlKey, metaKey, repeat } = e;
    window.dispatchEvent(new KeyboardEvent("keydown", { key, code, ctrlKey, metaKey, repeat, cancelable: true }));
  });
}

function decode(name: string) {
  try {
    return decodeURIComponent(name);
  } catch {
    return name;
  }
}
