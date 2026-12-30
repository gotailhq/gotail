// A list of images, documents, pages or snippets: one adds several at once, and drags them into order.

import { type KeyboardEvent, type ReactNode, useContext, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { PERM, useCan } from "../auth";
import { IconAction, NEW_TAB } from "../buttons";
import type { Choices } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { type ChooserItem, itemsPath, useSnippetTypes } from "./chooserdata";
import { useMediaToChoose } from "./media-chooser";
import { EditedPage, pagesToChoose } from "./page-chooser";
import { ReadOnly } from "./richtext";
import { useSnippetsToChoose } from "./snippet-chooser";
import { TagField } from "./tag-field";
import { howMany } from "../form-layout";
import { count } from "../format";
import { useLatest } from "../hooks";
import { CloseIcon, GripIcon, PlusIcon, WarningIcon } from "../icons";
import { useApiQuery } from "../query";
import { moved, useSorting } from "../sorting";
import { Thumbnail } from "../ui";

export type RefListProps = {
  of: string; // "image", "document", "page" or "snippet"
  ids: number[];
  onChange: (ids: number[]) => void;
  label: string;
  limits: { min?: number; max?: number };
  formats?: string[]; // of images and documents
  types?: string[]; // of pages
  table?: string; // of snippets
  tagBy?: string; // the field of a snippet in which one types it
};

const SEEN = { image: PERM.mediaView, document: PERM.mediaView, page: PERM.pageView } as Record<string, string>;

// useItems has the titles of these records. What is new in the list has to wait for its own, and the others stay.
export function useItems(of: string, table: string, ids: number[], read: (data: any) => { items: ChooserItem[] }, by = "") {
  const mayView = useCan()(SEEN[of] ?? PERM.snippetView);
  const known = useRef(new Map<number, ChooserItem>()).current;
  const asked = useMemo(() => [...ids].sort((a, b) => a - b), [ids.join(",")]); // another order is no reason to ask again
  const { data } = useApiQuery<any>(asked.length > 0 ? itemsPath(of, table, asked, by) : "", { enabled: mayView && asked.length > 0, staleTime: 5 * 60_000 });
  const found = useMemo(() => new Map<number, ChooserItem>(data ? read(data).items.map((item) => [item.id, item]) : []), [data]);
  for (const [id, item] of found) known.set(id, item);
  return {
    mayView,
    itemOf: (id: number) => found.get(id) ?? (data ? undefined : known.get(id)),
    isGone: (id: number) => !!data && !found.has(id),
    learn: (item: ChooserItem) => void known.set(item.id, item),
  };
}

export function RefList(props: RefListProps) {
  const ids = useMemo(() => [...new Set(props.ids)], [props.ids.join(",")]); // code may have put something in twice
  if (props.of === "snippet" && props.tagBy) return <TagField {...props} ids={ids} table={props.table ?? ""} by={props.tagBy} />;
  if (props.of === "snippet") return <SnippetList {...props} ids={ids} table={props.table ?? ""} />;
  if (props.of === "page") return <PageList {...props} ids={ids} />;
  return <MediaList {...props} ids={ids} of={props.of === "document" ? "document" : "image"} />;
}

function MediaList({ of, formats, ...props }: RefListProps & { of: "image" | "document" }) {
  return <Sorted {...props} of={of} nouns={`${of}s`} choices={useMediaToChoose(of, formats, true)} />;
}

function PageList({ types, ...props }: RefListProps) {
  const edited = useContext(EditedPage);
  return <Sorted {...props} nouns="pages" choices={pagesToChoose({ excludeId: edited.id, types, liveOnly: true })} start={edited.above} />;
}

function SnippetList({ table = "", ...props }: RefListProps) {
  const name = useSnippetTypes().find((t) => t.table === table)?.display_name ?? "";
  return <Sorted {...props} table={table} nouns={/^\p{Lu}\P{Lu}/u.test(name) ? name[0].toLowerCase() + name.slice(1) : name || "snippets"} choices={useSnippetsToChoose(table)} />;
}

const HANDLE = "grid shrink-0 cursor-grab touch-none place-items-center rounded-full text-muted select-none hover:text-foreground focus-visible:outline-2 focus-visible:outline-focus active:cursor-grabbing";

function Sorted({ of, ids, onChange, label, limits, table = "", nouns, choices, start }: RefListProps & { nouns: string; choices: Choices; start?: { id: number; title: string }[] }) {
  const [isOpen, setOpen] = useState(false);
  const [said, say] = useState("");
  const isReadOnly = useContext(ReadOnly);
  const { mayView, itemOf, isGone } = useItems(of, table, ids, choices.list.items);
  const isGrid = of === "image";
  const room = (limits.max ?? Infinity) - ids.length;
  const latest = useLatest(ids);
  const before = useRef(ids);
  const list = useRef<HTMLUListElement | null>(null);

  const send = (next: number[]) => onChange((latest.current = next));
  const nameOf = (id: number) => (isGone(id) ? `This ${of} was deleted` : (itemOf(id)?.title ?? (mayView ? "…" : `${of[0].toUpperCase()}${of.slice(1)} #${id}`)));
  const sayPlace = (id: number) => say(`${nameOf(id)}, ${latest.current.indexOf(id) + 1} of ${latest.current.length}`);
  const sorting = useSorting({
    ids,
    inList: !isGrid,
    inGrid: isGrid,
    onStart: () => (before.current = latest.current),
    onMove: (from, to) => send(moved(latest.current, from, to)),
    onEnd: (id, isDropped) => {
      sorting.remember();
      if (!isDropped) send(before.current);
      sayPlace(id);
    },
  });

  const onKey = (e: KeyboardEvent, id: number) => {
    const at = latest.current.indexOf(id);
    const to = { ArrowUp: at - 1, ArrowLeft: at - 1, ArrowDown: at + 1, ArrowRight: at + 1, Home: 0, End: ids.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault(); // it would scroll
    if (to === at || to < 0 || to >= ids.length) return;
    sorting.remember();
    send(moved(latest.current, at, to));
    sayPlace(id);
  };
  const remove = (id: number) => {
    const at = ids.indexOf(id);
    const next = ids[at + 1] ?? ids[at - 1];
    sorting.remember();
    say(`${nameOf(id)} removed, ${ids.length - 1} left`);
    send(ids.filter((other) => other !== id));
    // The button that has the keyboard goes along.
    requestAnimationFrame(() => (sorting.items.get(next)?.querySelector<HTMLElement>("[data-removes] button") ?? list.current?.parentElement!.querySelector<HTMLElement>("[data-adds]"))?.focus());
  };

  const canMove = !isReadOnly && ids.length > 1;
  const handle = (id: number, className: string) =>
    canMove && (
      <button type="button" aria-label={`Move ${nameOf(id)}`} title="Drag to reorder, or use the arrow keys" className={`${HANDLE} ${className}`} onPointerDown={(e) => sorting.grab(id, e)} onKeyDown={(e) => onKey(e, id)}>
        <GripIcon className="size-4" />
      </button>
    );
  const close = (id: number) => !isReadOnly && <span data-removes><IconAction label="Remove" of={nameOf(id)} icon={<CloseIcon className="size-4" />} onPress={() => remove(id)} /></span>;
  const where = { image: "/media", document: "/documents", page: "/pages" }[of] ?? `/snippets/${table}`;
  const title = (id: number): ReactNode =>
    itemOf(id) ? (
      <Link to={`${where}/${id}`} {...NEW_TAB} title={nameOf(id)} draggable={false} className="hover:text-accent-soft-foreground hover:underline">
        {nameOf(id)}
      </Link>
    ) : (
      nameOf(id)
    );
  const isLifted = (id: number) => sorting.lifted?.id === id;
  const add = !isReadOnly && room > 0 && mayView && (
    <button
      type="button"
      data-adds
      onClick={() => setOpen(true)}
      className={`flex w-full cursor-pointer items-center justify-center gap-1.5 border border-dashed border-border text-sm font-medium text-accent-soft-foreground hover:bg-surface-hover focus-visible:outline-2 focus-visible:outline-focus ${isGrid ? "h-full min-h-24 rounded-xl" : "rounded-lg px-3 py-2"}`}
    >
      <PlusIcon className="size-4" />
      Add {nouns}
    </button>
  );

  return (
    <div className="mt-1 @container">
      {isGrid ? (
        <ul ref={(el) => (sorting.listRef(el), void (list.current = el))} aria-label={label} className="grid grid-cols-2 gap-3 @lg:grid-cols-3 @2xl:grid-cols-4">
          {ids.map((id) => (
            <li
              key={id}
              ref={sorting.itemRef(id)}
              onPointerDown={(e) => e.pointerType === "mouse" && canMove && !(e.target as Element).closest("button, a") && (e.preventDefault(), sorting.grab(id, e))}
              className={`group relative overflow-hidden rounded-xl border bg-surface ${isLifted(id) ? "z-10 cursor-grabbing border-accent shadow-xl" : `border-border ${canMove ? "cursor-grab" : ""}`}`}
            >
              {itemOf(id)?.thumbnail ? (
                <Thumbnail of={itemOf(id)!.thumbnail!} className="pointer-events-none aspect-[4/3] w-full bg-surface-secondary" />
              ) : (
                <span className="grid aspect-[4/3] w-full place-items-center bg-surface-secondary text-danger-soft-foreground">{isGone(id) && <WarningIcon className="size-6" />}</span>
              )}
              {handle(id, "absolute top-1.5 left-1.5 size-8 bg-surface text-foreground opacity-0 shadow-sm transition-opacity group-hover:opacity-100 focus-visible:opacity-100 pointer-coarse:opacity-100")}
              {!isReadOnly && <span className="absolute top-1.5 right-1.5 rounded-full bg-surface shadow-sm">{close(id)}</span>}
              <span className="block truncate px-2.5 py-1.5 text-sm font-medium">{title(id)}</span>
            </li>
          ))}
          {add && <li>{add}</li>}
        </ul>
      ) : (
        <div className="space-y-1.5">
          <ul ref={(el) => (sorting.listRef(el), void (list.current = el))} aria-label={label} className="space-y-1.5 empty:hidden">
            {ids.map((id) => (
              <li key={id} ref={sorting.itemRef(id)} className={`relative flex min-h-11 items-center gap-3 rounded-lg border bg-surface py-1.5 pr-1.5 pl-3 ${isLifted(id) ? "z-10 border-accent shadow-xl" : "border-border"}`}>
                {handle(id, "-mx-1.5 size-8")}
                {isGone(id) && <WarningIcon className="size-5 shrink-0 text-danger-soft-foreground" />}
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">{title(id)}</span>
                  {itemOf(id)?.subtitle && <span className="block truncate text-xs text-muted">{itemOf(id)!.subtitle}</span>}
                </span>
                {close(id)}
              </li>
            ))}
          </ul>
          {add}
        </div>
      )}
      <p className="mt-1.5 text-xs text-muted first-letter:uppercase empty:hidden">{howMany(limits.min, limits.max)}</p>
      {!mayView && <p className="mt-2 text-xs text-muted">Your group may not see {of}s.</p>}
      {isReadOnly && ids.length === 0 && <p className="text-sm text-muted">None yet.</p>}
      <p role="status" className="sr-only">
        {said}
      </p>
      <ChooseModal
        {...choices}
        open={isOpen}
        onOpenChange={setOpen}
        start={start}
        several={{ inList: ids, room }}
        onPick={(_, chosen) => {
          const fresh = chosen.filter((id) => !latest.current.includes(id));
          sorting.remember();
          say(`${count(fresh.length, of)} added`);
          send([...latest.current, ...fresh]);
        }}
      />
    </div>
  );
}
