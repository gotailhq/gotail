// The list of blocks of a stream field: adding, moving, dragging and removing them.

import { createContext, Fragment, memo, startTransition, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type Dispatch, type PointerEvent, type ReactNode, type SetStateAction } from "react";
import { Button, Dropdown, Label } from "@heroui/react";
import { AddButton, NoBlocks, Place, Plus, showNearby } from "./add-block";
import { BlockEditor } from "./block-editor";
import { BlockIcon } from "./block-icons";
import { Gist } from "./gist";
import { ReadOnly } from "./richtext";
import { initialBlockValue, type StreamItem, textOf } from "./streamfield";
import { IconAction } from "../buttons";
import { BlockActions } from "../action-buttons";
import { count } from "../format";
import { useLatest } from "../hooks";
import { useIsBack } from "../opening";
import { ChevronDownIcon, ChevronUpIcon, CloseIcon, CopyIcon, EllipsisIcon, GripIcon, PlusIcon } from "../icons";
import { originsOf } from "../mergeblocks";
import { EASE, moved, reduceMotion, useSorting } from "../sorting";
import { toast } from "../toast";
import type { BlockView } from "../types";

const EXIT_MS = 160;
const AT_ONCE = 15; // more than a window has room for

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
  // Below which block the kinds are open, 0 for the top. A place that closes is still there for a moment.
  const [places, setPlaces] = useState<{ below: number; isOpen: boolean }[]>([]);
  const isReadOnly = useContext(ReadOnly);
  const root = useRef<HTMLDivElement>(null);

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
  // The first blocks are there at once, and the others follow while one already works with these. Within a block the list is complete,
  // or what is below it would move.
  const [drawn, setDrawn] = useState(useIsBack() || nested ? Infinity : AT_ONCE);
  useEffect(() => {
    if (drawn < uids.length) startTransition(() => setDrawn(drawn + 25));
  }, [drawn, uids]);
  const send = (items: StreamItem[], uids: number[]) => {
    [itemsRef.current, uidsRef.current] = [items, uids];
    setDrawn(Infinity);
    setKnown({ items, uids });
    onChange(items);
  };

  const sorting = useSorting({
    ids: uids,
    onStart: (uid) => {
      // Every plus goes meanwhile. The keyboard would be lost with it, and the page would jump to where it is found again.
      if (document.activeElement?.closest(".add-here")) headOf(uid)?.focus({ preventScroll: true });
      setPlaces([]);
      dragSnapshot.current = { uids: uidsRef.current, items: itemsRef.current };
    },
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
  const headOf = (uid: number) => sorting.items.get(uid)?.querySelector<HTMLElement>("[data-block-header] button");
  // Since the last click something else may be below the mouse. The second click of a double click is not for that.
  const hasChanged = useRef(false);
  const last = uids.at(-1) ?? 0;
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

  // insert puts a block below the one with this uid, or above all of them for 0, and the keyboard into it.
  const insert = (item: StreamItem, below: number, how: string) => {
    const at = uids.indexOf(below) + 1;
    const uid = ++uidCounter.current;
    hasChanged.current = true;
    sorting.remember();
    setPlaces([]);
    send(withOne(known.items, at, item), withOne(uids, at, uid));
    say(`${labelOf(item)} ${how}, ${at + 1} of ${uids.length + 1}`);
    let head: HTMLElement | undefined; // has the keyboard while the editor of the block is loading
    const focus = () => {
      const card = sorting.items.get(uid);
      if (!card || (head && document.activeElement !== head)) return;
      const field = card.querySelector<HTMLElement>("input, textarea, [role=textbox], select");
      if (field) field.focus();
      else if (!card.querySelector("[data-loading]")) card.querySelector<HTMLElement>(".ring-room :is(button, [role=listbox])")?.focus(); // to choose something with
      else {
        if (!head) (head = headOf(uid)!).focus({ preventScroll: true });
        requestAnimationFrame(focus);
      }
    };
    requestAnimationFrame(focus);
  };
  const add = (type: string, below: number) => insert({ type, value: initialBlockValue(allowed.find((b) => b.type === type)!) }, below, "added");

  // open shows the kinds below a block, or takes them away again. With only one there is nothing to choose.
  const open = (below: number) => {
    if (allowed.length === 1) return add(allowed[0].type, below);
    hasChanged.current = true;
    setPlaces((all) => [...all.filter((p) => p.below !== below).map((p) => ({ ...p, isOpen: false })), { below, isOpen: !all.some((p) => p.below === below && p.isOpen) }]);
  };
  const close = (below: number, isLost: boolean) => {
    setPlaces((all) => all.map((p) => (p.below === below ? { below, isOpen: false } : p)));
    if (!isLost) return;
    const card = sorting.items.get(below || uids[0])!;
    const plus = below === last ? root.current!.querySelector(":scope > button[data-opens-kinds]") : (below ? card : root.current!).querySelector(":scope > .add-here > button");
    const from = plus?.getClientRects().length ? plus : card.querySelector("[data-block-header] .gotail-menu-trigger"); // on a phone
    (from as HTMLElement | null)?.focus({ preventScroll: true });
  };
  const placeBelow = (below: number, label: string) => {
    const here = lifted ? undefined : places.find((p) => p.below === below);
    if (!here) return;
    const choice = { label, allowed, onPick: (type: string) => add(type, below) };
    const place = <Place {...choice} isEnd={below === last} isOpen={here.isOpen} onClose={(isLost) => close(below, isLost)} onClosed={() => setPlaces((all) => all.filter((p) => p.below !== below))} />;
    return below === last ? place : <li key="place" className="mb-0!">{place}</li>;
  };
  const isOpenBelow = (below: number) => places.some((p) => p.below === below && p.isOpen);

  const offer = useRef<() => void>(undefined); // takes away the last message with an Undo
  useEffect(() => () => offer.current?.(), []);

  const removeAt = (uid: number) => {
    if (!reduceMotion) fadeOutCopyOf(sorting.items.get(uid)!);
    const at = uidsRef.current.indexOf(uid);
    const item = itemsRef.current[at];
    hasChanged.current = true;
    sorting.remember();
    setPlaces([]);
    send(itemsRef.current.filter((_, i) => i !== at), uidsRef.current.filter((x) => x !== uid));
    const view = allowed.find((b) => b.type === item.type);
    if (view && textOf(item.value) === textOf(initialBlockValue(view))) return say(`${labelOf(item)} removed, ${count(uidsRef.current.length, "block")} left`);
    const undo = () => {
      sorting.remember();
      send(withOne(itemsRef.current, at, item), withOne(uidsRef.current, at, uid));
      say(`${labelOf(item)} is back, ${at + 1} of ${uidsRef.current.length}`);
      requestAnimationFrame(() => headOf(uid)?.focus());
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

  const itemOf = (uid: number) => known.items[uids.indexOf(uid)];
  const copy = (uid: number) => insert(structuredClone(itemOf(uid)), uid, "copied");
  const openAt = (uid: number, isAbove: boolean) => open(isAbove ? (uids[uids.indexOf(uid) - 1] ?? 0) : uid);
  const act = useLatest<Card["act"]["current"]>({ say, itemOf, openAt, copy, move, remove: removeAt, toggle: toggleCollapsed, change: changeOne, grab: sorting.grab });

  const isAllFolded = uids.every((uid) => collapsed.has(uid));
  const canAdd = !isReadOnly && !lifted;

  return (
    // Above the first block is as much room as between two of them.
    <div
      ref={root}
      className={`stream-editor relative pt-3 ${nested ? "" : "mt-1"}`}
      onPointerOver={showNearby}
      onPointerLeave={showNearby}
      onMouseDownCapture={(e) => e.detail > 1 && hasChanged.current && e.preventDefault()} // the keyboard stays where the first click has put it
      onClickCapture={(e) => (e.detail > 1 && hasChanged.current ? e.stopPropagation() : (hasChanged.current = false))}
    >
      {!nested && uids.length > 2 && (
        <button
          type="button"
          onClick={() => setCollapsed(new Set(isAllFolded ? [] : uids))}
          className="fold-all absolute -top-6.5 right-0 z-2 h-6 cursor-pointer rounded-full px-2.5 text-xs font-medium text-muted hover:bg-default hover:text-foreground focus-visible:outline-2 focus-visible:outline-focus disabled:hidden"
        >
          {isAllFolded ? "Unfold all" : "Fold all"}
        </button>
      )}
      {uids.length === 0 && isReadOnly && <p className="text-sm text-muted">No blocks yet.</p>}
      {uids.length === 0 && !isReadOnly && allowed.length > 1 && <NoBlocks label={`Add block: ${label}`} allowed={allowed} onPick={(type) => add(type, 0)} />}
      {canAdd && uids.length > 0 && <Plus isOpen={isOpenBelow(0)} onPress={() => open(0)} />}
      <ol ref={sorting.listRef} aria-label={label} className="space-y-3">
        {uids.length > 0 && placeBelow(0, "Add block at the top")}
        {known.items.slice(0, drawn).map((item, i) => {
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
                className={`stream-card relative rounded-xl border p-3 ${
                  isDragging
                    ? "border-accent bg-surface shadow-xl"
                    : "border-border bg-surface shadow-sm"
                }`}
              >
                <CardHeader
                  uid={uid}
                  type={item.type}
                  label={labelOf(item)}
                  view={view}
                  folded={isCollapsed ? item.value : undefined}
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
                {canAdd && uid !== last && <Plus below={labelOf(item)} isOpen={isOpenBelow(uid)} onPress={() => open(uid)} />}
              </li>
              {uid !== last && placeBelow(uid, `Add block below: ${labelOf(item)}`)}
            </Fragment>
          );
        })}
      </ol>
      {!isReadOnly && drawn >= uids.length && (uids.length > 0 || allowed.length === 1) && (
        <>
          <AddButton place={places.find((p) => p.below === last)} onPress={() => open(last)} />
          {uids.length > 0 && placeBelow(last, "Add block")}
        </>
      )}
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
      say: Dispatch<SetStateAction<string>>;
      itemOf: (uid: number) => StreamItem | undefined;
      openAt: (uid: number, isAbove: boolean) => void;
      copy: (uid: number) => void;
      move: (uid: number, by: number) => void;
      remove: (uid: number) => void;
      toggle: (uid: number) => void;
      change: (uid: number, value: unknown) => void;
      grab: (uid: number, e: PointerEvent) => void;
    };
  };
};

// Memoized, as is CardBody: a key in one block must not draw all the others again.
const CardHeader = memo(function CardHeader({ uid, type, label, view, folded, place, isFirst, isLast, isCollapsed, isDragging, act }: Head & {
  view: BlockView;
  folded: unknown; // the value of a folded block
  place: string;
  isCollapsed: boolean;
  isDragging: boolean;
}) {
  return (
    <div
      data-block-header
      className={`@container flex flex-wrap items-center justify-between gap-x-2 transition-[margin] duration-200 ease-[var(--ease-out-quart)] motion-reduce:transition-none ${
        isCollapsed ? "" : "mb-2"
      }`}
    >
      <span className="flex min-w-16 flex-1 items-center gap-2 text-sm font-semibold">
        <span
          data-grip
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
          className="-my-1.5 flex min-w-0 cursor-pointer items-center gap-2 py-1.5 text-left hover:text-accent-soft-foreground"
        >
          <BlockIcon name={view.icon} className="size-4 shrink-0 text-muted @max-[15rem]:hidden" />
          <span className="truncate">{label}</span>
          {isCollapsed && <Gist view={view} value={folded} className="shrink-[999] truncate @max-[26rem]:hidden" />}
        </button>
      </span>
      <CardButtons uid={uid} type={type} label={label} isFirst={isFirst} isLast={isLast} act={act} />
      {/* On a phone there is no room for it beside the name. */}
      {isCollapsed && (
        <p onClick={() => act.current.toggle(uid)} className="hidden min-w-0 basis-full pl-8 text-sm empty:hidden @max-[26rem]:block">
          <Gist view={view} value={folded} className="block truncate" />
        </p>
      )}
    </div>
  );
});

type Head = Omit<Card, "item"> & { type: string; label: string; isFirst: boolean; isLast: boolean };

// Apart from the header, which is drawn again for all blocks when one of them comes or goes.
const CardButtons = memo(function CardButtons({ uid, type, label, isFirst, isLast, act }: Head) {
  const item = useRef<StreamItem>(undefined); // a script is asked once more about a block that has just gone
  const copy = { label: "Duplicate", icon: <CopyIcon className="size-4" />, onPress: () => act.current.copy(uid) };
  const remove = { label: "Remove block", icon: <CloseIcon className="size-4" />, onPress: () => act.current.remove(uid) };
  const inMenu = [
    { label: "Add above", icon: <PlusIcon className="size-4" />, onPress: () => act.current.openAt(uid, true) },
    { label: "Add below", icon: <PlusIcon className="size-4" />, onPress: () => act.current.openAt(uid, false) },
    copy,
    remove,
  ];
  return (
    <span className="ml-auto flex shrink-0 items-center gap-1 @max-[17rem]:gap-0">
      <BlockActions read={() => ({ id: uid, label, type, value: (item.current = act.current.itemOf(uid) ?? item.current) })} />
      <span className="contents @max-[26rem]:hidden">
        <IconAction of={label} {...copy} />
      </span>
      <IconAction label="Move up" of={label} icon={<ChevronUpIcon className="size-4" />} isDisabled={isFirst} onPress={() => act.current.move(uid, -1)} />
      <IconAction label="Move down" of={label} icon={<ChevronDownIcon className="size-4" />} isDisabled={isLast} onPress={() => act.current.move(uid, 1)} />
      <span className="contents @max-[26rem]:hidden">
        <RemoveButton of={label} {...remove} say={act.current.say} />
      </span>
      {/* On a phone there is no room for all of them beside the name, and no plus between the blocks. */}
      <span className="hidden @max-[26rem]:inline-flex">
        <Dropdown>
          <Button size="sm" type="button" variant="ghost" className="gotail-menu-trigger size-8 min-w-8 rounded-full p-0" aria-label={`Actions: ${label}`}>
            <EllipsisIcon className="size-4" />
          </Button>
          <Dropdown.Popover placement="bottom end">
            <Dropdown.Menu aria-label={`Actions: ${label}`}>
              {inMenu.map(({ label, icon, onPress }) => (
                <Dropdown.Item key={label} id={label} textValue={label} variant={label === remove.label ? "danger" : "default"} onAction={onPress}>
                  {icon}
                  <Label>{label}</Label>
                </Dropdown.Item>
              ))}
            </Dropdown.Menu>
          </Dropdown.Popover>
        </Dropdown>
      </span>
    </span>
  );
});

// RemoveButton turns red first, and removes the block with the second press. So a double click removes one block and not two:
// by then the next one is below the mouse.
function RemoveButton({ say, onPress, ...button }: { label: string; of: string; icon: ReactNode; say: Card["act"]["current"]["say"]; onPress: () => void }) {
  const [isRed, setRed] = useState(false);
  useEffect(() => {
    if (!isRed) return;
    const words = `Press again to remove ${button.of}`;
    say(words);
    const timer = setTimeout(() => setRed(false), 3000);
    return () => {
      clearTimeout(timer);
      say((said) => (said === words ? "" : said)); // or it would not be said the next time
    };
  }, [isRed]);
  return (
    <span onPointerLeave={(e) => e.pointerType === "mouse" && setRed(false)} onBlur={() => setRed(false)}>
      <IconAction {...button} hint={isRed ? "click again" : undefined} variant={isRed ? "danger" : "ghost"} onPress={isRed ? onPress : () => setRed(true)} />
    </span>
  );
}

const CardBody = memo(function CardBody({ uid, item, view, excludePageId, act }: Card & { view: BlockView; excludePageId: number }) {
  return <BlockEditor view={view} value={item.value ?? initialBlockValue(view)} excludePageId={excludePageId} onChange={(value) => act.current.change(uid, value)} />;
});

const withOne = <T,>(list: T[], at: number, one: T) => [...list.slice(0, at), one, ...list.slice(at)];

function fadeOutCopyOf(card: HTMLElement) {
  const { offsetLeft, offsetTop, offsetWidth, offsetParent } = card;
  const copy = card.cloneNode(true) as HTMLElement;
  copy.inert = true;
  copy.removeAttribute("data-block-card");
  copy.style.cssText = `position: absolute; left: ${offsetLeft}px; top: ${offsetTop}px; width: ${offsetWidth}px; margin: 0`;
  offsetParent!.append(copy);
  copy.animate([{}, { opacity: 0, transform: "translateY(-8px) scale(0.97)" }], { duration: EXIT_MS, easing: EASE }).onfinish = () => copy.remove();
}
