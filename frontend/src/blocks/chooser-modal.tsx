// Wagtail-style chooser modal: search box, a scrollable list of items with
// context (thumbnail / dimensions / URL), click-to-select rows and a
// Cancel/Select footer. Built on HeroUI v3 Modal, SearchField, Button and
// Spinner primitives; data comes from the server-paginated list endpoints
// (?q + ?page/?per_page).
//
// The list is a cached query keyed by the path it asks for (see query.tsx), so
// the same page of the same search is one request shared with any screen asking
// the same thing, and paging back to a page already visited paints from the
// cache while it revalidates. Nothing here has to sequence requests by hand: the
// key does that.

import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Button, Modal, Spinner, Table } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { PlusIcon } from "../icons";
import { CHOOSER_PER_PAGE, type ChooserItem } from "./chooserdata";
import { CheckIcon, ChevronRightIcon } from "../icons";
import { invalidateApi, useApiQuery } from "../query";
import { MutedText, Pager, RevisionStatus, SearchInput, TableSurface } from "../ui";

type FetchResult = { items: ChooserItem[]; total: number };

// How one chooser reads its endpoint: the path to ask for one page of results,
// and how to turn that answer into rows. The path is the cache key, so the same
// function may be built inline on every render.
//
// A chooser whose targets live in a tree also describes how to walk it: the modal
// browses it while the search box is empty, and falls back to searching the whole
// set the moment something is typed.
export type ChooserList<T> = {
  path: (q: string, page: number) => string;
  items: (data: T) => FetchResult;
  // table shows the rows the way the record's own list screen shows them — title,
  // type, URL and state — rather than as compact picker rows. The actions those
  // screens carry are left out: here a row is a pick.
  table?: boolean;
  browse?: {
    path: (parent: number) => string;
    items: (data: any) => ChooserItem[];
    // What the top of the tree is called in the trail ("All pages").
    rootLabel?: string;
  };
};

const SEARCH_DEBOUNCE_MS = 300;

// The resource a list path belongs to ("/pages?flat=true&q=…" -> "/pages"):
// what creating something inside the modal invalidates, so the new record
// appears here and on every other screen reading the same list.
function resourcePath(path: string): string {
  return path.split("?")[0];
}

// ChooserRow is one row of the list: a pick, and — while browsing a tree — a way
// into what is below it. The two are separate affordances so a row the picker
// refuses to choose can still be opened; its title says why it is greyed.
function ChooserRow({
  noun,
  item,
  selected,
  onSelect,
  onOpen,
}: {
  noun: string;
  item: ChooserItem;
  selected: boolean;
  onSelect: () => void;
  onOpen?: () => void;
}) {
  const unchoosable = item.selectable === false;
  return (
    <div className="flex items-stretch gap-1">
      <button
        type="button"
        onClick={unchoosable ? undefined : onSelect}
        aria-selected={selected}
        aria-disabled={unchoosable || undefined}
        title={item.why || undefined}
        className={`flex min-w-0 flex-1 items-center gap-3 rounded-lg border px-3 py-2 text-left transition-colors ${
          unchoosable
            ? "cursor-default border-border bg-surface-secondary text-muted"
            : selected
              ? "border-focus bg-accent-soft"
              : "border-border bg-surface hover:bg-surface-hover"
        }`}
      >
        {item.thumbnail && (
          <img src={item.thumbnail} alt="" loading="lazy" className="size-10 shrink-0 rounded-md object-cover" />
        )}
        <span className="min-w-0 flex-1">
          <span className={`block truncate text-sm font-medium ${unchoosable ? "" : "text-text"}`}>
            {item.title || `${noun} #${item.id}`}
          </span>
          {item.subtitle && <span className="block truncate text-xs text-muted">{item.subtitle}</span>}
        </span>
        {selected && <CheckIcon className="size-4 shrink-0 text-accent" />}
      </button>
      {onOpen && (
        <button
          type="button"
          onClick={onOpen}
          aria-label={`Open ${item.title || `${noun} #${item.id}`}`}
          className="shrink-0 rounded-lg border border-border bg-surface px-2 text-muted transition-colors hover:bg-surface-hover hover:text-text"
        >
          <ChevronRightIcon className="size-4" />
        </button>
      )}
    </div>
  );
}

// ChooserTable shows the rows the way the record's own list screen does: the same
// columns in the same order, with the actions left out because a row here is a
// pick. A row the picker refuses is greyed where the list screen would show it
// normally, and keeps its way in when there is something below it.
function ChooserTable({
  noun,
  items,
  selected,
  onSelect,
  onOpen,
  topLevel,
}: {
  noun: string;
  items: ChooserItem[];
  selected: number | null;
  onSelect: (id: number) => void;
  onOpen?: (item: ChooserItem) => void;
  // The top of the tree as a pick of its own: no listing returns it, and it is
  // what "not inside any other page" resolves to.
  topLevel?: { value: number; label: string; hint?: string };
}) {
  return (
    <TableSurface>
      <Table variant="secondary">
        <Table.ScrollContainer>
          <Table.Content aria-label={`${noun} choices`}>
            <Table.Header>
              <Table.Column isRowHeader style={{ minWidth: "180px" }}>
                Title
              </Table.Column>
              <Table.Column style={{ minWidth: "110px" }}>Type</Table.Column>
              <Table.Column style={{ minWidth: "120px" }}>Status</Table.Column>
              <Table.Column style={{ width: "48px" }}>
                <span className="sr-only">Open</span>
              </Table.Column>
            </Table.Header>
            <Table.Body>
              {topLevel && (
                <Table.Row
                  className={`group relative ${selected === topLevel.value ? "bg-accent-soft" : "hover:bg-surface-hover"}`}
                >
                  <Table.Cell>
                    <button
                      type="button"
                      onClick={() => onSelect(topLevel.value)}
                      aria-selected={selected === topLevel.value}
                      className={`cursor-pointer text-left font-medium after:absolute after:inset-0 after:content-[''] ${
                        selected === topLevel.value ? "text-accent" : "group-hover:text-accent"
                      }`}
                    >
                      {topLevel.label}
                    </button>
                  </Table.Cell>
                  <Table.Cell />
                  <Table.Cell className="text-muted">{topLevel.hint}</Table.Cell>
                  <Table.Cell />
                </Table.Row>
              )}
              {items.map((item) => {
                const unchoosable = item.selectable === false;
                const isSelected = selected === item.id;
                return (
                  <Table.Row
                    key={item.id}
                    className={`group relative ${
                      isSelected ? "bg-accent-soft" : unchoosable ? "" : "hover:bg-surface-hover"
                    }`}
                  >
                    <Table.Cell>
                      {/* The whole row picks: the button stretches over it, and
                          what sits above the stretch (the way into a section)
                          opts out. */}
                      <button
                        type="button"
                        onClick={unchoosable ? undefined : () => onSelect(item.id)}
                        aria-selected={isSelected}
                        aria-disabled={unchoosable || undefined}
                        title={item.why || undefined}
                        className={`flex flex-wrap items-baseline gap-2 text-left font-medium after:absolute after:inset-0 after:content-[''] ${
                          unchoosable
                            ? "cursor-default text-muted"
                            : `cursor-pointer ${isSelected ? "text-accent" : "group-hover:text-accent"}`
                        }`}
                      >
                        {item.title || `${noun} #${item.id}`}
                        {item.subpages ? (
                          <span className="text-xs font-normal text-muted">
                            {item.subpages} sub-page{item.subpages === 1 ? "" : "s"}
                          </span>
                        ) : null}
                      </button>
                    </Table.Cell>
                    <Table.Cell className="text-muted">{item.meta}</Table.Cell>
                    <Table.Cell>{item.status ? <RevisionStatus status={item.status as never} /> : null}</Table.Cell>
                    <Table.Cell style={{ textAlign: "right" }}>
                      {onOpen && item.hasChildren && (
                        <span className="relative z-10 inline-flex" title={`Open this section (${item.subpages} pages)`}>
                          {/* Its own hover, not the row's: a ghost button over a
                              row that lights up under the cursor is invisible. */}
                          <Button
                            size="sm"
                            variant="ghost"
                            className="size-8 min-w-8 cursor-pointer rounded-full p-0 hover:bg-accent-soft hover:text-accent"
                            aria-label={`Open ${item.title || `${noun} #${item.id}`}`}
                            onPress={() => onOpen(item)}
                          >
                            <ChevronRightIcon className="size-4" />
                          </Button>
                        </span>
                      )}
                    </Table.Cell>
                  </Table.Row>
                );
              })}
            </Table.Body>
          </Table.Content>
        </Table.ScrollContainer>
      </Table>
    </TableSurface>
  );
}

// Trail is where the browse mode is: every page opened to get to the level on
// screen, each one a way back up to it.
function Trail({
  root,
  trail,
  onUp,
}: {
  root: string;
  trail: ChooserItem[];
  onUp: (depth: number) => void;
}) {
  return (
    <nav aria-label="Page location" className="flex flex-wrap items-center gap-1 text-xs">
      <button
        type="button"
        onClick={() => onUp(0)}
        className={`rounded px-1.5 py-0.5 transition-colors ${
          trail.length === 0 ? "font-medium text-text" : "text-accent hover:bg-surface-hover"
        }`}
      >
        {root}
      </button>
      {trail.map((node, i) => (
        <span key={node.id} className="flex items-center gap-1">
          <span aria-hidden className="text-muted">
            /
          </span>
          <button
            type="button"
            onClick={() => onUp(i + 1)}
            className={`rounded px-1.5 py-0.5 transition-colors ${
              i === trail.length - 1 ? "font-medium text-text" : "text-accent hover:bg-surface-hover"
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
  list,
  initialId = 0,
  toolbar,
  create,
  inlineCreate,
  emptyHint,
  heading,
  actionLabel,
  actionPending,
  topLevel,
  onPick,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // Singular noun for the heading and search placeholder ("page", "image", …).
  noun: string;
  // The endpoint behind the list: path(q, page) is both what is fetched and the
  // query key, and items() maps its answer to rows.
  list: ChooserList<T>;
  // The field's current value; highlighted if it appears in the loaded list.
  initialId?: number;
  // Optional row above the search box (e.g. the snippet type selector).
  toolbar?: ReactNode;
  // Inline "create new" affordance: a button that swaps the search/list area
  // for a create panel (snippet form). While the panel is open the footer
  // takes over as the action row: Cancel closes the panel, and the primary
  // button submits the panel's form (identified by formId) — so there is only
  // ever one button row. The panel reports the new item's id via onCreated,
  // which selects it and refreshes the list; onCancel just closes the panel.
  create?: { label: string; formId?: string; render: (onCreated: (id: number) => void, onCancel: () => void) => ReactNode };
  // Always-visible inline creation area above the search box (e.g. a compact
  // upload drop zone that reveals its fields once a file is chosen). Unlike
  // `create`, it never hides the list.
  inlineCreate?: { render: (onCreated: (id: number) => void) => ReactNode };
  // Shown when there are no results at all (library empty / no match).
  emptyHint?: ReactNode;
  // heading and actionLabel replace the default "Choose x" / "Select x" wording,
  // for the dialogs that are not a field picker (moving pages).
  heading?: string;
  actionLabel?: string;
  actionPending?: boolean;
  // The top of the tree as a pick of its own, offered above every listing: it is
  // how a page is created outside every other page, and how one is moved there.
  topLevel?: { value: number; label: string; hint?: string };
  onPick: (id: number) => void;
}) {
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<number | null>(null);
  const [creating, setCreating] = useState(false);
  // Where the browse mode is: the pages opened to get here, the last one being
  // the level on screen. Empty is the top of the tree.
  const [trail, setTrail] = useState<ChooserItem[]>([]);
  const browse = list.browse;
  const browsing = !!browse && q === "";
  const current = trail.length > 0 ? trail[trail.length - 1].id : 0;

  // Reset every time the modal opens.
  useEffect(() => {
    if (open) {
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(null);
      setCreating(false);
      setTrail([]);
    }
  }, [open]);

  // Debounced search: typing settles into q, which restarts at page 1.
  useEffect(() => {
    const t = setTimeout(() => {
      setQ(query.trim());
      setPage(1);
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [query]);

  // One level of the tree, while browsing. Nothing is fetched until the modal is
  // open, and only the level on screen is fetched at all.
  const { data: level, isPending: levelPending } = useApiQuery<any>(browse && browsing ? browse.path(current) : "", {
    enabled: open && browsing,
  });

  // One page of search results, otherwise. The previous page stays on screen
  // while the next one arrives, so paging does not flash an empty list.
  const { data, isPending } = useApiQuery<T>(list.path(q, page), {
    enabled: open && !browsing,
    placeholderData: keepPreviousData,
  });
  const loaded: FetchResult = data && !browsing ? list.items(data) : { items: [], total: 0 };
  const browseItems: ChooserItem[] = level && browsing && browse ? browse.items(level) : [];
  // A missing total (older server shape) must not poison the pager: fall back
  // to the loaded page's own size.
  const items: ChooserItem[] = browsing ? browseItems : loaded.items;
  const total = browsing ? browseItems.length : Number.isFinite(loaded.total) ? loaded.total : loaded.items.length;
  const loading = open && (browsing ? levelPending : isPending);
  const greyed = browsing && browseItems.some((i) => i.selectable === false);
  // The top level is offered while browsing, and in a search only when the search
  // is for it — it is a row like any other, not one that ignores what was typed.
  const topLevelShown = topLevel && (browsing || topLevel.label.toLowerCase().includes(q.toLowerCase()));

  // A created item becomes the selection: clear the search so it is visible
  // on page one, then drop the cached list so it shows up.
  const handleCreated = useCallback(
    (id: number) => {
      setCreating(false);
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(id);
      void invalidateApi(resourcePath(list.path("", 1)));
    },
    [list]
  );

  // Highlight the current selection when it is on the loaded page.
  useEffect(() => {
    if (initialId && selected === null && items.some((i) => i.id === initialId)) {
      setSelected(initialId);
    }
  }, [items, initialId, selected]);

  const totalPages = Math.max(1, Math.ceil(total / CHOOSER_PER_PAGE));

  function drill(item: ChooserItem) {
    setTrail((t) => [...t, item]);
  }

  return (
    <Modal isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          {/* A picker showing its rows as a table needs the room a table takes:
              the dialog's own lg width leaves the columns scrolling sideways. */}
          <Modal.Dialog className={list.table ? "max-w-3xl" : undefined}>
            <Modal.Header>
              <Modal.Heading>{heading ?? `Choose ${noun}`}</Modal.Heading>
              <Modal.CloseTrigger aria-label={`Close ${noun} chooser`} />
            </Modal.Header>

            <Modal.Body className="flex flex-col gap-3 p-4">
              {toolbar}
              {create && !creating && (
                <div>
                  <Button size="sm" variant="secondary" onPress={() => setCreating(true)}>
                    <PlusIcon className="size-4" />
                    {create.label}
                  </Button>
                </div>
              )}
              {inlineCreate && inlineCreate.render(handleCreated)}

              {creating && create ? (
                <div className="rounded-lg border border-border bg-surface-secondary p-3">
                  {create.render(handleCreated, () => setCreating(false))}
                </div>
              ) : (
                <>
                <SearchInput value={query} onChange={setQuery} placeholder={`Search ${noun}s`} />

                {browsing && (
                  <Trail
                    root={browse?.rootLabel ?? `All ${noun}s`}
                    trail={trail}
                    onUp={(depth) => setTrail((t) => t.slice(0, depth))}
                  />
                )}

                {loading ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-muted">
                    <Spinner size="sm" />
                    <span className="text-sm">Loading…</span>
                  </div>
                ) : items.length === 0 && !topLevelShown ? (
                  <div className="py-8 text-center text-sm text-muted">
                    {browsing
                      ? trail.length === 0
                        ? `No ${noun}s yet.`
                        : "Nothing below this page."
                      : q
                        ? `No ${noun}s match “${q}”.`
                        : `No ${noun}s yet.`}
                    {emptyHint}
                  </div>
                ) : list.table ? (
                  <div className="max-h-[420px] overflow-y-auto pr-1">
                    <ChooserTable
                      noun={noun}
                      items={items}
                      selected={selected}
                      onSelect={setSelected}
                      onOpen={browsing ? drill : undefined}
                      topLevel={topLevelShown ? topLevel : undefined}
                    />
                  </div>
                ) : (
                  <div className="max-h-[420px] space-y-1.5 overflow-y-auto pr-1" role="listbox" aria-label={`${noun} choices`}>
                    {items.map((item) => (
                      <ChooserRow
                        key={item.id}
                        noun={noun}
                        item={item}
                        selected={selected === item.id}
                        onSelect={() => setSelected(item.id)}
                        onOpen={browsing && item.hasChildren ? () => drill(item) : undefined}
                      />
                    ))}
                  </div>
                )}

                {greyed && (
                  <MutedText className="text-xs">
                    Greyed {noun}s can be opened, but not chosen here — the ones this field accepts are inside them.
                  </MutedText>
                )}

                {!browsing && <Pager page={page} totalPages={totalPages} onPage={setPage} />}
                </>
              )}
            </Modal.Body>

            <Modal.Footer className="flex items-center justify-end gap-2 p-4">
              {creating && create ? (
                <>
                  <Button variant="ghost" onPress={() => setCreating(false)}>
                    Cancel
                  </Button>
                  <Button type="submit" form={create.formId ?? "snippet-create-form"} variant="primary">
                    {create.label}
                  </Button>
                </>
              ) : (
                <>
                  <Button variant="ghost" onPress={() => onOpenChange(false)}>
                    Cancel
                  </Button>
                  <Button
                    variant="primary"
                    isPending={actionPending}
                    isDisabled={selected === null}
                    onPress={() => {
                      if (selected !== null) onPick(selected);
                      onOpenChange(false);
                    }}
                  >
                    {actionLabel ?? `Select ${noun}`}
                  </Button>
                </>
              )}
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}
