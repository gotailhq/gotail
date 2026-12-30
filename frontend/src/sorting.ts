// Dragging the items of a list to another place, with a mouse or a finger. Pointer events are used
// instead of HTML5 drag-and-drop, whose drag image cannot be styled and is unreliable.

import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { afterPaint, useLatest } from "./hooks";

const SLIDE_MS = 250;
export const EASE = "cubic-bezier(0.165, 0.84, 0.44, 1)"; // HeroUI's --ease-out-quart
const SNAP_MARGIN = 10; // in pixels
const EDGE = 90;

export const reduceMotion = typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

type Grab = {
  id: number;
  pointerId: number; // of the finger or the mouse that drags: a second one changes nothing
  // Where the pointer was, and from there to the corner of the item.
  x: number;
  y: number;
  dx: number;
  dy: number;
  // From the pointer to the item's centre, which decides the place. A tall item grabbed
  // by its header would otherwise jump as soon as the drag starts.
  cx: number;
  cy: number;
  isLifted: boolean; // before that it may still be a click
};

type Lifted = { id: number; width: number; height: number };

// useSorting moves an item to the place under the pointer while it is dragged, with onMove for each step.
export function useSorting({ ids, inList = false, inGrid = false, inView, onStart, onMove, onEnd }: {
  ids: number[];
  inGrid?: boolean; // the items are of one size, several beside each other
  inList?: boolean; // a lifted item goes up and down only, and does not leave its list
  inView?: number; // the item that the page scrolls along with
  onStart: (id: number) => void;
  onMove: (from: number, to: number) => void;
  // isDropped is false after Escape. The item is still drawn where the pointer has it.
  onEnd: (id: number, isDropped: boolean) => void;
}) {
  const [lifted, setLifted] = useState<Lifted | null>(null);
  const list = useRef<HTMLElement | null>(null);
  const gap = useRef<HTMLElement | null>(null); // what is drawn in the place of the lifted item, if anything
  const items = useRef(new Map<number, HTMLElement>());
  const places = useRef<Map<number, Spot>>(null); // of the items, just before a change
  const isMoving = useRef(false); // from onMove until it is drawn
  // Refs, so that a pointermove costs no render.
  const grab = useRef<Grab>(null);
  const pointer = useRef({ x: 0, y: 0 });

  // After remember, the items slide to where the next render has them.
  const remember = () => {
    places.current = new Map([...items.current].map(([id, el]) => [id, spotOf(el, inGrid)]));
    holdView();
  };

  const place = () => {
    const from = grab.current;
    const el = lifted && items.current.get(lifted.id);
    if (!from || !el) return;
    el.style.transform = "";
    const own = el.getBoundingClientRect();
    let [x, y] = [pointer.current.x - from.dx, pointer.current.y - from.dy];
    if (inList) {
      const room = list.current!.getBoundingClientRect();
      [x, y] = [own.left, Math.max(room.top, Math.min(y, room.bottom - lifted.height))];
    }
    el.style.transform = `translate3d(${x - own.left}px, ${y - own.top}px, 0)`;
  };

  useLayoutEffect(() => {
    const from = places.current;
    [places.current, isMoving.current] = [null, false];
    const kept = from && inView !== undefined && items.current.get(inView);
    if (kept) {
      for (const running of kept.getAnimations()) running.cancel(); // or it is not where it will be
      kept.scrollIntoView({ block: "nearest" });
    }
    // A hidden tab has them all at 0.
    if (from && !reduceMotion && list.current?.offsetParent) {
      for (const [id, el] of items.current) {
        const was = from.get(id);
        const isLifted = id === lifted?.id;
        if (isLifted) for (const running of el.getAnimations()) running.cancel(); // or it would not follow the pointer
        const drawn = isLifted ? gap.current : el;
        if (drawn && was) slide(drawn, was, inGrid);
      }
    }
    place();
    snap(); // the pointer may have gone further meanwhile
  });

  // snap moves the item to the place that is nearest to its centre. offsetTop knows nothing of the slides.
  const snap = () => {
    const from = grab.current;
    const own = lifted && (gap.current ?? items.current.get(lifted.id));
    if (!from || !own || isMoving.current) return;
    const at = ids.indexOf(lifted.id);
    const room = list.current!.getBoundingClientRect();
    const centre = pointer.current.y + from.cy - room.top + list.current!.offsetTop;
    const middle = pointer.current.x + from.cx - room.left + list.current!.offsetLeft;
    const away = ids.map((id, place) => {
      const el = place === at ? own : items.current.get(id);
      if (!el) return Infinity;
      if (inGrid) return Math.hypot(centre - el.offsetTop - el.offsetHeight / 2, middle - el.offsetLeft - el.offsetWidth / 2);
      // In the place of an item below it has the same end, and of one above the same start.
      const edge = place > at ? el.offsetTop + el.offsetHeight - lifted.height : el.offsetTop;
      return Math.abs(centre - edge - lifted.height / 2);
    });
    const to = away.indexOf(Math.min(...away));
    if (away[at] - away[to] < SNAP_MARGIN) return; // or it would flicker between two places
    isMoving.current = true;
    remember();
    onMove(at, to);
  };

  const end = (isDropped: boolean) => {
    const from = grab.current;
    grab.current = null;
    if (!from?.isLifted) return;
    setLifted(null);
    onEnd(from.id, isDropped);
    items.current.get(from.id)?.style.removeProperty("transform");
  };

  // On the window, so that a drag keeps working outside the list. A layout effect, because a
  // pointermove must not come between a new order and the function that knows it.
  useLayoutEffect(() => {
    const move = (e: PointerEvent) => {
      const from = grab.current;
      if (from?.pointerId !== e.pointerId) return;
      pointer.current = { x: e.clientX, y: e.clientY };
      if (!from.isLifted) {
        const el = items.current.get(from.id);
        if (!el || Math.hypot(e.clientX - from.x, e.clientY - from.y) < 4) return;
        from.isLifted = true;
        setLifted({ id: from.id, width: el.offsetWidth, height: el.offsetHeight });
        onStart(from.id);
      }
      place();
      snap();
    };
    const up = (e: PointerEvent) => {
      if (grab.current?.pointerId === e.pointerId) end(true);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || !grab.current?.isLifted) return;
      e.preventDefault();
      end(false);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
    window.addEventListener("keydown", key);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
      window.removeEventListener("keydown", key);
    };
  });

  // The page scrolls for as long as the pointer is near an edge of the window. An item that was
  // taken there may leave it.
  const scroll = useLatest(() => {
    const [y, start] = [pointer.current.y, grab.current?.y ?? 0];
    const by = y < Math.min(EDGE, start) ? -12 : y > Math.max(window.innerHeight - EDGE, start) ? 12 : 0;
    if (by === 0) return;
    window.scrollBy(0, by);
    place();
    snap();
  });
  useEffect(() => {
    if (!lifted) return;
    const timer = setInterval(() => scroll.current(), 16);
    return () => clearInterval(timer);
  }, [lifted]);

  return {
    lifted,
    items: items.current,
    remember,
    listRef: (el: HTMLElement | null) => void (list.current = el),
    gapRef: (el: HTMLElement | null) => void (gap.current = el),
    itemRef: (id: number) => (el: HTMLElement | null) => {
      if (el) items.current.set(id, el);
      else items.current.delete(id);
    },
    // grab is for the pointerdown of an item's handle.
    grab: (id: number, e: ReactPointerEvent) => {
      const el = items.current.get(id);
      if (e.button !== 0 || !el || (grab.current && grab.current.pointerId !== e.pointerId)) return;
      const r = el.getBoundingClientRect();
      const [x, y] = [e.clientX, e.clientY];
      grab.current = { id, pointerId: e.pointerId, x, y, dx: x - r.left, dy: y - r.top, cx: r.left + r.width / 2 - x, cy: r.top + r.height / 2 - y, isLifted: false };
    },
  };
}

// holdView leaves the page where it is while something in it grows, shrinks or moves. The browser would scroll along with
// whatever it wants to keep in view, such as a field below the list.
export function holdView(ms = 0) {
  const { style } = document.documentElement;
  style.overflowAnchor = "none";
  clearTimeout(holding);
  holding = window.setTimeout(() => afterPaint(() => (style.overflowAnchor = "")), ms);
}
let holding: number | undefined;

// keepInPlace scrolls along while something above el grows or shrinks because of change, so that el stays under the mouse.
export function keepInPlace(el: Element, change: () => void, ms = 0) {
  const [top, end] = [el.getBoundingClientRect().top, Date.now() + ms];
  const look = () => {
    if (!el.isConnected) return;
    window.scrollBy(0, el.getBoundingClientRect().top - top);
    if (Date.now() < end) requestAnimationFrame(look);
  };
  change();
  look();
}

export function moved<T>(list: T[], from: number, to: number): T[] {
  const next = [...list];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

type Spot = { x: number; y: number };

// Scrolling is not a move. In a list nothing goes sideways.
function spotOf(el: Element, inGrid: boolean): Spot {
  const r = el.getBoundingClientRect();
  return { x: inGrid ? r.left + window.scrollX : 0, y: r.top + window.scrollY };
}

// slide moves an item from where it was drawn to its new place, also in the middle of another slide.
function slide(el: Element, from: Spot, inGrid: boolean) {
  for (const running of el.getAnimations()) if (running.id === "slide") running.cancel();
  const to = spotOf(el, inGrid);
  const [x, y] = [from.x - to.x, from.y - to.y];
  if (Math.hypot(x, y) > 0.5) el.animate([{ transform: `translate(${x}px, ${y}px)` }, { transform: "none" }], { id: "slide", duration: SLIDE_MS, easing: EASE });
}
