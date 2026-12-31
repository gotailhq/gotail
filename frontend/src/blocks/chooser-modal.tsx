// The dialog of every chooser: a search box, a paged list and a Select button.

import { useCallback, useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Button, ListBox, Modal, Spinner } from "@heroui/react";
import { ConfirmDialog } from "../confirm";
import { count } from "../format";
import { useFailure } from "../hooks";
import { CheckIcon, ChevronRightIcon, PlusIcon } from "../icons";
import { ListTable, Pager, SearchInput } from "../list";
import { CHOOSER_PER_PAGE, type ChooserItem } from "./chooserdata";
import { invalidateApi, useApiQuery } from "../query";
import { FailureBanner, MutedText, PageStatus, Thumbnail } from "../ui";

type FetchResult = { items: ChooserItem[]; total: number };

type Place = { id: number; title: string };

const TOP: Place[] = [];

// ChooserList says how a chooser reads its endpoint. With browse the rows are a table, and the modal
// walks a tree while the search box is empty.
export type ChooserList<T> = {
  path: (q: string, page: number) => string;
  items: (data: T) => FetchResult;
  browse?: { path: (parent: number, page: number) => string; items: (data: T) => FetchResult };
};

const SEARCH_DEBOUNCE_MS = 300;

// resourcePath turns "/pages?flat=true&q=…" into "/pages".
function resourcePath(path: string): string {
  return path.split("?")[0];
}

const withoutPage = (path: unknown) => String(path).replace(/([?&])page=\d+/, "$1");

const nameOf = (item: ChooserItem, noun: string) => item.title || `${noun} #${item.id}`;

// Chosen is what is chosen in the dialog. Of several there is only room for so many, and those that are in the list already are ticked.
type Chosen = { ids: number[]; inList?: number[]; isFull?: boolean; toggle: (id: number) => void };

const canChoose = (item: ChooserItem, { ids, inList, isFull }: Chosen) => item.selectable !== false && !inList?.includes(item.id) && (!isFull || ids.includes(item.id));

// IN_BODY lets a list that scrolls end where the search box does. The ring around a row has the room at the edge of the dialog's body, as
// wide as that is there: with more, the body would scroll as well. It would also do so if the list did not give way in a low window, so
// all around the list is a flex box.
const IN_BODY = "-m-[3px] w-auto overflow-y-auto p-[3px]";

// ChooserRows is one stop for the Tab key. The arrow keys go from row to row, or from picture to picture. The Enter key takes what it is
// on, and so does a double click, unless one can choose several.
export function ChooserRows({ noun, items, chosen, onTake }: { noun: string; items: ChooserItem[]; chosen: Chosen; onTake: (id: number) => void }) {
  const { ids, inList, toggle } = chosen;
  const ticked = [...(inList ?? []), ...ids];
  const hasPictures = items.some((item) => item.thumbnail);
  return (
    <div
      className="flex min-h-0 flex-col"
      onKeyDownCapture={(e) => {
        const at = (e.target as HTMLElement).closest("[role=option]")?.getAttribute("data-key");
        if (e.key !== "Enter" || !at) return;
        e.preventDefault();
        e.stopPropagation();
        onTake(Number(at));
      }}
    >
      <ListBox
        aria-label={`${noun} choices`}
        items={items}
        layout={hasPictures ? "grid" : "stack"}
        selectionMode={inList ? "multiple" : "single"}
        disallowEmptySelection={!inList}
        escapeKeyBehavior="none" // or it would take away what is chosen, and leave the dialog open
        selectedKeys={ticked}
        disabledKeys={items.filter((item) => !canChoose(item, chosen)).map((item) => item.id)}
        onSelectionChange={(keys) => items.filter(({ id }) => (keys === "all" || keys.has(id)) !== ticked.includes(id) && (inList || !ids.includes(id))).forEach(({ id }) => toggle(id))}
        className={`low:max-h-none ${IN_BODY} ${hasPictures ? "grid max-h-[460px] auto-rows-max grid-cols-2 gap-3 *:mt-0! sm:grid-cols-4" : "max-h-[420px] space-y-1.5"}`}
      >
        {(item) => (
          <ListBox.Item
            textValue={nameOf(item, noun)}
            className={`relative border border-border bg-surface hover:bg-surface-hover aria-selected:border-focus aria-selected:bg-accent-soft ${hasPictures ? "flex-col items-stretch gap-0 overflow-hidden rounded-xl p-0 aria-selected:ring-1 aria-selected:ring-focus" : "rounded-lg px-3 py-2"}`}
          >
            {({ isSelected }) => (
              <>
                {item.thumbnail && <Thumbnail of={item.thumbnail} className="aspect-[4/3] w-full bg-surface-secondary" />}
                {/* This text stretches over the whole choice. */}
                <span onDoubleClick={() => inList || onTake(item.id)} className={`after:absolute after:inset-0 ${hasPictures ? "px-2.5 py-2" : "min-w-0 flex-1"}`}>
                  <span className={`text-sm font-medium text-foreground ${hasPictures ? "block truncate" : "line-clamp-2 wrap-anywhere"}`}>{nameOf(item, noun)}</span>
                  {item.subtitle && <span className={`text-xs text-muted ${hasPictures ? "block truncate" : "line-clamp-2 wrap-anywhere"}`}>{item.subtitle}</span>}
                </span>
                {isSelected &&
                  (hasPictures ? (
                    <span className="absolute top-2 right-2 grid size-6 place-items-center rounded-full bg-accent text-accent-foreground shadow-sm">
                      <CheckIcon className="size-4" />
                    </span>
                  ) : (
                    <CheckIcon className="size-4 shrink-0 text-accent-soft-foreground" />
                  ))}
              </>
            )}
          </ListBox.Item>
        )}
      </ListBox>
    </div>
  );
}

function ChooserTable({
  noun,
  items,
  chosen,
  onOpen,
  topLevel,
}: {
  noun: string;
  items: ChooserItem[];
  chosen: Chosen;
  onOpen?: (item: ChooserItem) => void;
  // The top of the tree as a pick, which no listing returns.
  topLevel?: { value: number; label: string; hint?: string };
}) {
  return (
    <ListTable
      label={`${noun} choices`}
      rows={topLevel ? [{ id: topLevel.value, title: topLevel.label, subtitle: topLevel.hint }, ...items] : items}
      error={null}
      id={(item) => item.id}
      rowClass={(item) => `group relative ${chosen.ids.includes(item.id) ? "bg-accent-soft" : item.selectable === false ? "" : "hover:bg-surface-hover"}`}
      columns={[
        {
          title: "Title",
          cell: (item) => {
            const isThere = !!chosen.inList?.includes(item.id);
            const unchoosable = !canChoose(item, chosen);
            const isSelected = isThere || chosen.ids.includes(item.id);
            const name = nameOf(item, noun);
            return (
              <>
                <span className="flex flex-wrap items-baseline gap-x-3">
                  {/* This button stretches over the whole row. */}
                  <button
                    type="button"
                    onClick={unchoosable ? undefined : () => chosen.toggle(item.id)}
                    aria-pressed={isSelected}
                    aria-disabled={unchoosable || undefined}
                    title={isThere ? "It is in the list already." : item.why || undefined}
                    className={`text-left font-medium after:absolute after:inset-0 after:content-[''] ${
                      unchoosable ? "cursor-default text-muted" : `cursor-pointer ${isSelected ? "text-accent-soft-foreground" : "group-hover:text-accent-soft-foreground"}`
                    }`}
                  >
                    {chosen.inList && isSelected && <CheckIcon className="mr-1.5 inline size-4 align-[-3px] text-accent-soft-foreground" />}
                    {name}
                  </button>
                  {onOpen && !!item.subpages && (
                    <button
                      type="button"
                      onClick={() => onOpen(item)}
                      aria-label={`Open ${name}: ${count(item.subpages, "page")}`}
                      className="relative z-10 -my-1.5 inline-flex cursor-pointer items-center py-1.5 text-xs text-accent-soft-foreground hover:underline"
                    >
                      {count(item.subpages, "page")}
                      <ChevronRightIcon className="size-3.5" />
                    </button>
                  )}
                </span>
                {item.subtitle && <MutedText className="block text-xs">{item.subtitle}</MutedText>}
              </>
            );
          },
        },
        { title: "Type", className: "text-muted", cell: (item) => item.meta },
        { title: "Status", cell: (item) => item.live !== undefined && <PageStatus live={item.live} changed={item.changed} /> },
      ]}
    />
  );
}

// Trail shows the pages above this level. Each leads back up.
function Trail({
  trail,
  onUp,
}: {
  trail: Place[];
  onUp: (depth: number) => void;
}) {
  // The button that has opened a level is gone with the one above it. The search box keeps the keyboard when this comes back.
  const here = useRef<HTMLButtonElement>(null);
  const was = useRef(trail.length);
  useEffect(() => {
    if (trail.length !== was.current) here.current?.focus();
    was.current = trail.length;
  }, [trail.length]);
  return (
    <nav aria-label="Page location" className="flex flex-wrap items-center gap-1 text-xs">
      <button
        type="button"
        onClick={() => onUp(0)}
        aria-current={trail.length === 0 || undefined}
        className={`-my-0.5 rounded px-1.5 py-1 transition-colors ${
          trail.length === 0 ? "font-medium" : "text-accent-soft-foreground hover:bg-surface-hover"
        }`}
      >
        All pages
      </button>
      {trail.map((node, i) => (
        <span key={node.id} className="flex items-center gap-1">
          <span aria-hidden className="text-muted">
            /
          </span>
          <button
            ref={i === trail.length - 1 ? here : undefined}
            type="button"
            onClick={() => onUp(i + 1)}
            aria-current={i === trail.length - 1 || undefined}
            className={`-my-0.5 rounded px-1.5 py-1 transition-colors ${
              i === trail.length - 1 ? "font-medium" : "text-accent-soft-foreground hover:bg-surface-hover"
            }`}
          >
            {node.title}
          </button>
        </span>
      ))}
    </nav>
  );
}

export function ChooseModal<T>({
  open,
  onOpenChange,
  noun,
  nouns = `${noun}s`,
  of = nouns,
  list,
  initialId = 0,
  start = TOP,
  toolbar,
  form,
  create,
  inlineCreate,
  emptyHint,
  takes,
  heading,
  actionLabel,
  actionPending,
  topLevel,
  several,
  onPick,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // One of them, and several: "page", "image", or "entry" of a snippet.
  noun: string;
  nouns?: string;
  of?: string; // what all of them are, where that says more: "authors"
  list: ChooserList<T>;
  initialId?: number;
  start?: Place[]; // the level of the tree that it opens at, with those above it
  // A row above the search box, such as the snippet type selector.
  toolbar?: ReactNode;
  // A form in place of the list, which the footer submits like that of create.
  form?: { label: string; render: (formId: string) => ReactNode };
  // A button in the footer that replaces the list with a form for a new record, which is then the choice. The form begins with what
  // somebody has searched for. The footer submits it by formId, so it must not have a submit button of its own.
  create?: { heading: string; render: (formId: string, onCreated: (id: number) => void, onBusy: (isBusy: boolean) => void, searched: string) => ReactNode };
  // A creation area that is always visible above the search box, such as the upload panel. It tells whether there are words in it.
  inlineCreate?: { render: (onCreated: (id: number) => void, onTyped: (hasWords: boolean) => void) => ReactNode };
  emptyHint?: ReactNode;
  takes?: string; // the only types there are to choose from, such as "PNG or SVG"
  heading?: string;
  actionLabel?: string;
  actionPending?: boolean;
  topLevel?: { value: number; label: string; hint?: string };
  several?: { inList: number[]; room: number }; // one can choose more than one: what there is already, and how many there may be besides
  // The dialog stays open when this answers false. Without several there is one id.
  onPick: (id: number, ids: number[]) => void | Promise<boolean>;
}) {
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const formId = useId();
  const [ids, setIds] = useState<number[]>([]); // in the order in which they were chosen
  const [creating, setCreating] = useState(false);
  const [isAdding, setAdding] = useState(false);
  const [uploaded, setUploaded] = useState(0); // the last one from here
  // What somebody has typed into a form in here is nowhere else. A click beside the dialog does nothing then, and whatever leaves the form
  // asks first.
  const [isTyped, setTyped] = useState(false);
  const [asked, setAsked] = useState<{ leave: () => void }>();
  const leaveBy = (leave: () => void) => (isTyped ? setAsked({ leave }) : leave());
  const typed = { onInput: (e: FormEvent) => e.currentTarget.contains(e.target as Node) && setTyped(true) }; // and not in a dialog above this one
  const selectButton = useRef<HTMLButtonElement>(null);
  const newButton = useRef<HTMLButtonElement>(null);
  const [searchBox, choices] = [useRef<HTMLDivElement>(null), useRef<HTMLDivElement>(null)];
  // One can type at once. A phone would cover the half of the dialog with its keys. A frame later, because the dialog comes first.
  useEffect(() => {
    if (!open || form || !matchMedia("(pointer: fine)").matches) return;
    const raf = requestAnimationFrame(() => searchBox.current?.querySelector("input")?.focus());
    return () => cancelAnimationFrame(raf);
  }, [open]);
  // The level on screen, with those above it. Empty is the top of the tree.
  const [trail, setTrail] = useState(start);
  const browse = list.browse;
  const browsing = !!browse && q === "";
  const current = trail.length > 0 ? trail[trail.length - 1].id : 0;

  const resource = resourcePath(list.path("", 1));
  useEffect(() => {
    if (open) {
      setQuery("");
      setQ("");
      setPage(1);
      setIds([]);
      setCreating(false);
      setUploaded(0);
      setTrail(start);
      setTyped(false);
    }
  }, [open, resource]);

  useEffect(() => {
    if (query.trim() === q) return; // or whoever is quick would be sent back to the first page
    const t = setTimeout(() => {
      setQ(query.trim());
      setPage(1);
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [query]);

  const isListed = open && !form && !creating; // or it asks for what is not on the screen, and maybe not allowed
  const { data: level, isPending: levelPending, error: levelError, refetch: loadLevel } = useApiQuery<T>(browse && browsing ? browse.path(current, page) : "", {
    enabled: isListed && browsing,
    placeholderData: (rows, from) => (withoutPage(from?.queryKey[1]) === withoutPage(browse?.path(current, page)) ? rows : undefined),
  });

  // The previous page stays on screen while the next one loads.
  const path = list.path(q, page);
  const { data, isPending, isPlaceholderData, error: listError, refetch: loadList } = useApiQuery<T>(path, {
    enabled: isListed && !browsing && path !== "",
    placeholderData: (rows, from) => (resourcePath(String(from?.queryKey[1])) === resource ? rows : undefined),
  });
  const loaded: FetchResult =
    browsing && browse && level ? browse.items(level) : !browsing && data ? list.items(data) : { items: [], total: 0 };
  const { items } = loaded;
  const failure = useFailure(browsing ? levelError : listError, `The ${nouns} could not be loaded.`);
  const total = Number.isFinite(loaded.total) ? loaded.total : items.length;
  const loading = open && (browsing ? levelPending : path !== "" && isPending);
  const room = several?.room ?? 1;
  const isFirst = !several?.inList.length && ids.length === 0;
  const select = (id: number) => setIds((all) => (!several || room === 1 ? [id] : all.includes(id) ? all.filter((other) => other !== id) : all.length < room ? [...all, id] : all));
  const chosen: Chosen = { ids, inList: several?.inList, isFull: room > 1 && ids.length >= room, toggle: select };
  const greyed = items.filter((i) => i.selectable === false);
  // A search has to match the top level's label to show it.
  const topLevelShown = topLevel && (browsing || topLevel.label.toLowerCase().includes(q.toLowerCase()));

  const pick = async (...ids: number[]) => {
    if (ids.length === 0 || (await onPick(ids[0], ids)) !== false) onOpenChange(false);
  };

  const handleNew = (id: number) => {
    void invalidateApi(resource);
    void pick(...(several ? ids.slice(0, room - 1) : []), id);
  };

  // Select what was uploaded, and clear the search that may hide it.
  const handleCreated = useCallback(
    (id: number) => {
      setCreating(false);
      setTyped(false);
      setQuery("");
      setQ("");
      setPage(1);
      select(id);
      setUploaded(id);
      void invalidateApi(resource);
    },
    [resource, room]
  );
  useEffect(() => {
    if (uploaded) selectButton.current?.focus(); // the button that has uploaded it is gone
  }, [uploaded]);

  useEffect(() => {
    if (initialId && ids.length === 0 && items.some((i) => i.id === initialId)) {
      setIds([initialId]);
    }
  }, [items, initialId, ids]);

  const totalPages = Math.max(1, Math.ceil(total / CHOOSER_PER_PAGE));
  const isEmpty = !loading && !failure.message && items.length === 0 && !topLevelShown;
  const place = browsing && trail.length > 0 ? `${trail[trail.length - 1].title}: ` : "";
  const found = uploaded && !q ? "Uploaded and selected" : `${place}${count(total, noun, nouns)}${totalPages > 1 ? `, page ${page} of ${totalPages}` : ""}`;
  const isNew = creating && create;
  const goBack = () => {
    setCreating(false);
    setTyped(false);
    requestAnimationFrame(() => newButton.current?.focus()); // and not the search, or a phone would show its keys
  };

  function drill(item: ChooserItem) {
    setTrail((t) => [...t, item]);
    setPage(1);
  }

  return (
    <Modal isOpen={open} onOpenChange={(open) => (open ? onOpenChange(open) : leaveBy(() => onOpenChange(false)))}>
      <Modal.Backdrop isDismissable={!isTyped}>
        <Modal.Container placement="center" size="lg">
          {/* A table and a grid of pictures do not fit the dialog's lg width. */}
          <Modal.Dialog className={browse || noun === "image" ? "max-w-3xl" : undefined}>
            <Modal.Header>
              <Modal.Heading>{isNew ? create.heading : (heading ?? `Choose ${several ? of : of === nouns ? noun : `from ${of}`}`)}</Modal.Heading>
            </Modal.Header>

            <Modal.Body className="mt-4 flex flex-col gap-3 overflow-x-hidden">
              {isNew ? null : toolbar}
              {form && <div {...typed}>{form.render(formId)}</div>}
              {inlineCreate && <div>{inlineCreate.render(handleCreated, setTyped)}</div>}

              {isNew ? (
                <div {...typed}>{create.render(formId, handleNew, setAdding, query.trim())}</div>
              ) : form ? null : (
                <>
                <div
                  ref={searchBox}
                  onKeyDown={(e) => {
                    const first = e.key === "ArrowDown" && choices.current?.querySelector<HTMLElement>("[role=option][aria-selected=true], [role=option], tbody button");
                    if (!first) return;
                    e.preventDefault();
                    first.focus();
                  }}
                >
                  <SearchInput value={query} onChange={setQuery} placeholder={`Search ${of}`} />
                </div>

                {browsing && (
                  <Trail
                    trail={trail}
                    onUp={(depth) => {
                      setTrail((t) => t.slice(0, depth));
                      setPage(1);
                    }}
                  />
                )}

                {/* It is there from the beginning, or a screen reader would not say what is in it. */}
                <div role="status" className={loading ? "flex items-center justify-center gap-2 py-8 text-muted" : isEmpty ? "py-8 text-center text-sm text-muted" : "sr-only"}>
                  {loading ? (
                    <>
                      <Spinner size="sm" aria-hidden="true" />
                      <span className="text-sm">Loading…</span>
                    </>
                  ) : isEmpty ? (
                    <>
                      {browsing && trail.length > 0 ? "Nothing below this page." : q ? `No ${of} match “${q}”.` : path || browsing ? `No ${of} yet.` : ""}
                      {!q && emptyHint}
                      {takes && <span className="mt-1 block">Only {takes} can be chosen here.</span>}
                    </>
                  ) : (
                    !failure.message && !isPlaceholderData && found
                  )}
                </div>

                {loading || isEmpty ? null : failure.message ? (
                  <FailureBanner failure={failure} retry={browsing ? loadLevel : loadList} />
                ) : browse ? (
                  <div ref={choices} className={`low:max-h-none max-h-[420px] ${IN_BODY}`}>
                    <ChooserTable
                      noun={noun}
                      items={items}
                      chosen={chosen}
                      onOpen={browsing ? drill : undefined}
                      topLevel={topLevelShown ? topLevel : undefined}
                    />
                  </div>
                ) : (
                  <div ref={choices} className="flex min-h-0 flex-col">
                    <ChooserRows noun={noun} items={items} chosen={chosen} onTake={(id) => (ids.length > 0 && several ? void pick(...ids) : chosen.inList?.includes(id) || void pick(id))} />
                  </div>
                )}

                <p className="text-xs text-muted empty:hidden">
                  {greyed.length > 0 && `Greyed ${nouns} cannot be chosen here${browsing && greyed.some((i) => i.subpages) ? ", but you can open them" : ""}. `}
                  {several && Number.isFinite(room) && (
                    <span role="status">{ids.length >= room ? "There is no room for more." : `There is room for ${count(room - ids.length, `${isFirst ? "" : "more "}${noun}`, `${isFirst ? "" : "more "}${nouns}`)}.`}</span>
                  )}
                </p>

                {!loading && <Pager page={page} totalPages={totalPages} onPage={setPage} />}
                </>
              )}
            </Modal.Body>

            <Modal.Footer>
              {isNew ? (
                <>
                  <Button variant="ghost" onPress={() => leaveBy(goBack)}>
                    Back
                  </Button>
                  <Button type="submit" form={formId} variant="primary" isPending={isAdding}>
                    Save and {several ? "add" : "select"}
                  </Button>
                </>
              ) : (
                <>
                  {create && (
                    <Button ref={newButton} variant="secondary" aria-label={`New ${noun}`} className="mr-auto max-sm:w-10 max-sm:min-w-10 max-sm:px-0" onPress={() => setCreating(true)}>
                      <PlusIcon className="size-4" />
                      <span className="max-sm:hidden">New {noun}</span>
                    </Button>
                  )}
                  <Button variant="ghost" onPress={() => onOpenChange(false)}>
                    Cancel
                  </Button>
                  {form ? (
                    <Button type="submit" form={formId}>
                      {form.label}
                    </Button>
                  ) : (
                    <Button
                      ref={selectButton}
                      variant="primary"
                      isPending={actionPending}
                      isDisabled={ids.length === 0}
                      onPress={() => pick(...ids)}
                    >
                      {actionLabel ?? (
                        <span>
                          {/* A phone has no room for all three buttons with all of their words. */}
                          {!several ? "Select" : ids.length > 0 ? `Add ${ids.length}` : "Add"} <span className={create && "max-sm:sr-only"}>{!several || ids.length === 1 ? noun : ids.length > 0 ? nouns : of}</span>
                        </span>
                      )}
                    </Button>
                  )}
                </>
              )}
            </Modal.Footer>
            {/* The last one for the Tab key. The first gets the keyboard whenever a button goes away, and Enter would close it. */}
            <Modal.CloseTrigger aria-label={`Close ${noun} chooser`} />
            <ConfirmDialog
              title="Discard what you have typed?"
              body="It has not been saved yet."
              confirmLabel="Discard"
              isOpen={!!asked}
              onOpenChange={() => setAsked(undefined)}
              action={() => asked?.leave()}
            />
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
