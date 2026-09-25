// Global admin search: the sidebar's magnifier button — and Ctrl/Cmd+K from
// anywhere in the admin — opens a modal that searches every content type at
// once through /search. Each row carries the label and the path the server
// already knows for that record, so picking one lands on its edit screen.

import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { Button, Chip, Modal, Spinner } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import { ApiError } from "./api";
import { useApiQuery } from "./query";
import { SearchIcon } from "./icons";
import { SearchInput } from "./ui";

// One row of /search's answer. url is already the SPA-relative admin path (the
// router basename strips /admin), so it goes straight to navigate().
type SearchResult = {
  type: string;
  type_label: string;
  id: number;
  title: string;
  url: string;
  // Pages only: false marks a draft. Absent for every other type.
  live?: boolean;
  snippet: string;
};

type SearchResponse = { q: string; count: number; results: SearchResult[] };

// Typing settles into one request after this long. Close to the chooser modal's
// 300ms, so the two search boxes feel the same.
const SEARCH_DEBOUNCE_MS = 250;
const RESULT_LIMIT = 20;

export function SearchModal({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const nav = useNavigate();
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [active, setActive] = useState(-1);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  // Reset every time the modal opens: the last search must not greet the next
  // visit, and neither must its results.
  useEffect(() => {
    if (!open) return;
    setQuery("");
    setQ("");
    setActive(-1);
  }, [open]);

  // Typing starts in the search box, not on the dialog's first tabbable element
  // (the close button), which is what the modal's own focus scope picks. A frame
  // is deferred so this cannot lose a race with that focus, or with the portal
  // the dialog is mounted into.
  useEffect(() => {
    if (!open) return;
    const raf = requestAnimationFrame(() => bodyRef.current?.querySelector("input")?.focus());
    return () => cancelAnimationFrame(raf);
  }, [open]);

  // Debounced search: typing settles into q.
  useEffect(() => {
    const t = setTimeout(() => setQ(query.trim()), SEARCH_DEBOUNCE_MS);
    return () => clearTimeout(t);
  }, [query]);

  // The term is part of the path, so each one is its own cached answer (see
  // query.tsx). A blank query is never sent — the modal shows a hint in its
  // place — and the previous term's rows stay on screen while the next ones
  // arrive. A reply to a superseded term cannot land in the list: the query it
  // belongs to is a different cache entry.
  const path = `/search?q=${encodeURIComponent(q)}&limit=${RESULT_LIMIT}`;
  const { data, error, isPending, isFetching } = useApiQuery<SearchResponse>(path, {
    enabled: !!q,
    placeholderData: keepPreviousData,
  });
  const results = useMemo(() => (Array.isArray(data?.results) ? data.results : []), [data]);
  // Pending or in flight: the old term's rows are still on screen under the
  // spinner, which is why the list is not emptied while a new term loads.
  const loading = !!q && (isPending || isFetching);

  // The first row of a new answer is the highlighted one; an answer with no rows
  // — and a failed one — leaves nothing to open with Enter.
  useEffect(() => {
    setActive(results.length > 0 ? 0 : -1);
  }, [results]);

  useEffect(() => {
    if (!error) return;
    setActive(-1);
  }, [error]);

  const openResult = useCallback(
    (r: SearchResult) => {
      nav(r.url);
      onOpenChange(false);
    },
    [nav, onOpenChange]
  );

  // The arrows and Enter live on this wrapper rather than on the field, so they
  // keep working once focus sits on a row's button. Escape is left alone:
  // HeroUI's modal already closes on it.
  const onKeyDown = (e: ReactKeyboardEvent<HTMLDivElement>) => {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (results.length === 0) return;
      e.preventDefault(); // keep the caret still and the list from scrolling
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive((i) => (i < 0 ? (step > 0 ? 0 : results.length - 1) : (i + step + results.length) % results.length));
      return;
    }
    if (e.key === "Enter" && active >= 0 && active < results.length) {
      e.preventDefault(); // no form here, but Enter must not activate anything else
      openResult(results[active]);
    }
  };

  return (
    <Modal isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog>
            <Modal.Header>
              <Modal.Heading>Search</Modal.Heading>
              <Modal.CloseTrigger aria-label="Close search" />
            </Modal.Header>

            <Modal.Body className="flex flex-col gap-3 p-4">
              <div ref={bodyRef} className="flex flex-col gap-3" onKeyDown={onKeyDown}>
                <SearchInput value={query} onChange={setQuery} placeholder="Search all content" />

                <div className="max-h-[420px] space-y-1.5 overflow-y-auto pr-1" role="listbox" aria-label="Search results">
                {loading ? (
                  <div className="flex items-center justify-center gap-2 py-8 text-muted">
                    <Spinner size="sm" />
                    <span className="text-sm">Searching…</span>
                  </div>
                ) : error ? (
                  <div className="py-8 text-center text-sm text-danger">
                    {error instanceof ApiError ? error.message : "Search failed"}
                  </div>
                ) : results.length === 0 ? (
                  <div className="py-8 text-center text-sm text-muted">
                    {q ? `No matches for “${q}”.` : "Type to search pages, snippets, images and documents."}
                  </div>
                ) : (
                  results.map((r, i) => (
                    <button
                      key={`${r.type}:${r.id}`}
                      type="button"
                      onClick={() => openResult(r)}
                      // Pointer and keyboard share one highlight, so Enter opens
                      // the row the pointer is resting on.
                      onMouseEnter={() => setActive(i)}
                      aria-selected={i === active}
                      className={`flex w-full flex-col gap-0.5 rounded-lg border px-3 py-2 text-left transition-colors ${
                        i === active ? "border-focus bg-accent-soft" : "border-border bg-surface hover:bg-surface-hover"
                      }`}
                    >
                      <span className="flex w-full items-center gap-2">
                        <span className="min-w-0 flex-1 truncate text-sm font-medium">{r.title || "Untitled"}</span>
                        {r.live === false && (
                          <Chip color="warning" variant="soft" size="sm">
                            Draft
                          </Chip>
                        )}
                      </span>
                      <span className="block truncate text-xs text-muted">{r.type_label}</span>
                      {r.snippet && <span className="block text-xs text-muted line-clamp-2">{r.snippet}</span>}
                    </button>
                  ))
                )}
                </div>
              </div>
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

// The sidebar affordance: an outlined button with the magnifier, the label and
// the shortcut it answers to. It is not a nav entry — search spans every section
// and every signed-in account may use it — so it shows the key combination
// instead of pretending to be a section.
//
// onOpen fires as the modal comes up, which the shell uses to drop the off-canvas
// sidebar on narrow screens before the modal covers it.
export function SearchButton({ onOpen }: { onOpen?: () => void }) {
  const [open, setOpen] = useState(false);

  // The listener below is registered once, so it reads the latest callback
  // through a ref rather than being torn down and rebuilt on every shell render.
  const onOpenRef = useRef(onOpen);
  useEffect(() => {
    onOpenRef.current = onOpen;
  });

  const show = useCallback(() => {
    onOpenRef.current?.();
    setOpen(true);
  }, []);

  // Ctrl/Cmd+K opens the search from anywhere in the admin. preventDefault keeps
  // the browser's own shortcut (its address-bar search, among others) from firing.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "k") return;
      e.preventDefault();
      show();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [show]);

  // The badge names the key this platform's keyboard has: the handler accepts
  // both, but telling a Mac user to press Ctrl is telling them the wrong thing.
  const mod = useMemo(() => (/mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent) ? "⌘" : "Ctrl"), []);

  return (
    <>
      <Button
        aria-label="Search all content"
        variant="outline"
        // The sidebar is dark and the outline variant is not: it draws the
        // light theme's near-black text and border, which disappear here — so
        // both are restated in the terms the nav entries are drawn in.
        //
        // rounded-xl is the field radius (calc(var(--radius) * 1.5)), which is
        // what the sign-in form's button picks up from the field tokens; the
        // bare .button rule is twice that and reads as a pill in a sidebar row.
        className="mb-1 w-full justify-start rounded-xl border-white/15 font-light text-zinc-300 hover:border-white/25 hover:bg-white/10 hover:text-white"
        onPress={show}
      >
        <SearchIcon className="size-4 shrink-0" />
        <span>Search</span>
        <span className="ms-auto inline-flex gap-0.5">
          <kbd className="rounded-md border border-white/20 bg-white/10 px-1.5 font-sans text-xs">{mod}</kbd>
          <kbd className="rounded-md border border-white/20 bg-white/10 px-1.5 font-sans text-xs">K</kbd>
        </span>
      </Button>
      <SearchModal open={open} onOpenChange={setOpen} />
    </>
  );
}
