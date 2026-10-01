// The recursive block editors. BlockEditor dispatches on a block's editor
// kind; StreamEditor renders the ordered card list with add/remove/reorder.
// They live in one file because they reference each other (a stream block
// contains blocks, and blocks can contain streams).
//
// Controls are HeroUI v3 components: Button for actions, Select/ListBox with
// sections for the "add block" picker.
//
// Motion: cards fade/slide in when added and out when removed, and every
// position change — reorder, insert, delete, a card growing while you type —
// is FLIP-animated so the list never jumps. Dragging is live-sortable and
// pointer-driven: the grabbed card lifts out of the list and follows the
// cursor, a dashed placeholder marks the slot nearest the pointer (no
// precision needed), neighbours glide apart to make room, and the card settles
// back in on release; Esc glides the list back to its original order. All of it
// degrades to no motion under prefers-reduced-motion (see index.css).

import { Fragment, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Button, Checkbox, Header, Input, Label, ListBox, Select } from "@heroui/react";
import type { BlockField, BlockView } from "../types";
import { PrimitiveEditor } from "./primitives";
import { RichTextEditor } from "./richtext";
import { PageChooser, MediaChooser, SnippetChooser } from "./choosers";
import { RawJsonEditor } from "./rawjson";
import { ExtensionBlockEditor, useBlockEditor } from "../extensions";
import { initialBlockValue, type StreamItem } from "./streamfield";
import { ChevronDownIcon, ChevronUpIcon, CloseIcon, GripIcon, PlusIcon } from "../icons";
import { IconAction } from "../ui";
import { BlockActions } from "../extension-actions";

// ---------------------------------------------------------------------------
// One block's editor, dispatched on its BlockView kind
// ---------------------------------------------------------------------------

// excludePageId is threaded down from the form that owns the page (a page's own
// editor): a page chooser inside its blocks must not offer the page it is on.
// It is optional everywhere, so a stream edited outside a page — a snippet
// form, the chooser modals — needs nothing.
export function BlockEditor({
  view,
  value,
  onChange,
  excludePageId = 0,
}: {
  view: BlockView;
  value: any;
  onChange: (v: any) => void;
  excludePageId?: number;
}) {
  // A script can supply the editor for one block type — that is what gives a
  // library's own block a real editor instead of the raw-JSON fallback — and it
  // replaces the framework's editor for that type.
  const custom = useBlockEditor(view.type);
  if (custom) return <ExtensionBlockEditor spec={custom} value={value} onChange={onChange} />;

  const v = value ?? {};
  switch (view.kind) {
    case "text":
    case "email":
    case "url":
    case "textarea":
    case "number":
    case "checkbox":
    case "date":
    case "time":
    case "datetime":
      // These blocks store one value, so the payload is the value itself.
      // `view` carries declared min/max/step for number blocks.
      return <PrimitiveEditor kind={view.kind} value={value} onChange={onChange} view={view} />;
    case "regex":
      // pattern + value: this payload stays an object.
      return <PrimitiveEditor kind={view.kind} value={v.value} onChange={(nv) => onChange({ ...v, value: nv })} view={view} />;
    case "rich_text":
      return (
        <RichTextEditor
          html={typeof v === "string" ? v : ""}
          onChange={onChange}
          name="html"
        />
      );
    case "raw_html":
      return (
        <textarea
          aria-label="Raw HTML"
          className="mt-1 min-h-24 w-full rounded-lg border border-border bg-field p-3 font-mono text-xs text-foreground"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "embed":
      return (
        <Input
          type="url"
          aria-label="Embed URL"
          className="mt-1 w-full"
          placeholder="https://www.youtube.com/watch?v=…"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "choice":
      return (
        <Select className="mt-1 w-full" name={`choice-${view.type}`} value={typeof v === "string" ? v : ""} placeholder="— Choose —" onChange={(nv) => onChange(String(nv ?? ""))}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {(view.options ?? []).map((o) => (
                <ListBox.Item key={o.value} id={o.value} textValue={o.label}>
                  {o.label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      );
    case "multi_choice": {
      const values: string[] = Array.isArray(v) ? v : [];
      return (
        <div className="mt-1 flex flex-wrap gap-3">
          {(view.options ?? []).map((o) => (
            <Checkbox key={o.value} isSelected={values.includes(o.value)} onChange={(b) => {
              const next = b ? [...values, o.value] : values.filter((x) => x !== o.value);
              onChange(next);
            }}>
              <Checkbox.Content>
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                {o.label}
              </Checkbox.Content>
            </Checkbox>
          ))}
        </div>
      );
    }
    case "page_chooser":
      // view carries what a registered chooser accepts, so the picker offers
      // nothing the block would refuse to render (Go: page_types/live_only).
      return (
        <PageChooser
          value={typeof v === "number" ? v : 0}
          onChange={onChange}
          excludeId={excludePageId}
          types={view.page_types}
          liveOnly={view.live_only}
        />
      );
    case "document_chooser":
      return (
        <MediaChooser
          kind="document"
          value={typeof v === "number" ? v : 0}
          onChange={onChange}
          formats={view.document_types}
        />
      );
    case "image_chooser":
      return <MediaChooser value={typeof v === "number" ? v : 0} onChange={onChange} formats={view.image_types} />;
    case "snippet_chooser":
      return (
        <SnippetChooser
          value={{ type: typeof v.snippet_type === "string" ? v.snippet_type : "", id: v.snippet_id ?? 0 }}
          onChange={(type, id) => onChange({ ...v, snippet_type: type, snippet_id: id })}
          types={view.snippet_types}
        />
      );
    case "struct":
      // Per-field value: stored wins; then a declared default; then the
      // nested block's own initial shape. Primitives without either render
      // empty, as before.
      const fieldValues = (view.fields ?? []).map((f: BlockField) => {
        if (v[f.name] !== undefined && v[f.name] !== null) return v[f.name];
        if (f.default !== undefined && f.default !== null) return f.default;
        if (f.block) return initialBlockValue(f.block);
        return undefined;
      });
      return (
        <div className="mt-1 space-y-3">
          {(view.fields ?? []).map((f: BlockField, i: number) => (
            <div key={f.name}>
              <Label className="block text-sm font-medium">{f.label}</Label>
              {f.kind ? (
                <PrimitiveEditor kind={f.kind} value={fieldValues[i]} onChange={(nv) => onChange({ ...v, [f.name]: nv })} />
              ) : f.block ? (
                <BlockEditor
                  view={f.block}
                  value={fieldValues[i]}
                  onChange={(nv) => onChange({ ...v, [f.name]: nv })}
                  excludePageId={excludePageId}
                />
              ) : null}
            </div>
          ))}
        </div>
      );
    case "stream":
      return (
        <StreamEditor
          allowed={view.allowed ?? []}
          items={Array.isArray(v.items) ? v.items : []}
          onChange={(items) => onChange({ ...v, items })}
          nested
          excludePageId={excludePageId}
        />
      );
    default:
      return <RawJsonEditor value={v} onChange={onChange} />;
  }
}

// ---------------------------------------------------------------------------
// The stream editor: ordered block cards with add / remove / reorder
// ---------------------------------------------------------------------------

// Block-level controls (move up/down, remove) reuse the shared IconAction so
// they match the pages list's Actions column exactly.

const FLIP_MS = 250;
const EXIT_MS = 160;
// Keep in step with the collapse/expand transition on the card body and the
// header's margin (see the classes in the JSX).
const COLLAPSE_MS = 200;
// How far past a boundary midpoint the pointer must get before the snap
// commits (hysteresis — see snapToPointer).
const SNAP_MARGIN = 10;
// HeroUI's --ease-out-quart: snappy but soft, matching its own popovers.
const EASE = "cubic-bezier(0.165, 0.84, 0.44, 1)";

// Motion is skipped entirely when the user asks for reduced motion; the CSS
// side (index.css) disables the enter/exit keyframes for the same reason.
const reduceMotion =
  typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

export function StreamEditor({
  allowed,
  items,
  onChange,
  nested = false,
  excludePageId = 0,
}: {
  allowed: BlockView[];
  items: StreamItem[];
  onChange: (items: StreamItem[]) => void;
  nested?: boolean;
  // Passed to every page chooser in the stream; see BlockEditor.
  excludePageId?: number;
}) {
  const [pickType, setPickType] = useState(allowed[0]?.type ?? "");
  // Live-sortable drag: the grabbed card lifts out of the list and follows the
  // pointer while a dashed placeholder marks the slot it would land in. It is
  // driven by pointer events rather than HTML5 drag-and-drop so the ghost is
  // the real card, rendered by us: a native drag image cannot be styled, is
  // captured before the list has finished updating, and is dropped entirely in
  // some situations (which is why the browser ghost kept going missing).
  const [dragUid, setDragUid] = useState<number | null>(null);
  // The lifted card's size at grab time: the floating copy keeps that width,
  // and the placeholder keeps that height.
  const [dragSize, setDragSize] = useState<{ w: number; h: number } | null>(null);
  // Uids mid exit animation: the card stays mounted (fading out) until the
  // timeout commits the actual removal.
  const [leaving, setLeaving] = useState<Set<number>>(new Set());
  // Collapsed blocks show only their header. Like the uids this is client-side
  // editor state keyed by uid and never part of the saved stream value.
  const [collapsed, setCollapsed] = useState<Set<number>>(() => new Set());

  // Stable per-item uids kept in parallel with `items`. Client-side only —
  // never serialized into the stream value — and they give React keys that
  // survive reorder/insert/remove, which is what makes FLIP animation
  // possible. Initialized synchronously so the very first render already has
  // real keys (no index-key remount, no list-wide enter animation on load).
  const uidCounter = useRef(0);
  const [uids, setUids] = useState<number[]>(() => items.map(() => ++uidCounter.current));

  const cardEls = useRef(new Map<number, HTMLLIElement>());
  // The dashed placeholder that stands in for the lifted card: kept separate
  // from cardEls so it never counts as a snap target, but animated by the same
  // FLIP pass so it glides between slots with its neighbours.
  const placeholderEls = useRef(new Map<number, HTMLLIElement>());
  const prevTops = useRef(new Map<number, number>()); // document-relative top per uid
  // Current *visual* tops captured right before a mutation. FLIP animates from
  // these rather than the last committed layout position, so rapid successive
  // reorders (fast drag sweeps) glide from wherever each card actually is
  // instead of teleporting back to a stale spot.
  const flipOrigins = useRef(new Map<number, number>());
  const flipRafs = useRef(new Map<number, number>()); // uid -> pending rAF id
  const itemsRef = useRef(items);
  const uidsRef = useRef(uids);
  const firstPass = useRef(true);
  // Set when a pass could not measure anything (the editor was off screen);
  // the next pass that can see the cards only records, and animates nothing.
  const resyncNext = useRef(false);
  const editorRef = useRef<HTMLDivElement>(null);
  // Pointer-drag bookkeeping. dragStart holds the grab point (to tell a real
  // drag from a click, and to keep the card at the same offset under the
  // cursor); dragPos is the latest pointer position. Both are applied to the
  // floating card imperatively so a pointermove costs no React render.
  const dragStart = useRef<{ uid: number; x: number; y: number; dx: number; dy: number; cy: number } | null>(null);
  const dragPos = useRef<{ x: number; y: number } | null>(null);
  const floatRef = useRef<HTMLLIElement | null>(null);
  // Order snapshot taken when the drag engages; cleared on a commit. Esc
  // restores from it and the cards glide back home.
  const dragSnapshot = useRef<{ uids: number[]; items: StreamItem[] } | null>(null);
  // While a collapse/expand transition runs, FLIP stops animating (see
  // toggleCollapsed); collapseToken invalidates the resync of a superseded one.
  const collapseAnimUntil = useRef(0);
  const collapseToken = useRef(0);

  // Resync when the list is replaced wholesale (fresh load, form reset):
  // fresh uids, and no animation is owed because every card remounts.
  useEffect(() => {
    if (uids.length !== items.length) {
      setUids(items.map(() => ++uidCounter.current));
      setCollapsed(new Set()); // the old uids are gone with them
    }
  }, [items]); // eslint-disable-line react-hooks/exhaustive-deps

  const toggleCollapsed = (uid: number) => {
    // Collapse/expand moves the cards below with a CSS transition, which FLIP
    // cannot see. Left alone, the next render would measure them mid-animation
    // and "correct" a position that is already moving (the small jump on the
    // first collapse). So FLIP stands down for the duration, then the baselines
    // are resynced once the layout has settled.
    const token = ++collapseToken.current;
    collapseAnimUntil.current = performance.now() + COLLAPSE_MS;
    window.setTimeout(() => {
      if (token !== collapseToken.current) return; // superseded by a newer toggle
      collapseAnimUntil.current = 0;
      resyncPrevTops();
    }, COLLAPSE_MS + 40);
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(uid)) next.delete(uid);
      else next.add(uid);
      return next;
    });
  };

  // Whether the editor is off screen rather than merely scrolled away. A page
  // editor keeps both of its tabs mounted and hides the unselected one with
  // display: none, and offsetParent is null for everything inside such a subtree —
  // which is exactly the difference that matters here, because a hidden card
  // measures 0:0 and a card scrolled past the viewport measures correctly.
  const notOnScreen = () => editorRef.current !== null && editorRef.current.offsetParent === null;

  // FLIP: after every commit, compare each card's position with where it was
  // *visually* before the change and animate the delta. Document-relative tops
  // (not viewport) keep page scrolling from triggering spurious animations.
  useLayoutEffect(() => {
    itemsRef.current = items;
    uidsRef.current = uids;
    // Nothing can be measured while the editor is off screen. Recorded anyway, the
    // zeroes read as "every card moved by however far the page is scrolled", and
    // the next pass that can see them plays that as an animation: the whole list
    // slides, as if the blocks were being dragged. Standing down costs nothing —
    // there is nothing on screen to animate — and the pass after it re-baselines
    // instead of animating a move that never happened.
    if (notOnScreen()) {
      resyncNext.current = true;
      return;
    }
    const seen = new Set<number>();
    const entries: [number, HTMLLIElement][] = [];
    for (const [uid, el] of cardEls.current) {
      // The lifted card is positioned by the pointer, not by layout: leave it
      // alone while it floats, and let the cleanup below forget its position so
      // it settles (rather than flies in from the cursor) when it lands.
      if (uid === dragUid) continue;
      entries.push([uid, el]);
    }
    // Its placeholder stands in for it in the list, and animates like the rest.
    for (const [uid, el] of placeholderEls.current) entries.push([uid, el]);
    // A collapse/expand transition is moving everything below: only record
    // positions while it runs, never animate (see toggleCollapsed). The same goes
    // for the pass after one that could not measure anything at all.
    const holdFlip = resyncNext.current || performance.now() < collapseAnimUntil.current;
    resyncNext.current = false;
    for (const [uid, el] of entries) {
      if (!el.isConnected) continue;
      const top = el.getBoundingClientRect().top + window.scrollY;
      // Prefer the visual top captured just before this mutation: mid-animation
      // cards glide from their current spot, which is what keeps fast drag
      // sweeps smooth instead of strobing.
      const prev = flipOrigins.current.get(uid) ?? prevTops.current.get(uid);
      if (!firstPass.current && !reduceMotion && !holdFlip) {
        if (prev !== undefined && Math.abs(prev - top) > 0.5) {
          // Position changed: jump back to the old spot, then glide forward.
          const pending = flipRafs.current.get(uid);
          if (pending !== undefined) cancelAnimationFrame(pending);
          el.style.transition = "none";
          el.style.transform = `translateY(${prev - top}px)`;
          flipRafs.current.set(
            uid,
            requestAnimationFrame(() => {
              flipRafs.current.delete(uid);
              if (!el.isConnected) return;
              el.style.transition = `transform ${FLIP_MS}ms ${EASE}`;
              el.style.transform = "";
            })
          );
        } else if (prev === undefined) {
          // Brand-new card: fade/slide in (the CSS class carries the keyframes).
          el.classList.add("block-enter");
          el.addEventListener("animationend", () => el.classList.remove("block-enter"), { once: true });
        }
      }
      prevTops.current.set(uid, top);
      seen.add(uid);
    }
    for (const uid of [...prevTops.current.keys()]) {
      if (!seen.has(uid)) prevTops.current.delete(uid);
    }
    flipOrigins.current.clear();
    firstPass.current = false;
  });

  // Keep the lifted card under the pointer after every render, the first one
  // included. Pointermove writes the same transform directly; this only
  // restores it when React has re-rendered the card for another reason.
  useLayoutEffect(() => {
    const el = floatRef.current;
    const s = dragStart.current;
    const p = dragPos.current;
    if (!el || !s || !p) return;
    el.style.transform = `translate3d(${p.x - s.dx}px, ${p.y - s.dy}px, 0)`;
  });

  // Put the FLIP baselines back in line with the current layout without
  // animating anything. Used once a CSS-driven layout change has settled, so
  // the next render sees no bogus delta to "correct".
  const resyncPrevTops = () => {
    flipOrigins.current.clear();
    // A collapse can settle while the editor is off screen (a tab click during the
    // transition), and the layout cannot be read from there: leave the baselines
    // alone and let the next visible pass put them right.
    if (notOnScreen()) {
      resyncNext.current = true;
      return;
    }
    for (const [uid, el] of cardEls.current) {
      if (uid === dragUid || !el.isConnected) continue;
      prevTops.current.set(uid, el.getBoundingClientRect().top + window.scrollY);
    }
  };

  // Record where every card visually is right now, so the FLIP pass that
  // follows a mutation animates from the true current position.
  const captureFlipOrigins = () => {
    if (notOnScreen()) return; // 0:0 is not a position to animate from
    for (const [uid, el] of cardEls.current) {
      if (!el.isConnected) continue;
      flipOrigins.current.set(uid, el.getBoundingClientRect().top + window.scrollY);
    }
  };

  // Allowed types grouped by category for the "add block" picker.
  const byCategory = useMemo(() => {
    const m = new Map<string, BlockView[]>();
    for (const b of allowed) {
      const cat = b.category || "Other";
      const arr = m.get(cat) ?? [];
      arr.push(b);
      m.set(cat, arr);
    }
    return [...m.entries()];
  }, [allowed]);

  const addBlock = () => {
    const view = allowed.find((b) => b.type === pickType);
    if (!view) return;
    const uid = ++uidCounter.current;
    captureFlipOrigins();
    setUids((prev) => [...prev, uid]);
    onChange([...items, { type: view.type, value: initialBlockValue(view) }]);
    // Hand the keyboard to the new block: focus its first input so typing can
    // start immediately. Chooser cards have no inputs and are left alone.
    requestAnimationFrame(() => {
      cardEls.current.get(uid)?.querySelector<HTMLElement>("input, textarea, [contenteditable='true'], select")?.focus();
    });
  };

  const removeAt = (uid: number) => {
    if (leaving.has(uid)) return;
    setLeaving((prev) => new Set(prev).add(uid));
    // Commit the removal only after the exit animation has played, so the
    // remaining cards can glide up into the freed space.
    window.setTimeout(() => {
      setLeaving((prev) => {
        const next = new Set(prev);
        next.delete(uid);
        return next;
      });
      const idx = uidsRef.current.indexOf(uid);
      if (idx === -1) return; // removed externally meanwhile
      captureFlipOrigins();
      setUids((prev) => prev.filter((x) => x !== uid));
      onChange(itemsRef.current.filter((_, j) => j !== idx));
    }, reduceMotion ? 0 : EXIT_MS);
  };

  const move = (fromUid: number, toUid: number) => {
    const from = uids.indexOf(fromUid);
    const to = uids.indexOf(toUid);
    if (from === -1 || to === -1 || from === to) return;
    captureFlipOrigins();
    setUids((prev) => {
      const next = [...prev];
      const [u] = next.splice(from, 1);
      next.splice(to, 0, u);
      return next;
    });
    const next = [...items];
    const [it] = next.splice(from, 1);
    next.splice(to, 0, it);
    onChange(next);
  };

  // Live drag: move the grabbed card to the slot nearest the pointer. The
  // pointer's document-relative Y is compared against every other card's
  // midpoint, so snapping works anywhere near the list — no need to hover a
  // specific card. Reading refs (not closure state) keeps this correct even
  // when several dragover events land between renders.
  //
  // Hysteresis: the slot only changes once the pointer has crossed the
  // boundary midpoint by SNAP_MARGIN px. Without it, a pointer lingering on a
  // midpoint makes the list ping-pong between two slots on every dragover
  // event — the "everything jumps around" failure mode.
  const snapToPointer = (clientY: number) => {
    if (dragUid === null) return;
    const started = dragStart.current;
    if (!started) return;
    const uidsNow = uidsRef.current;
    const itemsNow = itemsRef.current;
    const k = uidsNow.indexOf(dragUid);
    if (k === -1) return;
    // Snap on where the card is, i.e. the pointer carried by the grab offset to
    // the card's centre — see dragStart.cy.
    const y = clientY + started.cy + window.scrollY;
    // Midpoints of every other card, in list order. The hole sits between
    // mids[k-1] and mids[k], so those two are its boundary midpoints.
    const mids: number[] = [];
    for (const [u, el] of cardEls.current) {
      if (u === dragUid || !el.isConnected) continue;
      const r = el.getBoundingClientRect();
      mids.push(r.top + window.scrollY + r.height / 2);
    }
    let p = 0;
    for (const m of mids) if (y >= m) p++;
    if (p > k && y < mids[k] + SNAP_MARGIN) return; // not far enough down yet
    if (p < k && y > mids[k - 1] - SNAP_MARGIN) return; // not far enough up yet
    captureFlipOrigins();
    const without = uidsNow.filter((x) => x !== dragUid);
    const at = Math.max(0, Math.min(p, without.length));
    const next = [...without];
    next.splice(at, 0, dragUid);
    if (next.join(",") === uidsNow.join(",")) return; // already there
    setUids(next);
    const it = itemsNow[k];
    const rest = itemsNow.filter((_, j) => uidsNow[j] !== dragUid);
    const nextItems = [...rest];
    nextItems.splice(at, 0, it);
    onChange(nextItems);
  };

  // Move the floating card to the pointer's current position.
  const placeFloat = () => {
    const el = floatRef.current;
    const s = dragStart.current;
    const p = dragPos.current;
    if (!el || !s || !p) return;
    el.style.transform = `translate3d(${p.x - s.dx}px, ${p.y - s.dy}px, 0)`;
  };

  const endDrag = (commit: boolean) => {
    dragStart.current = null;
    dragPos.current = null;
    floatRef.current = null;
    const uid = dragUid;
    const snap = dragSnapshot.current;
    dragSnapshot.current = null;
    setDragUid(null);
    setDragSize(null);
    if (uid === null) return;
    // The card re-enters the flow: forget its floating position so the next
    // FLIP pass treats it as new and plays the settle fade.
    prevTops.current.delete(uid);
    flipOrigins.current.delete(uid);
    if (!commit && snap && snap.uids.join(",") !== uidsRef.current.join(",")) {
      // Cancelled: glide the list back to where it started.
      captureFlipOrigins();
      setUids(snap.uids);
      onChange(snap.items);
    }
  };

  const onCardPointerDown = (uid: number) => (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    // Only the grip starts a drag: the rest of the header (title, category) and
    // the card body stay selectable, and the header's buttons stay clickable.
    const grip = (e.target as HTMLElement).closest("[data-drag-grip]");
    if (!grip) return;
    const el = cardEls.current.get(uid);
    if (!el) return;
    // A grip belongs to the card that holds it, and a card inside this one is a
    // different stream's card: without this check every ancestor stream would
    // start dragging its own card too, and since a lifted card is rendered
    // fixed and above everything, the outermost one is what you would see move.
    // Comparing against the innermost card keeps nesting arbitrary.
    if (grip.closest("[data-block-card]") !== el) return;
    const r = el.getBoundingClientRect();
    dragStart.current = {
      uid,
      x: e.clientX,
      y: e.clientY,
      dx: e.clientX - r.left,
      dy: e.clientY - r.top,
      // Offset from the pointer to the card's centre. Snapping tracks the card,
      // not the pointer: a card grabbed by its header sits well below the
      // pointer, and snapping on the pointer would teleport it to the top of
      // the list the instant the drag starts.
      cy: r.top + r.height / 2 - e.clientY,
    };
    setDragSize({ w: r.width, h: r.height });
    dragPos.current = { x: e.clientX, y: e.clientY };
  };

  // Drag listeners live on the window: the lifted card follows the pointer
  // anywhere on the page, and snapping plus edge autoscroll keep working over
  // the sticky action bar and the gaps around the list. Esc cancels.
  useEffect(() => {
    const onMove = (e: PointerEvent) => {
      const s = dragStart.current;
      if (!s) return;
      // A press only becomes a drag past a small threshold, so plain clicks
      // (and clicks on the header's buttons) still land as clicks.
      if (dragUid === null) {
        if (Math.hypot(e.clientX - s.x, e.clientY - s.y) < 4) return;
        dragSnapshot.current = { uids: uidsRef.current, items: itemsRef.current };
        setDragUid(s.uid);
      }
      dragPos.current = { x: e.clientX, y: e.clientY };
      placeFloat();
      // Keep the list reachable: nudge the page when the pointer nears an edge.
      const y = e.clientY;
      if (y < 90) window.scrollBy(0, -18);
      else if (y > window.innerHeight - 90) window.scrollBy(0, 18);
      snapToPointer(y);
    };
    const onUp = () => {
      if (!dragStart.current) return;
      endDrag(true);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && dragStart.current) endDrag(false);
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onUp);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onUp);
      window.removeEventListener("keydown", onKey);
    };
  });

  const picked = allowed.find((b) => b.type === pickType);

  return (
    <div ref={editorRef} className={nested ? "" : "mt-1"}>
      {items.length === 0 && (
        <div className="block-enter rounded-xl border border-dashed border-border bg-surface-secondary p-4 text-sm text-muted">
          No blocks yet — pick a block type below to add one.
        </div>
      )}
      <ol className="space-y-3">
        {items.map((item, i) => {
          const uid = uids[i] ?? i; // fallback while a resync settles
          const view = allowed.find((b) => b.type === item.type);
          const isDragging = dragUid === uid;
          const isLeaving = leaving.has(uid);
          const isCollapsed = collapsed.has(uid);
          const grab = dragStart.current;
          const pos = dragPos.current;
          return (
            <Fragment key={uid}>
              {/* The lifted card's slot: a dashed box of the card's own height,
                  so neighbours read it as the place the card will land. */}
              {isDragging && (
                <li
                  key="placeholder"
                  aria-hidden="true"
                  ref={(el) => {
                    if (el) placeholderEls.current.set(uid, el);
                    else placeholderEls.current.delete(uid);
                  }}
                  className="rounded-xl border-2 border-dashed border-accent bg-accent-soft/40"
                  style={{ height: dragSize?.h }}
                />
              )}
              <li
                key="card"
                // Marks the card's own boundary: a grip pressed inside a
                // nested stream belongs to the innermost card that holds it (see
                // onCardPointerDown), and this is how that card is found.
                data-block-card
                ref={(el) => {
                  if (el) {
                    cardEls.current.set(uid, el);
                    if (uid === dragUid) floatRef.current = el;
                  } else {
                    cardEls.current.delete(uid);
                  }
                }}
                onPointerDown={onCardPointerDown(uid)}
                style={
                  isDragging && dragSize && grab && pos
                    ? {
                        // Lifted: out of the flow, sized like the original card,
                        // and moved with a transform. The seed value here is the
                        // live pointer position, so the very first painted frame
                        // is already in place; every later pointermove writes the
                        // same transform imperatively (no re-render at all).
                        position: "fixed",
                        left: 0,
                        top: 0,
                        width: dragSize.w,
                        margin: 0,
                        zIndex: 50,
                        pointerEvents: "none",
                        // No transition: FLIP leaves a transform transition on
                        // cards it has animated, and the floating card would
                        // then fly in from the top-left on its first frame.
                        transition: "none",
                        transform: `translate3d(${pos.x - grab.dx}px, ${pos.y - grab.dy}px, 0)`,
                      }
                    : undefined
                }
                className={`stream-card rounded-xl border p-3 ${
                  isDragging
                    ? "border-accent bg-surface shadow-xl"
                    : "border-border bg-surface shadow-sm"
                } ${isLeaving ? "block-exit" : ""}`}
              >
              {/* The gap below the header belongs to the expanded state only:
                  keeping it while collapsed would leave dead space under the
                  header. It animates alongside the body so folding the block
                  stays smooth. */}
              <div
                data-block-header
                className={`flex items-center justify-between gap-2 transition-[margin] duration-200 ease-[var(--ease-out-quart)] motion-reduce:transition-none ${
                  isCollapsed ? "" : "mb-2"
                }`}
              >
                <span className="flex min-w-0 items-center gap-2 text-sm font-semibold">
                  <span
                    data-drag-grip
                    // The press that starts a drag must not also begin a text
                    // selection; the box is a slightly larger hit area for the
                    // 16px icon.
                    onMouseDown={(e) => e.preventDefault()}
                    className={`grid size-6 shrink-0 cursor-grab place-items-center rounded text-muted select-none ${
                      dragUid === uid ? "cursor-grabbing" : ""
                    }`}
                    title="Drag to reorder"
                  >
                    <GripIcon className="size-4" />
                  </span>
                  {/* The block title is the disclosure control, so folding a
                      block needs no extra icon in the header. */}
                  <button
                    type="button"
                    onClick={() => toggleCollapsed(uid)}
                    aria-expanded={!isCollapsed}
                    title={isCollapsed ? "Expand block" : "Collapse block"}
                    className="min-w-0 cursor-pointer truncate text-left hover:text-accent"
                  >
                    {view?.label ?? item.type}
                  </button>
                </span>
                <span className="flex shrink-0 items-center gap-1">
                  {/* What a script registered for this kind of block, ahead of the
                      block's own reordering and its remove button. */}
                  <BlockActions
                    type={item.type}
                    block={{ id: uid, label: view?.label ?? item.type, type: item.type, value: item }}
                  />
                  <IconAction label="Move up" icon={<ChevronUpIcon className="size-4" />} isDisabled={i === 0} onPress={() => move(uid, uids[i - 1] ?? uid)} />
                  <IconAction
                    label="Move down"
                    icon={<ChevronDownIcon className="size-4" />}
                    isDisabled={i === items.length - 1}
                    onPress={() => move(uid, uids[i + 1] ?? uid)}
                  />
                  <IconAction label="Remove block" icon={<CloseIcon className="size-4" />} onPress={() => removeAt(uid)} />
                </span>
              </div>
              {/* Collapsible body. The grid row animates between 1fr and 0fr so
                  the card eases down to its header instead of snapping, and the
                  content stays mounted so edits, focus and scroll position
                  survive a collapse. `inert` keeps a collapsed block out of the
                  tab order and off the accessibility tree.

                  The clip is the one that hides the folded content, and it is
                  strict while the block is shut: the roomier clip of an open
                  block (.ring-room) would let the top of the first field show
                  under the header. Open, the clip stops short of the fields so
                  their focus rings are not cut off at the card's edges. */}
              <div
                className={`grid transition-[grid-template-rows] duration-200 ease-[var(--ease-out-quart)] motion-reduce:transition-none ${
                  isCollapsed ? "grid-rows-[0fr]" : "grid-rows-[1fr]"
                }`}
                inert={isCollapsed || undefined}
              >
                <div className={isCollapsed ? "min-h-0 overflow-hidden" : "ring-room min-h-0"}>
                  {view ? (
                    <BlockEditor
                      view={view}
                      value={item.value ?? initialBlockValue(view)}
                      excludePageId={excludePageId}
                      onChange={(nv) => {
                        const next = [...items];
                        next[i] = { type: item.type, value: nv };
                        onChange(next);
                      }}
                    />
                  ) : (
                    <p className="mt-2 text-xs text-danger">Unknown block type “{item.type}”</p>
                  )}
                </div>
              </div>
              </li>
            </Fragment>
          );
        })}
      </ol>
      <div className={`flex flex-wrap items-center gap-2 ${nested ? "mt-3" : "mt-4"}`}>
        <Select className="w-auto min-w-48" name="block-type" value={pickType} onChange={(v) => setPickType(String(v ?? ""))}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {byCategory.map(([cat, list]) => (
                <ListBox.Section key={cat}>
                  <Header>{cat}</Header>
                  {list.map((b) => (
                    <ListBox.Item key={b.type} id={b.type} textValue={b.label}>
                      {b.label}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox.Section>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
        <Button type="button" size="sm" variant="secondary" onPress={addBlock}>
          <PlusIcon className="size-4" />
          Add block
        </Button>
        {picked?.description && <span className="text-xs text-muted">{picked.description}</span>}
      </div>
    </div>
  );
}
