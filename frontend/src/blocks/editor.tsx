// BlockEditor edits one block, and StreamEditor the list of blocks of a stream field. They
// share a file because each contains the other.

import { Fragment, memo, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Button, Checkbox, Header, Input, Label, ListBox, Select } from "@heroui/react";
import type { BlockField, BlockView } from "../types";
import { PrimitiveEditor } from "./primitives";
import { RichTextEditor } from "./richtext";
import { PageChooser, MediaChooser, SnippetChooser } from "./choosers";
import { RawJsonEditor } from "./rawjson";
import { ExtensionBlockEditor, useBlockEditor } from "../extensions";
import { afterPaint, useLatest } from "../hooks";
import { defaultBlockValue, initialBlockValue, textOf, type StreamItem } from "./streamfield";
import { ChevronDownIcon, ChevronUpIcon, CloseIcon, GripIcon, PlusIcon } from "../icons";
import { originsOf } from "../mergeblocks";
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
  const v = value ?? {};
  const newest = useLatest(v);
  const setPart = (part: Record<string, any>) => onChange((newest.current = { ...newest.current, ...part }));
  const custom = useBlockEditor(view.type);
  if (custom) return <ExtensionBlockEditor spec={custom} value={value} onChange={onChange} />;

  switch (view.kind) {
    case "text":
    case "email":
    case "url":
    case "regex":
    case "textarea":
    case "number":
    case "decimal":
    case "checkbox":
    case "date":
    case "time":
    case "datetime":
      return <PrimitiveEditor kind={view.kind} value={value} onChange={onChange} view={view} />;
    case "rich_text":
      return (
        <RichTextEditor html={typeof v === "string" ? v : ""} onChange={onChange} label={view.label} name="html" features={view.features} />
      );
    case "raw_html":
      return (
        <textarea
          aria-label={view.label}
          className="mt-1 min-h-24 w-full rounded-lg border border-border bg-field p-3 font-mono text-xs text-foreground"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "embed":
      return (
        <Input
          type="url"
          aria-label={view.label}
          className="mt-1 w-full"
          placeholder="https://www.youtube.com/watch?v=…"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "choice":
      return (
        <Select aria-label={view.label} className="mt-1 w-full" name={`choice-${view.type}`} value={typeof v === "string" ? v : ""} placeholder="— Choose —" onChange={(nv) => onChange(String(nv ?? ""))}>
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
          onChange={(type, id) => setPart({ snippet_type: type, snippet_id: id })}
          types={view.snippet_types}
        />
      );
    case "struct":
      const fieldValues = (view.fields ?? []).map((f: BlockField) => {
        // Not the declared default: it is for new blocks, and is not what the site shows.
        return v[f.name] ?? (f.block ? defaultBlockValue(f.block.kind) : undefined);
      });
      return (
        <div className="mt-1 space-y-3">
          {(view.fields ?? []).map((f: BlockField, i: number) => (
            <div key={f.name}>
              <Label className="block text-sm font-medium">{f.label}</Label>
              {f.kind ? (
                <PrimitiveEditor kind={f.kind} value={fieldValues[i]} onChange={(nv) => setPart({ [f.name]: nv })} name={f.label} />
              ) : f.block ? (
                <BlockEditor
                  view={{ ...f.block, label: f.label }}
                  value={fieldValues[i]}
                  onChange={(nv) => setPart({ [f.name]: nv })}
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
          onChange={(items) => setPart({ items })}
          nested
          excludePageId={excludePageId}
        />
      );
    default:
      return <RawJsonEditor value={v} onChange={onChange} />;
  }
}

const SLIDE_MS = 250;
const EXIT_MS = 160;
const SNAP_MARGIN = 10;
// HeroUI's --ease-out-quart.
const EASE = "cubic-bezier(0.165, 0.84, 0.44, 1)";

const reduceMotion =
  typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;

const topOf = (el: Element) => el.getBoundingClientRect().top + window.scrollY; // scrolling is not a move

// slide moves a card from where it was drawn to its new place, also in the middle of another slide.
function slide(el: Element, from: number) {
  for (const running of el.getAnimations()) if (running.id === "slide") running.cancel();
  const by = from - topOf(el);
  if (Math.abs(by) > 0.5) el.animate([{ transform: `translateY(${by}px)` }, { transform: "none" }], { id: "slide", duration: SLIDE_MS, easing: EASE });
}

function fadeOutCopyOf(card: HTMLElement) {
  const { offsetLeft, offsetTop, offsetWidth, offsetParent } = card;
  const copy = card.cloneNode(true) as HTMLElement;
  copy.inert = true;
  copy.removeAttribute("data-block-card");
  copy.style.cssText = `position: absolute; left: ${offsetLeft}px; top: ${offsetTop}px; width: ${offsetWidth}px; margin: 0`;
  offsetParent!.append(copy);
  copy.animate([{}, { opacity: 0, transform: "translateY(-8px) scale(0.97)" }], { duration: EXIT_MS, easing: EASE }).onfinish = () => copy.remove();
}

type Card = {
  uid: number;
  item: StreamItem;
  act: {
    current: {
      itemOf: (uid: number) => StreamItem | undefined;
      add: (type: string) => void;
      move: (uid: number, by: number) => void;
      remove: (uid: number) => void;
      toggle: (uid: number) => void;
      change: (uid: number, value: unknown) => void;
    };
  };
};

// Memoized, as is CardBody: a key in one block must not draw all the others again.
const CardHeader = memo(function CardHeader({ uid, type, label, isFirst, isLast, isCollapsed, isDragging, act }: Omit<Card, "item"> & {
  type: string;
  label: string;
  isFirst: boolean;
  isLast: boolean;
  isCollapsed: boolean;
  isDragging: boolean;
}) {
  return (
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
          className={`grid size-6 shrink-0 cursor-grab touch-none place-items-center rounded text-muted select-none ${isDragging ? "cursor-grabbing" : ""}`}
          title="Drag to reorder"
        >
          <GripIcon className="size-4" />
        </span>
        <button
          type="button"
          onClick={() => act.current.toggle(uid)}
          aria-expanded={!isCollapsed}
          title={isCollapsed ? "Expand block" : "Collapse block"}
          className="min-w-0 cursor-pointer truncate text-left hover:text-accent-soft-foreground"
        >
          {label}
        </button>
      </span>
      <span className="flex shrink-0 items-center gap-1">
        <BlockActions read={() => ({ id: uid, label, type, value: act.current.itemOf(uid) })} />
        <IconAction label="Move up" icon={<ChevronUpIcon className="size-4" />} isDisabled={isFirst} onPress={() => act.current.move(uid, -1)} />
        <IconAction label="Move down" icon={<ChevronDownIcon className="size-4" />} isDisabled={isLast} onPress={() => act.current.move(uid, 1)} />
        <IconAction label="Remove block" icon={<CloseIcon className="size-4" />} onPress={() => act.current.remove(uid)} />
      </span>
    </div>
  );
});

const CardBody = memo(function CardBody({ uid, item, view, excludePageId, act }: Card & { view?: BlockView; excludePageId: number }) {
  if (!view) return <p className="mt-2 text-xs text-danger-soft-foreground">Unknown block type “{item.type}”</p>;
  return <BlockEditor view={view} value={item.value ?? initialBlockValue(view)} excludePageId={excludePageId} onChange={(value) => act.current.change(uid, value)} />;
});

const AddBlock = memo(function AddBlock({ allowed, isNested, act }: { allowed: BlockView[]; isNested: boolean; act: Card["act"] }) {
  const [type, setType] = useState(allowed[0]?.type ?? "");
  const picked = allowed.find((b) => b.type === type);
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

  return (
    <div className={`flex flex-wrap items-center gap-2 ${isNested ? "mt-3" : "mt-4"}`}>
      <Select className="w-auto min-w-48" name="block-type" value={type} onChange={(v) => setType(String(v ?? ""))}>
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
      <Button type="button" size="sm" variant="secondary" onPress={() => act.current.add(type)}>
        <PlusIcon className="size-4" />
        Add block
      </Button>
      {picked?.description && <span className="text-xs text-muted">{picked.description}</span>}
    </div>
  );
});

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
  // The card being dragged. Pointer events are used instead of HTML5 drag-and-drop, whose
  // drag image cannot be styled and is unreliable.
  const [dragUid, setDragUid] = useState<number | null>(null);
  const [dragSize, setDragSize] = useState<{ w: number; h: number } | null>(null);
  const [collapsed, setCollapsed] = useState<Set<number>>(() => new Set());

  const editorRef = useRef<HTMLDivElement>(null);
  const cardEls = useRef(new Map<number, HTMLLIElement>());
  // The dragged card's placeholder, kept apart because it has the same uid as the card.
  const placeholderEls = useRef(new Map<number, HTMLLIElement>());
  const places = useRef<Map<number, number>>(null); // of the cards, just before a change
  const shown = useRef<Set<number>>(null);
  const list = useRef<HTMLOListElement>(null);
  const rememberPlaces = () => {
    places.current = new Map([...cardEls.current].map(([uid, el]) => [uid, topOf(el)]));
    const { style } = list.current!;
    style.overflowAnchor = "none"; // or the browser scrolls with the card that it wants to keep in view
    afterPaint(() => (style.overflowAnchor = ""));
  };
  // The order before the drag, which Esc restores.
  const dragSnapshot = useRef<{ uids: number[]; items: StreamItem[] } | null>(null);

  // One id per item, in the same order as items. They are React keys that survive a
  // reorder, and are never saved.
  const uidCounter = useRef(0);
  const [known, setKnown] = useState<{ items: StreamItem[]; uids: number[] }>({ items: [], uids: [] });
  // Other items than the editor has sent come from outside, such as a newer version.
  if (items !== known.items && textOf(items) !== textOf(known.items)) {
    dragSnapshot.current = null;
    setKnown({ items, uids: originsOf(known.items, items).map((i) => known.uids[i] ?? ++uidCounter.current) });
  }
  const { uids } = known;
  const itemsRef = useRef(items);
  const uidsRef = useRef(uids);
  const send = (items: StreamItem[], uids: number[]) => {
    [itemsRef.current, uidsRef.current] = [items, uids];
    setKnown({ items, uids });
    onChange(items);
  };

  // The grab point and the latest pointer position. They are refs, so that a pointermove
  // costs no render.
  const dragStart = useRef<{ uid: number; x: number; y: number; dx: number; dy: number; cy: number } | null>(null);
  const dragPos = useRef<{ x: number; y: number } | null>(null);
  const floatRef = useRef<HTMLLIElement | null>(null);

  const toggleCollapsed = (uid: number) =>
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (!next.delete(uid)) next.add(uid);
      return next;
    });

  useLayoutEffect(() => {
    [itemsRef.current, uidsRef.current] = [known.items, uids];
  });

  // After a change of one's own the cards slide to their new places. A new one fades in. A hidden tab has them all at 0.
  useLayoutEffect(() => {
    const [from, before] = [places.current, shown.current];
    [places.current, shown.current] = [null, new Set(uids)];
    if (!before || reduceMotion || !editorRef.current?.offsetParent) return;
    for (const [uid, el] of [...cardEls.current, ...placeholderEls.current]) {
      const was = from?.get(uid);
      if (el === floatRef.current) {
        for (const running of el.getAnimations()) running.cancel(); // or it would not follow the pointer
      } else if (!before.has(uid)) {
        el.classList.add("block-enter");
        el.addEventListener("animationend", () => el.classList.remove("block-enter"), { once: true });
      } else if (was !== undefined) slide(el, was);
    }
  }, [uids, dragUid]);

  useLayoutEffect(() => {
    const el = floatRef.current;
    const s = dragStart.current;
    const p = dragPos.current;
    if (!el || !s || !p) return;
    el.style.transform = `translate3d(${p.x - s.dx}px, ${p.y - s.dy}px, 0)`;
  });

  const add = (type: string) => {
    const view = allowed.find((b) => b.type === type);
    if (!view) return;
    const uid = ++uidCounter.current;
    rememberPlaces();
    send([...known.items, { type: view.type, value: initialBlockValue(view) }], [...uids, uid]);
    requestAnimationFrame(() => {
      cardEls.current.get(uid)?.querySelector<HTMLElement>("input, textarea, [contenteditable='true'], select")?.focus();
    });
  };

  const removeAt = (uid: number) => {
    if (!reduceMotion) fadeOutCopyOf(cardEls.current.get(uid)!);
    rememberPlaces();
    send(itemsRef.current.filter((_, i) => uidsRef.current[i] !== uid), uidsRef.current.filter((x) => x !== uid));
  };

  const move = (uid: number, by: number) => {
    const from = uids.indexOf(uid);
    const to = from + by;
    if (from === -1 || to < 0 || to >= uids.length) return;
    rememberPlaces();
    const moved = <T,>(list: T[]) => {
      const next = [...list];
      next.splice(to, 0, ...next.splice(from, 1));
      return next;
    };
    send(moved(known.items), moved(uids));
  };

  const changeOne = (uid: number, value: unknown) =>
    send(itemsRef.current.map((item, i) => (uidsRef.current[i] === uid ? { type: item.type, value } : item)), uidsRef.current);

  const act = useLatest<Card["act"]["current"]>({ itemOf: (uid) => known.items[uids.indexOf(uid)], add, move, remove: removeAt, toggle: toggleCollapsed, change: changeOne });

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
    const without = uidsNow.filter((x) => x !== dragUid);
    const at = Math.max(0, Math.min(p, without.length));
    const next = [...without];
    next.splice(at, 0, dragUid);
    if (next.join(",") === uidsNow.join(",")) return; // already there
    rememberPlaces();
    send(next.map((uid) => itemsNow[uidsNow.indexOf(uid)]), next);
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
    if (!commit && snap && snap.uids.join(",") !== uidsRef.current.join(",")) {
      rememberPlaces();
      send(snap.items, snap.uids);
    } else shown.current?.delete(uid); // it fades in where it lands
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

  return (
    <div ref={editorRef} className={nested ? "relative" : "relative mt-1"}>
      {items.length === 0 && (
        <div className="block-enter rounded-xl border border-dashed border-border bg-surface-secondary p-4 text-sm text-muted">
          No blocks yet — pick a block type below to add one.
        </div>
      )}
      <ol ref={list} className="space-y-3">
        {known.items.map((item, i) => {
          const uid = uids[i];
          const view = allowed.find((b) => b.type === item.type);
          const isDragging = dragUid === uid;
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
                        transform: `translate3d(${pos.x - grab.dx}px, ${pos.y - grab.dy}px, 0)`,
                      }
                    : undefined
                }
                className={`stream-card rounded-xl border p-3 ${
                  isDragging
                    ? "border-accent bg-surface shadow-xl"
                    : "border-border bg-surface shadow-sm"
                }`}
              >
                <CardHeader
                  uid={uid}
                  type={item.type}
                  label={view?.label ?? item.type}
                  isFirst={i === 0}
                  isLast={i === items.length - 1}
                  isCollapsed={isCollapsed}
                  isDragging={isDragging}
                  act={act}
                />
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
                    <CardBody uid={uid} item={item} view={view} excludePageId={excludePageId} act={act} />
                  </div>
                </div>
              </li>
            </Fragment>
          );
        })}
      </ol>
      <AddBlock allowed={allowed} isNested={nested} act={act} />
    </div>
  );
}
