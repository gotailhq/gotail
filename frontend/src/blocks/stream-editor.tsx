// The list of blocks of a stream field: adding, moving, dragging and removing them.

import { createContext, Fragment, memo, useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type PointerEvent, type ReactNode } from "react";
import { Button, Header, ListBox, Select } from "@heroui/react";
import { BlockEditor } from "./block-editor";
import { initialBlockValue, type StreamItem, textOf } from "./streamfield";
import { IconAction } from "../buttons";
import { BlockActions } from "../action-buttons";
import { count } from "../format";
import { useLatest } from "../hooks";
import { ChevronDownIcon, ChevronUpIcon, CloseIcon, GripIcon, PlusIcon } from "../icons";
import { originsOf } from "../mergeblocks";
import { EASE, moved, reduceMotion, useSorting } from "../sorting";
import { toast } from "../toast";
import type { BlockView } from "../types";

const EXIT_MS = 160;

// Refusal is why the server has refused the list of blocks, and the field that it is.
export const Refusal = createContext({ field: "", why: "" });
const FINE = { field: "", why: "" };

// refusedIn finds the block that a refusal names, such as "Body is not valid: block 2 (Box): Parts: block 1 (Short text): ...". What
// follows can be about a block inside of it.
function refusedIn({ field, why }: typeof FINE) {
  const found = /\bblock (\d+) \(.*?\): /.exec(why);
  return found && { at: Number(found[1]) - 1, inside: { field, why: why.slice(found.index + found[0].length) } };
}

// RefusedPart is for a field of a struct block. It hands a refusal on only when that begins with its label.
export function RefusedPart({ label, children }: { label: string; children: ReactNode }) {
  const { field, why } = useContext(Refusal);
  const rest = why.startsWith(`${label}: `) ? why.slice(label.length + 2) : "";
  const inside = useMemo(() => (rest ? { field, why: rest } : FINE), [field, rest]);
  return <Refusal value={inside}>{children}</Refusal>;
}

export function StreamEditor({
  label,
  allowed,
  items: given,
  onChange,
  nested = false,
  excludePageId = 0,
}: {
  label: string;
  allowed: BlockView[];
  items: StreamItem[];
  onChange: (items: StreamItem[]) => void;
  nested?: boolean;
  excludePageId?: number;
}) {
  // A block of a type that is not offered here, such as one from a script, is not shown. The server refuses it.
  const isAllowed = (item: StreamItem) => allowed.some((b) => b.type === item.type);
  const items = given.every(isAllowed) ? given : given.filter(isAllowed);
  const [collapsed, setCollapsed] = useState<Set<number>>(() => new Set());

  const shown = useRef<Set<number>>(null);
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

  const sorting = useSorting({
    ids: uids,
    onStart: () => (dragSnapshot.current = { uids: uidsRef.current, items: itemsRef.current }),
    onMove: (from, to) => send(moved(itemsRef.current, from, to), moved(uidsRef.current, from, to)),
    onEnd: (uid, isDropped) => {
      const snap = dragSnapshot.current;
      dragSnapshot.current = null;
      if (!isDropped && snap && snap.uids.join(",") !== uidsRef.current.join(",")) {
        sorting.remember();
        send(snap.items, snap.uids);
      } else shown.current?.delete(uid); // it fades in where it lands
    },
  });
  const { lifted } = sorting;
  const refusal = useContext(Refusal);
  const refused = useMemo(() => refusedIn(refusal), [refusal]);
  const [said, say] = useState(""); // what has become of a block, for a screen reader
  const labelOf = (item: StreamItem) => allowed.find((b) => b.type === item.type)!.label;

  const toggleCollapsed = (uid: number) =>
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (!next.delete(uid)) next.add(uid);
      return next;
    });

  useLayoutEffect(() => {
    [itemsRef.current, uidsRef.current] = [known.items, uids];
  });

  // A new card fades in, but not those that the editor opens with. A hidden tab shows nothing.
  useLayoutEffect(() => {
    const before = shown.current;
    shown.current = new Set(uids);
    if (!before || reduceMotion) return;
    for (const uid of uids) {
      const el = sorting.items.get(uid);
      if (!el?.offsetParent || before.has(uid) || uid === lifted?.id) continue;
      el.classList.add("block-enter");
      el.addEventListener("animationend", () => el.classList.remove("block-enter"), { once: true });
    }
  }, [uids, lifted]);

  // At an end one arrow is off. The keyboard goes to the other, and never to the button that removes the block.
  const atEnd = useRef<number>(undefined);
  useLayoutEffect(() => {
    const card = atEnd.current !== undefined && sorting.items.get(atEnd.current);
    atEnd.current = undefined;
    if (card) card.querySelector<HTMLElement>("button[aria-label^='Move']:enabled")?.focus();
  }, [uids]);

  const add = (type: string) => {
    const view = allowed.find((b) => b.type === type);
    if (!view) return;
    const uid = ++uidCounter.current;
    sorting.remember();
    send([...known.items, { type: view.type, value: initialBlockValue(view) }], [...uids, uid]);
    const before = document.activeElement;
    const focus = () => {
      const card = sorting.items.get(uid);
      const isDrawn = card && !card.querySelector(".animate-pulse");
      const field = card?.querySelector<HTMLElement>("input, textarea, [contenteditable='true'], select") ?? (isDrawn && card.querySelector<HTMLElement>(".ring-room button")); // to choose something with
      if (field) field.focus();
      else if (!isDrawn && document.activeElement === before) requestAnimationFrame(focus);
    };
    requestAnimationFrame(focus);
  };

  const offer = useRef<() => void>(undefined); // takes away the last message with an Undo
  useEffect(() => () => offer.current?.(), []);

  const removeAt = (uid: number) => {
    if (!reduceMotion) fadeOutCopyOf(sorting.items.get(uid)!);
    const at = uidsRef.current.indexOf(uid);
    const item = itemsRef.current[at];
    sorting.remember();
    send(itemsRef.current.filter((_, i) => i !== at), uidsRef.current.filter((x) => x !== uid));
    const view = allowed.find((b) => b.type === item.type);
    if (view && textOf(item.value) === textOf(initialBlockValue(view))) return say(`${labelOf(item)} removed, ${count(uidsRef.current.length, "block")} left`);
    const putInto = <T,>(list: T[], one: T) => [...list.slice(0, at), one, ...list.slice(at)];
    const undo = () => {
      sorting.remember();
      send(putInto(itemsRef.current, item), putInto(uidsRef.current, uid));
      say(`${labelOf(item)} is back, ${at + 1} of ${uidsRef.current.length}`);
      requestAnimationFrame(() => sorting.items.get(uid)?.querySelector<HTMLElement>("[data-block-header] button")?.focus());
    };
    offer.current?.();
    offer.current = toast("ok", "Block removed", { action: { label: "Undo", run: undo } });
  };

  const move = (uid: number, by: number) => {
    const from = uids.indexOf(uid);
    const to = from + by;
    if (from === -1 || to < 0 || to >= uids.length) return;
    sorting.remember();
    say(`${labelOf(known.items[from])}, ${to + 1} of ${uids.length}`);
    send(moved(known.items, from, to), moved(uids, from, to));
    if (to === 0 || to === uids.length - 1) atEnd.current = uid;
  };

  const changeOne = (uid: number, value: unknown) =>
    send(itemsRef.current.map((item, i) => (uidsRef.current[i] === uid ? { type: item.type, value } : item)), uidsRef.current);

  const act = useLatest<Card["act"]["current"]>({ itemOf: (uid) => known.items[uids.indexOf(uid)], add, move, remove: removeAt, toggle: toggleCollapsed, change: changeOne, grab: sorting.grab });

  return (
    <div className={nested ? "relative" : "relative mt-1"}>
      {items.length === 0 && (
        <div className="block-enter rounded-xl border border-dashed border-border bg-surface-secondary p-4 text-sm text-muted">
          No blocks yet — pick a block type below to add one.
        </div>
      )}
      <ol ref={sorting.listRef} aria-label={label} className="space-y-3">
        {known.items.map((item, i) => {
          const uid = uids[i];
          const view = allowed.find((b) => b.type === item.type)!;
          const isDragging = lifted?.id === uid;
          const isCollapsed = collapsed.has(uid);
          const isRefused = refused?.at === i;
          return (
            <Fragment key={uid}>
              {/* Where the dragged card will land. */}
              {isDragging && (
                <li
                  key="placeholder"
                  aria-hidden="true"
                  ref={sorting.gapRef}
                  className="rounded-xl border-2 border-dashed border-accent bg-accent-soft/40"
                  style={{ height: lifted.height }}
                />
              )}
              <li
                key="card"
                data-block-card
                data-refused={isRefused || undefined}
                data-field={isRefused ? refusal.field : undefined}
                ref={sorting.itemRef(uid)}
                style={isDragging ? { position: "fixed", left: 0, top: 0, width: lifted.width, margin: 0, zIndex: 50, pointerEvents: "none" } : undefined}
                className={`stream-card rounded-xl border p-3 ${
                  isDragging
                    ? "border-accent bg-surface shadow-xl"
                    : "border-border bg-surface shadow-sm"
                }`}
              >
                <CardHeader
                  uid={uid}
                  type={item.type}
                  label={labelOf(item)}
                  place={`Block ${i + 1} of ${items.length}`}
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
                    <Refusal value={isRefused ? refused.inside : FINE}>
                      <CardBody uid={uid} item={item} view={view} excludePageId={excludePageId} act={act} />
                    </Refusal>
                  </div>
                </div>
              </li>
            </Fragment>
          );
        })}
      </ol>
      <AddBlock allowed={allowed} isNested={nested} act={act} />
      <p role="status" className="sr-only">
        {said}
      </p>
    </div>
  );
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
      grab: (uid: number, e: PointerEvent) => void;
    };
  };
};

// Memoized, as is CardBody: a key in one block must not draw all the others again.
const CardHeader = memo(function CardHeader({ uid, type, label, place, isFirst, isLast, isCollapsed, isDragging, act }: Head & {
  place: string;
  isCollapsed: boolean;
  isDragging: boolean;
}) {
  return (
    <div
      data-block-header
      className={`flex flex-wrap items-center justify-between gap-x-2 transition-[margin] duration-200 ease-[var(--ease-out-quart)] motion-reduce:transition-none ${
        isCollapsed ? "" : "mb-2"
      }`}
    >
      {/* Without room for its name the buttons go below it. */}
      <span className="flex min-w-28 flex-1 items-center gap-2 text-sm font-semibold">
        <span
          onPointerDown={(e) => act.current.grab(uid, e)}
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
          aria-description={place}
          title={isCollapsed ? "Expand block" : "Collapse block"}
          className="-my-1.5 min-w-0 cursor-pointer truncate py-1.5 text-left hover:text-accent-soft-foreground"
        >
          {label}
        </button>
      </span>
      <CardButtons uid={uid} type={type} label={label} isFirst={isFirst} isLast={isLast} act={act} />
    </div>
  );
});

type Head = Omit<Card, "item"> & { type: string; label: string; isFirst: boolean; isLast: boolean };

// Apart from the header, which is drawn again for all blocks when one of them comes or goes.
const CardButtons = memo(function CardButtons({ uid, type, label, isFirst, isLast, act }: Head) {
  return (
    <span className="ml-auto flex shrink-0 items-center gap-1">
      <BlockActions read={() => ({ id: uid, label, type, value: act.current.itemOf(uid) })} />
      <IconAction label="Move up" of={label} icon={<ChevronUpIcon className="size-4" />} isDisabled={isFirst} onPress={() => act.current.move(uid, -1)} />
      <IconAction label="Move down" of={label} icon={<ChevronDownIcon className="size-4" />} isDisabled={isLast} onPress={() => act.current.move(uid, 1)} />
      <IconAction label="Remove block" of={label} icon={<CloseIcon className="size-4" />} onPress={() => act.current.remove(uid)} />
    </span>
  );
});

const CardBody = memo(function CardBody({ uid, item, view, excludePageId, act }: Card & { view: BlockView; excludePageId: number }) {
  return <BlockEditor view={view} value={item.value ?? initialBlockValue(view)} excludePageId={excludePageId} onChange={(value) => act.current.change(uid, value)} />;
});

const AddBlock = memo(function AddBlock({ allowed, isNested, act }: { allowed: BlockView[]; isNested: boolean; act: Card["act"] }) {
  const [type, setType] = useState(allowed[0]?.type ?? "");
  const picked = allowed.find((b) => b.type === type);
  const hint = useId();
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
      <Select className="w-auto min-w-48" name="block-type" aria-label="Block type" value={type} onChange={(v) => setType(String(v ?? ""))}>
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
      <Button type="button" size="sm" variant="secondary" aria-describedby={hint} onPress={() => act.current.add(type)}>
        <PlusIcon className="size-4" />
        Add block
      </Button>
      <span id={hint} className="text-xs text-muted">
        {picked?.description}
      </span>
    </div>
  );
});

function fadeOutCopyOf(card: HTMLElement) {
  const { offsetLeft, offsetTop, offsetWidth, offsetParent } = card;
  const copy = card.cloneNode(true) as HTMLElement;
  copy.inert = true;
  copy.removeAttribute("data-block-card");
  copy.style.cssText = `position: absolute; left: ${offsetLeft}px; top: ${offsetTop}px; width: ${offsetWidth}px; margin: 0`;
  offsetParent!.append(copy);
  copy.animate([{}, { opacity: 0, transform: "translateY(-8px) scale(0.97)" }], { duration: EXIT_MS, easing: EASE }).onfinish = () => copy.remove();
}
