// The dialog of every chooser: a search box, a paged list and a Select button.

import { useCallback, useEffect, useId, useState, type ReactNode } from "react";
import { Button, Modal, Spinner, Table } from "@heroui/react";
import { count } from "../format";
import { useFailure } from "../hooks";
import { CheckIcon, ChevronRightIcon, PlusIcon } from "../icons";
import { CHOOSER_PER_PAGE, type ChooserItem } from "./chooserdata";
import { invalidateApi, useApiQuery } from "../query";
import { FailureBanner, MutedText, PageStatus, Pager, SearchInput, TableSurface } from "../ui";

type FetchResult = { items: ChooserItem[]; total: number };

// ChooserList says how a chooser reads its endpoint. With browse, the modal walks a tree
// while the search box is empty.
export type ChooserList<T> = {
  path: (q: string, page: number) => string;
  items: (data: T) => FetchResult;
  // table shows title, type and status columns instead of compact rows.
  table?: boolean;
  browse?: {
    path: (parent: number, page: number) => string;
    items: (data: any) => FetchResult;
    // The name of the top of the tree ("All pages").
    rootLabel?: string;
  };
};

const SEARCH_DEBOUNCE_MS = 300;

// resourcePath turns "/pages?flat=true&q=…" into "/pages".
function resourcePath(path: string): string {
  return path.split("?")[0];
}

// ChooserRow has separate buttons to pick a row and to open what is below it: a row that
// cannot be picked can still be opened.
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
  // The top of the tree as a pick, which no listing returns.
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
                      {/* This button stretches over the whole row. The Open button is
                          raised above it. */}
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
                          <span className="text-xs font-normal text-muted">{count(item.subpages, "page")}</span>
                        ) : null}
                      </button>
                    </Table.Cell>
                    <Table.Cell className="text-muted">{item.meta}</Table.Cell>
                    <Table.Cell>{item.live !== undefined && <PageStatus live={item.live} changed={item.changed} />}</Table.Cell>
                    <Table.Cell style={{ textAlign: "right" }}>
                      {onOpen && item.hasChildren && (
                        <span className="relative z-10 inline-flex" title={`Open ${item.title}`}>
                          {/* A ghost button's default hover is invisible on a hovered
                              row. */}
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

// Trail shows the pages opened to get to this level. Each leads back up.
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
  // Singular, for the heading and the search placeholder ("page", "image", …).
  noun: string;
  list: ChooserList<T>;
  // The field's current value.
  initialId?: number;
  // A row above the search box, such as the snippet type selector.
  toolbar?: ReactNode;
  // A button that replaces the list with a form for a new record. The dialog's footer
  // submits that form by formId, so the panel must not have a submit button of its own.
  create?: { label: string; render: (formId: string, onCreated: (id: number) => void, onCancel: () => void) => ReactNode };
  // A creation area that is always visible above the search box, such as the upload panel.
  inlineCreate?: { render: (onCreated: (id: number) => void) => ReactNode };
  emptyHint?: ReactNode;
  heading?: string;
  actionLabel?: string;
  actionPending?: boolean;
  // The top of the tree as a pick above the list.
  topLevel?: { value: number; label: string; hint?: string };
  // The dialog stays open when this answers false.
  onPick: (id: number) => void | Promise<boolean>;
}) {
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const formId = useId();
  const [selected, setSelected] = useState<number | null>(null);
  const [creating, setCreating] = useState(false);
  // The pages opened to get to the level on screen. Empty is the top of the tree.
  const [trail, setTrail] = useState<ChooserItem[]>([]);
  const browse = list.browse;
  const browsing = !!browse && q === "";
  const current = trail.length > 0 ? trail[trail.length - 1].id : 0;

  const resource = resourcePath(list.path("", 1));
  useEffect(() => {
    if (open) {
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(null);
      setCreating(false);
      setTrail([]);
    }
  }, [open, resource]);

  useEffect(() => {
    const t = setTimeout(() => {
      setQ(query.trim());
      setPage(1);
    }, SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [query]);

  const { data: level, isPending: levelPending, error: levelError, refetch: loadLevel } = useApiQuery<any>(browse && browsing ? browse.path(current, page) : "", {
    enabled: open && browsing,
  });

  // The previous page stays on screen while the next one loads.
  const path = list.path(q, page);
  const { data, isPending, error: listError, refetch: loadList } = useApiQuery<T>(path, {
    enabled: open && !browsing && path !== "",
    placeholderData: (rows, from) => (resourcePath(String(from?.queryKey[1])) === resource ? rows : undefined),
  });
  const loaded: FetchResult =
    browsing && browse && level ? browse.items(level) : !browsing && data ? list.items(data) : { items: [], total: 0 };
  const { items } = loaded;
  const failure = useFailure(browsing ? levelError : listError, `The ${noun}s could not be loaded.`);
  const total = Number.isFinite(loaded.total) ? loaded.total : items.length;
  const loading = open && (browsing ? levelPending : path !== "" && isPending);
  const greyed = browsing && items.some((i) => i.selectable === false);
  // A search has to match the top level's label to show it.
  const topLevelShown = topLevel && (browsing || topLevel.label.toLowerCase().includes(q.toLowerCase()));

  // Select the new record, and clear the search that may hide it.
  const handleCreated = useCallback(
    (id: number) => {
      setCreating(false);
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(id);
      void invalidateApi(resource);
    },
    [resource]
  );

  // Select the field's current value once it is in the list.
  useEffect(() => {
    if (initialId && selected === null && items.some((i) => i.id === initialId)) {
      setSelected(initialId);
    }
  }, [items, initialId, selected]);

  const totalPages = Math.max(1, Math.ceil(total / CHOOSER_PER_PAGE));

  function drill(item: ChooserItem) {
    setTrail((t) => [...t, item]);
    setPage(1);
  }

  return (
    <Modal isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          {/* A table does not fit the dialog's lg width. */}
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
                  {create.render(formId, handleCreated, () => setCreating(false))}
                </div>
              ) : (
                <>
                <SearchInput value={query} onChange={setQuery} placeholder={`Search ${noun}s`} />

                {browsing && (
                  <Trail
                    root={browse?.rootLabel ?? `All ${noun}s`}
                    trail={trail}
                    onUp={(depth) => {
                      setTrail((t) => t.slice(0, depth));
                      setPage(1);
                    }}
                  />
                )}

                {loading ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-muted">
                    <Spinner size="sm" />
                    <span className="text-sm">Loading…</span>
                  </div>
                ) : failure.message ? (
                  <FailureBanner failure={failure} retry={browsing ? loadLevel : loadList} />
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

                {!loading && <Pager page={page} totalPages={totalPages} onPage={setPage} />}
                </>
              )}
            </Modal.Body>

            <Modal.Footer className="flex items-center justify-end gap-2 p-4">
              {creating && create ? (
                <>
                  <Button variant="ghost" onPress={() => setCreating(false)}>
                    Cancel
                  </Button>
                  <Button type="submit" form={formId} variant="primary">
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
                    onPress={async () => {
                      if (selected === null || (await onPick(selected)) !== false) onOpenChange(false);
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
