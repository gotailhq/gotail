// Wagtail-style chooser modal: search box, a scrollable list of items with
// context (thumbnail / dimensions / URL), click-to-select rows and a
// Cancel/Select footer. Built on HeroUI v3 Modal, SearchField, Button and
// Spinner primitives; data comes from the server-paginated list endpoints
// (?q + ?page/?per_page).

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Button, Modal, Spinner } from "@heroui/react";
import { PlusIcon } from "../icons";
import { CHOOSER_PER_PAGE } from "./chooserdata";
import { CheckIcon } from "../icons";
import { Pager, SearchInput } from "../ui";

export type ChooserItem = {
  id: number;
  title: string;
  subtitle?: string;
  thumbnail?: string;
};

type FetchResult = { items: ChooserItem[]; total: number };

const SEARCH_DEBOUNCE_MS = 300;

export function ChooseModal({
  open,
  onOpenChange,
  noun,
  fetcher,
  initialId = 0,
  toolbar,
  create,
  inlineCreate,
  emptyHint,
  onPick,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // Singular noun for the heading and search placeholder ("page", "image", …).
  noun: string;
  // (search, page) -> one page of results. Must be referentially stable
  // (useMemo in the parent); a new function each render would refetch.
  fetcher: (q: string, page: number) => Promise<FetchResult>;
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
  onPick: (id: number) => void;
}) {
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const [items, setItems] = useState<ChooserItem[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<number | null>(null);
  const [creating, setCreating] = useState(false);
  const loadSeq = useRef(0);

  // Reset every time the modal opens.
  useEffect(() => {
    if (open) {
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(null);
      setCreating(false);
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

  const load = useCallback(
    (qq: string, p: number) => {
      const seq = ++loadSeq.current;
      setLoading(true);
      fetcher(qq, p)
        .then((res) => {
          if (seq !== loadSeq.current) return; // superseded by a newer request
          setItems(res.items);
          // A missing total (older server shape) must not poison the pager:
          // fall back to the loaded page's own size.
          setTotal(Number.isFinite(res.total) ? res.total : res.items.length);
        })
        .catch(() => {
          if (seq === loadSeq.current) {
            setItems([]);
            setTotal(0);
          }
        })
        .finally(() => {
          if (seq === loadSeq.current) setLoading(false);
        });
    },
    [fetcher]
  );

  useEffect(() => {
    if (open) load(q, page);
  }, [open, q, page, load]);

  // A created item becomes the selection: clear the search so it is visible
  // on page one, then refresh.
  const handleCreated = useCallback(
    (id: number) => {
      setCreating(false);
      setQuery("");
      setQ("");
      setPage(1);
      setSelected(id);
      load("", 1);
    },
    [load]
  );

  // Highlight the current selection when it is on the loaded page.
  useEffect(() => {
    if (initialId && selected === null && items.some((i) => i.id === initialId)) {
      setSelected(initialId);
    }
  }, [items, initialId, selected]);

  const totalPages = Math.max(1, Math.ceil(total / CHOOSER_PER_PAGE));

  return (
    <Modal isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog>
            <Modal.Header>
              <Modal.Heading>Choose {noun}</Modal.Heading>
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

                <div className="max-h-[420px] space-y-1.5 overflow-y-auto pr-1" role="listbox" aria-label={`${noun} choices`}>
                {loading ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-muted">
                    <Spinner size="sm" />
                    <span className="text-sm">Loading…</span>
                  </div>
                ) : items.length === 0 ? (
                  <div className="py-8 text-center text-sm text-muted">
                    {q ? `No ${noun}s match “${q}”.` : `No ${noun}s yet.`}
                    {emptyHint}
                  </div>
                ) : (
                  items.map((item) => (
                    <button
                      key={item.id}
                      type="button"
                      onClick={() => setSelected(item.id)}
                      aria-selected={selected === item.id}
                      className={`flex w-full items-center gap-3 rounded-lg border px-3 py-2 text-left transition-colors ${
                        selected === item.id ? "border-focus bg-accent-soft" : "border-border bg-surface hover:bg-surface-hover"
                      }`}
                    >
                      {item.thumbnail && (
                        <img src={item.thumbnail} alt="" className="size-10 shrink-0 rounded-md object-cover" />
                      )}
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-sm font-medium">{item.title || `${noun} #${item.id}`}</span>
                        {item.subtitle && <span className="block truncate text-xs text-muted">{item.subtitle}</span>}
                      </span>
                      {selected === item.id && <CheckIcon className="size-4 shrink-0 text-accent" />}
                    </button>
                  ))
                )}
                </div>

                <Pager page={page} totalPages={totalPages} onPage={setPage} />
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
                    isDisabled={selected === null}
                    onPress={() => {
                      if (selected !== null) onPick(selected);
                      onOpenChange(false);
                    }}
                  >
                    Select {noun}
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
