// Adding a block: the plus between two of them, and the kinds that open in its place.

import { useEffect, useLayoutEffect, useMemo, useRef, type PointerEvent } from "react";
import { flushSync } from "react-dom";
import { Autocomplete, Header, ListBox, SearchField } from "@heroui/react";
import { BlockIcon } from "./block-icons";
import { useLatest } from "../hooks";
import { CloseIcon, PlusIcon } from "../icons";
import { holdView, keepInPlace, reduceMotion } from "../sorting";
import type { BlockView } from "../types";
import { MutedText } from "../ui";

const MANY = 12; // from here on there is a search
const MOTION_MS = 200; // as in .add-place

type Choice = { label: string; allowed: BlockView[]; onPick: (type: string) => void };

// Plus is below a block, or above all of them. The style sheet says when one sees it.
export function Plus({ below, isOpen, onPress }: { below?: string; isOpen: boolean; onPress: () => void }) {
  return (
    <span className={below === undefined ? "add-here add-here--first" : "add-here"} title="Add block here">
      <button type="button" data-opens-kinds aria-label={below === undefined ? "Add block at the top" : `Add block below: ${below}`} aria-expanded={isOpen} onClick={onPress}>
        <PlusIcon />
      </button>
    </span>
  );
}

// showNearby marks the plus above and below the block with the mouse, in the innermost list. A style rule could do it with :has()
// and :hover, but then the browser works out every element of the form again for each block that the mouse comes across.
export function showNearby({ currentTarget: editor, target, type }: PointerEvent<HTMLElement>) {
  const at = target as Element;
  const card = type === "pointerleave" || at.closest(".add-here") ? null : at.closest(".stream-card");
  const isHere = card?.parentElement!.parentElement === editor;
  for (const plus of editor.querySelectorAll(":scope > .add-here, :scope > ol > li > .add-here")) {
    const of = plus.parentElement;
    plus.toggleAttribute("data-near", isHere && (of === card || of === (card!.previousElementSibling ?? editor)));
  }
}

// AddButton is below the last block. It is out of sight while the kinds are in its place, and gets the keyboard back from them.
export const AddButton = ({ place, onPress }: { place?: { isOpen: boolean }; onPress: () => void }) => (
  <button
    type="button"
    data-opens-kinds
    aria-expanded={!!place?.isOpen}
    onClick={onPress}
    className={
      place
        ? "sr-only"
        : "mt-3 flex h-11 w-full cursor-pointer items-center justify-center gap-2 rounded-xl border border-dashed border-border text-sm font-medium text-accent-soft-foreground transition-colors hover:border-accent hover:bg-accent-soft/40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
    }
  >
    <PlusIcon className="size-4" />
    Add block
  </button>
);

// Place is where the kinds open, and where the new block will be. onClose is for a key, or a click beside it. It is told
// whether the keyboard has nowhere to go, and onClosed comes when nothing of the place is left to see.
export function Place({ isOpen, isEnd, onClose, onClosed, ...choice }: Choice & { isOpen: boolean; isEnd: boolean; onClose: (isLost: boolean) => void; onClosed: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const isLost = () => document.activeElement === document.body || box.current!.contains(document.activeElement);
  const close = useLatest(() => onClose(isLost()));
  const done = useLatest(onClosed);

  useLayoutEffect(() => holdView(MOTION_MS), [isOpen]);
  useEffect(() => {
    if (!isOpen) {
      const timer = setTimeout(onClosed, reduceMotion ? 0 : MOTION_MS);
      return () => clearTimeout(timer);
    }
    const editor = box.current!.closest(".stream-editor");
    // The click still does what it is for, and what was clicked stays below the mouse while the kinds go. Another plus of the
    // same list opens them there. A menu or a calendar does not follow its button, so the kinds stay while one is open.
    const beside = ({ target }: Event) => {
      const at = target as Element;
      if (box.current!.contains(at) || at.closest("[data-opens-kinds]")?.closest(".stream-editor") === editor) return;
      if (at.closest("#root") && !at.closest("[aria-haspopup]")) keepInPlace(at, () => close.current(), MOTION_MS);
    };
    // A drag begins with where the blocks are, so the kinds go before it.
    const grab = ({ target }: Event) => {
      const grip = (target as Element).closest("[data-grip]");
      if (grip) keepInPlace(grip, () => flushSync(() => (close.current(), done.current())));
    };
    const timer = setTimeout(() => box.current!.scrollIntoView({ block: "nearest", behavior: reduceMotion ? "auto" : "smooth" }), reduceMotion ? 0 : MOTION_MS); // or it may be behind the buttons of the form
    document.addEventListener("click", beside, true);
    document.addEventListener("pointerdown", grab, true);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("click", beside, true);
      document.removeEventListener("pointerdown", grab, true);
    };
  }, [isOpen]);

  return (
    <div
      ref={box}
      className={`add-place ${isEnd ? "add-place--end mt-3" : ""}`}
      data-closing={!isOpen || undefined}
      inert={!isOpen}
      onKeyDown={(e) => {
        if (e.key === "Escape" && !e.defaultPrevented) close.current();
        else if (e.key === "Tab") setTimeout(() => box.current?.contains(document.activeElement) === false && close.current());
      }}
    >
      {/* What shrinks has no margin or padding of its own, or there would be a jump in the end. */}
      <div>
        <div className={`relative rounded-xl border-2 border-dashed border-accent bg-accent-soft/40 p-3 pr-11 ${isEnd ? "" : "mb-3"}`}>
          <Kinds {...choice} isSmall wantsKeyboard />
          <button type="button" aria-label="Close" onClick={() => onClose(true)} className="absolute top-3 right-1.5 grid size-8 cursor-pointer place-items-center rounded-full text-muted hover:bg-default hover:text-foreground focus-visible:outline-2 focus-visible:outline-focus">
            <CloseIcon className="size-4" />
          </button>
        </div>
      </div>
    </div>
  );
}

// NoBlocks is an empty list, with the kinds as they are described.
export const NoBlocks = (choice: Choice) => (
  <div className="block-enter rounded-xl border border-dashed border-border p-3">
    <p className="px-2 pt-1 text-sm text-muted">Nothing here yet. Start with one of these:</p>
    <Kinds {...choice} />
  </div>
);

function Kinds({ label, allowed, onPick, isSmall = false, wantsKeyboard = false }: Choice & { isSmall?: boolean; wantsKeyboard?: boolean }) {
  const groups = useMemo(() => {
    const all = new Map<string, BlockView[]>();
    for (const { category = "Made for this site", ...b } of allowed) all.set(category, [...(all.get(category) ?? []), b]);
    return [...all];
  }, [allowed]);
  const root = useRef<HTMLDivElement>(null);
  const hasSearch = allowed.length > MANY;
  const isTouched = matchMedia("(pointer: coarse)").matches; // the keyboard of a phone would cover the kinds

  // A list draws its options a moment later, and a menu that has opened them may still be closing.
  useEffect(() => {
    if (!wantsKeyboard) return;
    let [frame, tries] = [0, 0];
    const take = () => {
      const first = root.current!.querySelector<HTMLElement>(hasSearch && !isTouched ? "input" : "[role=option][data-key]");
      first?.focus({ preventScroll: true });
      if (!first || (document.activeElement !== first && ++tries < 30)) frame = requestAnimationFrame(take);
    };
    take();
    return () => cancelAnimationFrame(frame);
  }, []);

  const kinds = (blocks: BlockView[]) =>
    blocks.map((b) =>
      isSmall ? (
        <ListBox.Item key={b.type} id={b.type} textValue={b.label} className="w-auto gap-2 rounded-full border border-border bg-surface pr-3.5 pl-2.5 text-sm font-medium data-[hovered]:border-accent">
          <BlockIcon name={b.icon} className="size-4 text-accent-soft-foreground" />
          {b.label}
        </ListBox.Item>
      ) : (
        <ListBox.Item key={b.type} id={b.type} textValue={b.label} className="p-2">
          <span className="grid size-9 shrink-0 place-items-center rounded-xl bg-accent-soft text-accent-soft-foreground">
            <BlockIcon name={b.icon} className="size-[1.125rem]" />
          </span>
          <span className="min-w-0">
            <span className="block truncate text-sm font-medium">{b.label}</span>
            <span className="block truncate text-xs text-muted">{b.description}</span>
          </span>
        </ListBox.Item>
      )
    );
  const list = (
    <ListBox
      aria-label={label}
      {...(isSmall ? { orientation: "horizontal" } : { layout: "grid" })} // chips have no columns, so all arrows go to the next one
      onAction={(type) => onPick(String(type))}
      className={isSmall ? "flex flex-wrap gap-2 p-0 *:mt-0!" : "grid grid-cols-1 gap-x-1 p-0 *:mt-0! @md:grid-cols-2"}
      renderEmptyState={hasSearch ? () => <MutedText className="block p-1">There is no such block.</MutedText> : undefined}
    >
      {isSmall
        ? kinds(allowed)
        : groups.map(([name, blocks]) => (
            <ListBox.Section key={name} id={name} className="contents">
              <Header className="col-span-full px-2 pt-2 pb-1 text-xs font-medium text-muted">{name}</Header>
              {kinds(blocks)}
            </ListBox.Section>
          ))}
    </ListBox>
  );
  return (
    <div ref={root} className="@container">
      {hasSearch ? (
        <Autocomplete.Filter filter={(text, typed) => text.toLowerCase().includes(typed.trim().toLowerCase())}>
          <SearchField aria-label="Search for a block" variant="secondary" className="mb-2">
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="Search" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
          {list}
        </Autocomplete.Filter>
      ) : (
        list
      )}
    </div>
  );
}
