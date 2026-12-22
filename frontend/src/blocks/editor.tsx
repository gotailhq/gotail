// BlockEditor edits one block, and StreamEditor the list of blocks of a stream field. They
// share a file because each contains the other.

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

// BlockEditor picks the editor by view.kind. excludePageId is the page being edited, which
// page choosers must not offer.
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
  // A script's editor replaces the built-in one.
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
      return <PrimitiveEditor kind={view.kind} value={value} onChange={onChange} view={view} />;
    case "regex":
      // The value is an object, because it also carries the pattern.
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

// FLIP animation: after a change each card is moved back to where it was drawn, and then
// transitions to its new place.
const FLIP_MS = 250;
const EXIT_MS = 160;
// The same as the card's duration-200 classes.
const COLLAPSE_MS = 200;
const SNAP_MARGIN = 10;
// HeroUI's --ease-out-quart.
const EASE = "cubic-bezier(0.165, 0.84, 0.44, 1)";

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
  excludePageId?: number;
}) {
  const [pickType, setPickType] = useState(allowed[0]?.type ?? "");
  // The card being dragged. Pointer events are used instead of HTML5 drag-and-drop, whose
  // drag image cannot be styled and is unreliable.
  const [dragUid, setDragUid] = useState<number | null>(null);
  // The dragged card's size, for the card and its placeholder.
  const [dragSize, setDragSize] = useState<{ w: number; h: number } | null>(null);
  // Cards playing their exit animation, before they are removed.
  const [leaving, setLeaving] = useState<Set<number>>(new Set());
  const [collapsed, setCollapsed] = useState<Set<number>>(() => new Set());

  // One id per item, in the same order as items. They are React keys that survive a
  // reorder, and are never saved.
  const uidCounter = useRef(0);
  const [uids, setUids] = useState<number[]>(() => items.map(() => ++uidCounter.current));

  const cardEls = useRef(new Map<number, HTMLLIElement>());
  // The dragged card's placeholder, kept apart because it has the same uid as the card.
  const placeholderEls = useRef(new Map<number, HTMLLIElement>());
  const prevTops = useRef(new Map<number, number>()); // document-relative top per uid
  // Where each card is drawn just before a change, possibly mid-animation. FLIP starts
  // there, so that quick reorders do not jump.
  const flipOrigins = useRef(new Map<number, number>());
  const flipRafs = useRef(new Map<number, number>()); // uid -> pending rAF id
  const itemsRef = useRef(items);
  const uidsRef = useRef(uids);
  const firstPass = useRef(true);
  // Set while the editor is hidden: the next visible pass records positions and does not
  // animate.
  const resyncNext = useRef(false);
  const editorRef = useRef<HTMLDivElement>(null);
  // The grab point and the latest pointer position. They are refs, so that a pointermove
  // costs no render.
  const dragStart = useRef<{ uid: number; x: number; y: number; dx: number; dy: number; cy: number } | null>(null);
  const dragPos = useRef<{ x: number; y: number } | null>(null);
  const floatRef = useRef<HTMLLIElement | null>(null);
  // The order before the drag, which Esc restores.
  const dragSnapshot = useRef<{ uids: number[]; items: StreamItem[] } | null>(null);
  const collapseAnimUntil = useRef(0);
  const collapseToken = useRef(0);

  // The list was changed from outside, for example by loading the form.
  useEffect(() => {
    if (uids.length !== items.length) {
      setUids(items.map(() => ++uidCounter.current));
      setCollapsed(new Set());
    }
  }, [items]); // eslint-disable-line react-hooks/exhaustive-deps

  const toggleCollapsed = (uid: number) => {
    // A CSS transition moves the cards below, and FLIP would measure them halfway. So it
    // pauses until the transition ends.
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

  // The editor is in a tab hidden with display: none, where every card measures 0.
  const notOnScreen = () => editorRef.current !== null && editorRef.current.offsetParent === null;

  // The FLIP pass. Positions are relative to the document, so that scrolling is not a
  // move.
  useLayoutEffect(() => {
    itemsRef.current = items;
    uidsRef.current = uids;
    if (notOnScreen()) {
      resyncNext.current = true;
      return;
    }
    const seen = new Set<number>();
    const entries: [number, HTMLLIElement][] = [];
    for (const [uid, el] of cardEls.current) {
      // The pointer places the dragged card.
      if (uid === dragUid) continue;
      entries.push([uid, el]);
    }
    for (const [uid, el] of placeholderEls.current) entries.push([uid, el]);
    const holdFlip = resyncNext.current || performance.now() < collapseAnimUntil.current;
    resyncNext.current = false;
    for (const [uid, el] of entries) {
      if (!el.isConnected) continue;
      const top = el.getBoundingClientRect().top + window.scrollY;
      const prev = flipOrigins.current.get(uid) ?? prevTops.current.get(uid);
      if (!firstPass.current && !reduceMotion && !holdFlip) {
        if (prev !== undefined && Math.abs(prev - top) > 0.5) {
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
          // A new card.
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

  // Put the dragged card back under the pointer after every render.
  useLayoutEffect(() => {
    const el = floatRef.current;
    const s = dragStart.current;
    const p = dragPos.current;
    if (!el || !s || !p) return;
    el.style.transform = `translate3d(${p.x - s.dx}px, ${p.y - s.dy}px, 0)`;
  });

  // Record the current positions without animating.
  const resyncPrevTops = () => {
    flipOrigins.current.clear();
    if (notOnScreen()) {
      resyncNext.current = true;
      return;
    }
    for (const [uid, el] of cardEls.current) {
      if (uid === dragUid || !el.isConnected) continue;
      prevTops.current.set(uid, el.getBoundingClientRect().top + window.scrollY);
    }
  };

  const captureFlipOrigins = () => {
    if (notOnScreen()) return;
    for (const [uid, el] of cardEls.current) {
      if (!el.isConnected) continue;
      flipOrigins.current.set(uid, el.getBoundingClientRect().top + window.scrollY);
    }
  };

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
    // Focus the new block's first input.
    requestAnimationFrame(() => {
      cardEls.current.get(uid)?.querySelector<HTMLElement>("input, textarea, [contenteditable='true'], select")?.focus();
    });
  };

  const removeAt = (uid: number) => {
    if (leaving.has(uid)) return;
    setLeaving((prev) => new Set(prev).add(uid));
    // Remove it once the exit animation has played.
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

  // Move the dragged card to the slot nearest its centre. It has to pass a neighbour's
  // middle by SNAP_MARGIN, or it would flicker between two slots there. The order is read
  // from refs, because several pointer events can arrive between two renders.
  const snapToPointer = (clientY: number) => {
    if (dragUid === null) return;
    const started = dragStart.current;
    if (!started) return;
    const uidsNow = uidsRef.current;
    const itemsNow = itemsRef.current;
    const k = uidsNow.indexOf(dragUid);
    if (k === -1) return;
    const y = clientY + started.cy + window.scrollY;
    // The middles of the other cards, in list order. The free slot is between k-1 and k.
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
    // Forget the floating position, so that the card fades in where it lands.
    prevTops.current.delete(uid);
    flipOrigins.current.delete(uid);
    if (!commit && snap && snap.uids.join(",") !== uidsRef.current.join(",")) {
      captureFlipOrigins();
      setUids(snap.uids);
      onChange(snap.items);
    }
  };

  const onCardPointerDown = (uid: number) => (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    const grip = (e.target as HTMLElement).closest("[data-drag-grip]");
    if (!grip) return;
    const el = cardEls.current.get(uid);
    if (!el) return;
    // The grip of a nested stream's card must not drag the card around it too.
    if (grip.closest("[data-block-card]") !== el) return;
    const r = el.getBoundingClientRect();
    dragStart.current = {
      uid,
      x: e.clientX,
      y: e.clientY,
      dx: e.clientX - r.left,
      dy: e.clientY - r.top,
      // From the pointer to the card's centre, which decides the slot. A tall card grabbed
      // by its header would otherwise jump as soon as the drag starts.
      cy: r.top + r.height / 2 - e.clientY,
    };
    setDragSize({ w: r.width, h: r.height });
    dragPos.current = { x: e.clientX, y: e.clientY };
  };

  // On the window, so that a drag keeps working outside the list.
  useEffect(() => {
    const onMove = (e: PointerEvent) => {
      const s = dragStart.current;
      if (!s) return;
      // Within 4px it is still a click.
      if (dragUid === null) {
        if (Math.hypot(e.clientX - s.x, e.clientY - s.y) < 4) return;
        dragSnapshot.current = { uids: uidsRef.current, items: itemsRef.current };
        setDragUid(s.uid);
      }
      dragPos.current = { x: e.clientX, y: e.clientY };
      placeFloat();
      // Scroll the page when the pointer is near an edge.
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
              {/* Where the dragged card will land. */}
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
                        position: "fixed",
                        left: 0,
                        top: 0,
                        width: dragSize.w,
                        margin: 0,
                        zIndex: 50,
                        pointerEvents: "none",
                        // FLIP leaves a transition on the card, which would make it fly
                        // in from the corner.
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
              <div
                data-block-header
                className={`flex items-center justify-between gap-2 transition-[margin] duration-200 ease-[var(--ease-out-quart)] motion-reduce:transition-none ${
                  isCollapsed ? "" : "mb-2"
                }`}
              >
                <span className="flex min-w-0 items-center gap-2 text-sm font-semibold">
                  <span
                    data-drag-grip
                    // Dragging must not select text.
                    onMouseDown={(e) => e.preventDefault()}
                    className={`grid size-6 shrink-0 cursor-grab place-items-center rounded text-muted select-none ${
                      dragUid === uid ? "cursor-grabbing" : ""
                    }`}
                    title="Drag to reorder"
                  >
                    <GripIcon className="size-4" />
                  </span>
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
              {/* The body stays mounted while collapsed, and inert takes it out of the tab
                  order. .ring-room leaves space for focus rings, but would show the top of
                  the first field of a collapsed block. */}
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
