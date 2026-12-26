// The pages of one level while somebody puts them in another order.

import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { Button } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { api } from "../api";
import { CHOOSER_PER_PAGE, listParams } from "../blocks/chooserdata";
import { reasonOf, useFailure, useLatest } from "../hooks";
import { GripIcon } from "../icons";
import { ListTable, Pager } from "../list";
import { fetchApiQuery, invalidateApi, useApiQuery } from "../query";
import { useDue } from "../schedule";
import { moved, useSorting } from "../sorting";
import { toast } from "../toast";
import type { PageRow } from "../types";
import { FailureBanner, PageStatus } from "../ui";

type Level = { rows: PageRow[]; total: number; page: number };

const PER_SCREEN = 100;
const PATIENCE_MS = 3000;

const screenOf = (place: number) => Math.floor(place / PER_SCREEN) + 1;

const orderPath = (section: string, screen: number) =>
  `/pages?${listParams("", screen, { ...(section && { parent_id: section }), per_page: String(PER_SCREEN) })}`;

// openOrder loads what PagesOrder begins with, and answers its screen: the one with the first row of a page of the list.
export async function openOrder(section: string, page: number): Promise<number> {
  const screen = screenOf((page - 1) * CHOOSER_PER_PAGE);
  await fetchApiQuery(orderPath(section, screen));
  return screen;
}

const nameOf = (row: PageRow) => row.title || "(untitled)";

// A page that the keyboard has taken. Escape brings it back to from. at is its place on the server.
type Taken = { row: PageRow; from: number; at: number };

// All places are those in the whole level, from 0.
export function PagesOrder({ section, screen: first, onDone }: { section: string; screen: number; onDone: () => void }) {
  const [screen, setScreen] = useState(first);
  const { data, error, refetch } = useApiQuery<Level>(orderPath(section, screen), { placeholderData: keepPreviousData });
  const failure = useFailure(error, "Failed to load pages");
  // The rows as they are on this screen, until the server has the same order.
  const [mine, setMine] = useState<{ page: number; rows: PageRow[] } | null>(null);
  const rows = mine && mine.page === data?.page ? mine.rows : data?.rows;
  const latest = useLatest(rows ?? []);
  const before = useRef<PageRow[]>([]);
  const top = ((data?.page ?? 1) - 1) * PER_SCREEN;
  const total = data?.total ?? 0;

  const show = (next: PageRow[]) => setMine({ page: data!.page, rows: (latest.current = next) });
  const placeOf = (id: number) => top + latest.current.findIndex((r) => r.id === id);

  const [taken, setTaken] = useState<Taken | null>(null);
  // Somebody else has moved or deleted it, or the screen that it went to does not load.
  if (taken && !rows?.some((r) => r.id === taken.row.id)) setTaken(null);
  const [said, say] = useState("");
  const [isLeaving, setLeaving] = useState(false);
  const sayPlace = (row: PageRow, what: string, place: number) => say(`${nameOf(row)}${what}, ${place + 1} of ${total}`);

  // One after the other, or an earlier order could win. The place alone would be wrong when
  // somebody else has added or moved a page meanwhile, so the server also hears what is above it.
  const queue = useRef(Promise.resolve(true));
  const [saving, setSaving] = useState(0);
  function save(row: PageRow, index: number): Promise<boolean> {
    const at = index - top;
    const after = latest.current[at]?.id === row.id ? latest.current[at - 1]?.id : undefined;
    setSaving((n) => n + 1);
    queue.current = queue.current.then(async () => {
      let isSaved = true;
      try {
        await api.put(`/pages/${row.id}/position`, { index, after });
      } catch (err) {
        isSaved = false;
        toast("err", reasonOf(err, "The order could not be saved"));
      }
      await invalidateApi("/pages");
      if (!isSaved) await sayWhereItIs(row);
      setSaving((n) => n - 1);
      return isSaved;
    });
    return queue.current;
  }

  async function sayWhereItIs(row: PageRow) {
    const level = await fetchApiQuery<Level>(orderPath(section, screen)).catch(() => undefined);
    const at = level?.rows.findIndex((r) => r.id === row.id) ?? -1;
    if (level && at >= 0) sayPlace(row, " was not moved", (level.page - 1) * PER_SCREEN + at);
    else say(`${nameOf(row)} was not moved`);
  }

  const sorting = useSorting({
    ids: latest.current.map((r) => r.id),
    inList: true,
    inView: taken?.row.id,
    onStart: () => (before.current = latest.current),
    onMove: (from, to) => show(moved(latest.current, from, to)),
    onEnd: (id, isDropped) => {
      sorting.remember();
      const row = latest.current.find((r) => r.id === id);
      const was = before.current.findIndex((r) => r.id === id);
      if (!row || placeOf(id) === top + was) return;
      if (!isDropped) return show(before.current);
      sayPlace(row, "", placeOf(id));
      void save(row, placeOf(id));
    },
  });
  const { lifted } = sorting;

  // What the server has counts again once everything is saved. After a refusal the page slides back.
  const isIdle = !saving && !lifted && !taken;
  useDue(data?.rows, () => isIdle && refetch());
  useLayoutEffect(() => {
    if (!mine || !isIdle) return;
    sorting.remember();
    setMine(null);
  }, [mine, isIdle]);

  const isOpening = useRef(false); // another screen, with the page that is taken: until then no key counts
  const opensAt = useRef<number>(undefined);
  async function go(held: Taken, to: number): Promise<boolean> {
    const target = Math.max(0, Math.min(to, total - 1));
    const [place, next] = [placeOf(held.row.id), screenOf(target)];
    if (target === place) return true;
    if (next === data?.page) {
      sorting.remember();
      show(moved(latest.current, place - top, target - top));
    } else {
      isOpening.current = true;
      const isSaved = await save(held.row, target);
      if (isSaved) {
        const level = await fetchApiQuery<Level>(orderPath(section, next)).catch(() => undefined); // the next screen says it
        if (level && !level.rows.some((r) => r.id === held.row.id)) toast("err", `Somebody else has moved “${nameOf(held.row)}” meanwhile.`);
        opensAt.current = held.row.id;
        setTaken({ ...held, at: target });
        setMine(null);
        setScreen(next);
      } else setTaken(null);
      isOpening.current = false;
      if (!isSaved) return false;
    }
    sayPlace(held.row, "", target);
    return true;
  }

  function put(held: Taken) {
    if (isOpening.current) return;
    const place = placeOf(held.row.id);
    if (place !== held.at) void save(held.row, place);
    setTaken(null);
    sayPlace(held.row, " is put down", place);
  }

  async function bringBack(held: Taken) {
    const isHere = screenOf(held.from) === data?.page;
    const isBack = await go(held, held.from);
    if (isHere && held.at !== held.from) void save(held.row, held.from);
    setTaken(null);
    if (isBack) sayPlace(held.row, " is back", held.from);
  }

  function onKey(e: KeyboardEvent, row: PageRow) {
    if (taken?.row.id !== row.id) return;
    const place = placeOf(row.id);
    const to = { ArrowUp: place - 1, ArrowDown: place + 1, Home: 0, End: total - 1 }[e.key];
    if (to === undefined && e.key !== "Escape") return;
    e.preventDefault(); // it would scroll, or be Done
    if (!isOpening.current) void (to === undefined ? bringBack(taken) : go(taken, to));
  }

  const handles = useRef(new Map<number, HTMLButtonElement>());
  useEffect(() => handles.current.get(latest.current[0]?.id)?.focus({ preventScroll: true }), []);
  useEffect(() => {
    if (opensAt.current) (handles.current.get(opensAt.current) ?? handles.current.get(latest.current[0]?.id))?.focus();
    opensAt.current = undefined;
  }, [screen]);

  async function leave() {
    setLeaving(true);
    if (taken) put(taken);
    // The list then shows the new order at once. A server that does not answer keeps nobody here.
    await Promise.race([queue.current, new Promise((done) => setTimeout(done, PATIENCE_MS))]);
    onDone();
  }
  useEffect(() => {
    const onEscape = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape" && !e.defaultPrevented && !isLeaving) void leave();
    };
    window.addEventListener("keydown", onEscape);
    return () => window.removeEventListener("keydown", onEscape);
  });

  return (
    <div data-own-keyboard>
      <div className="order-hint sticky top-2 z-10 mb-3 flex items-center gap-4 rounded-xl py-2 pr-2 pl-4 text-sm max-lg:not-low:top-16">
        <p id="order-hint" className="grow">
          Drag the pages<span className="max-sm:hidden">, or take one with <strong className="font-semibold">Space</strong> and move it with the arrow keys</span>.
          {total > PER_SCREEN && <span className="max-sm:hidden"> Home and End lead to the very top and bottom.</span>} Menus and lists on your site follow this order.
        </p>
        <Button size="sm" isPending={isLeaving} onPress={() => void leave()}>
          Done
        </Button>
      </div>
      <FailureBanner failure={failure} retry={refetch} />
      <ListTable
        label="Pages"
        rows={rows}
        error={error}
        id={(r) => r.id}
        bodyRef={sorting.listRef}
        rowRef={(r) => sorting.itemRef(r.id)}
        rowClass={(r) => (r.id === lifted?.id ? "row-lifted" : r.id === taken?.row.id ? "row-taken" : "")}
        columns={[
          {
            title: <span className="sr-only">Move</span>,
            leads: true,
            cell: (r) => (
              <button
                type="button"
                ref={(el) => {
                  if (el) handles.current.set(r.id, el);
                  else handles.current.delete(r.id);
                }}
                aria-label={`Move ${nameOf(r)}`}
                aria-describedby="order-hint"
                aria-pressed={r.id === taken?.row.id}
                title="Drag to reorder"
                onPointerDown={(e) => {
                  if (taken) put(taken);
                  sorting.grab(r.id, e);
                }}
                onClick={(e) => {
                  if (e.detail > 0 || lifted) return; // with a mouse or a finger one drags it
                  if (taken) return put(taken);
                  setTaken({ row: r, from: placeOf(r.id), at: placeOf(r.id) });
                  sayPlace(r, " is taken", placeOf(r.id));
                }}
                onKeyDown={(e) => onKey(e, r)}
                onBlur={() => taken && put(taken)}
                className="-m-2 grid size-8 cursor-grab touch-none place-items-center rounded-full text-muted select-none hover:text-foreground focus-visible:outline-2 focus-visible:outline-focus active:cursor-grabbing"
              >
                <GripIcon className="size-4" />
              </button>
            ),
          },
          { title: "Title", names: true, cell: (r) => <span className="font-medium">{nameOf(r)}</span> },
          { title: "Type", className: "text-muted", cell: (r) => r.type_label },
          { title: "Address", className: "text-muted", cell: (r) => <span className="break-all">{r.url || "Not on any site"}</span> },
          { title: "Status", cell: (r) => <PageStatus live={r.live} changed={r.has_unpublished_changes} review={r.review} schedule={r.schedule} /> },
        ]}
        actions={() => <span className="h-8 w-17" />} // the room of the buttons, so that nothing moves
      />
      {data && <Pager page={screen} totalPages={Math.ceil(total / PER_SCREEN)} onPage={setScreen} />}
      <p role="status" className="sr-only">
        {said}
      </p>
    </div>
  );
}
