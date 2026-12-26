// Global search: a modal over /search, opened from the sidebar or with Ctrl/Cmd+K.

import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { Chip, Modal, Select, Spinner } from "@heroui/react";
import { useNavigate } from "react-router-dom";
import { ApiError } from "./api";
import { useAuth } from "./auth";
import { count } from "./format";
import { SelectList } from "./form-layout";
import { useLatest } from "./hooks";
import { useApiQuery } from "./query";
import { SearchIcon } from "./icons";
import { Named } from "./buttons";
import { SearchInput } from "./list";

// url is a router path, without the /admin prefix.
type SearchResult = {
  type: string;
  type_label: string;
  id: number;
  title: string;
  url: string;
  // false marks a draft page; other types are always true.
  live?: boolean;
  snippet: string;
  site?: string; // of a page, if there are several
};

type SearchResponse = { q: string; count: number; results: SearchResult[] };

const SEARCH_DEBOUNCE_MS = 250;
const RESULT_LIMIT = 20;
const ALL = "all";

function SearchModal({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const nav = useNavigate();
  const { sites } = useAuth();
  const [chosen, setChosen] = useState(ALL); // it stays when the box is opened again
  const site = sites.some(({ id }) => String(id) === chosen) ? chosen : ALL;
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [active, setActive] = useState(-1);
  const listId = useId();
  const bodyRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    setQuery("");
    setQ("");
    setActive(-1);
  }, [open]);

  // A frame later, because the modal focuses its close button first, and the list of sites its own.
  const focus = () => requestAnimationFrame(() => bodyRef.current?.querySelector("input")?.focus());
  useEffect(() => {
    if (!open) return;
    const raf = focus();
    return () => cancelAnimationFrame(raf);
  }, [open]);

  const wanted = query.trim();
  useEffect(() => {
    const t = setTimeout(() => setQ(wanted), wanted ? SEARCH_DEBOUNCE_MS : 0);
    return () => clearTimeout(t);
  }, [wanted]);

  const path = `/search?q=${encodeURIComponent(q)}&limit=${RESULT_LIMIT}${site === ALL ? "" : `&site=${site}`}`;
  const { data, error, isPending } = useApiQuery<SearchResponse>(path, {
    enabled: !!q,
  });
  const loading = wanted !== q || (!!q && isPending);
  const results = useMemo(() => (q && !loading ? (data?.results ?? []) : []), [data, q, loading]);

  useEffect(() => {
    setActive(results.length > 0 ? 0 : -1);
  }, [results]);
  useEffect(() => {
    bodyRef.current?.querySelector("[aria-selected=true]")?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const openResult = (r: SearchResult) => {
    nav(r.url);
    onOpenChange(false);
  };

  // The keyboard stays in the search box. On the wrapper, because a browser also lets Tab into a list that scrolls.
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

  const said = loading
    ? "Searching…"
    : error
      ? error instanceof ApiError ? error.message : "Search failed"
      : !q
        ? "Type to search your content, images and documents."
        : results.length > 0 ? count(results.length, "result") : `No matches for “${q}”.`;

  return (
    <Modal isOpen={open} onOpenChange={onOpenChange}>
      <Modal.Backdrop>
        <Modal.Container placement="center" size="lg">
          <Modal.Dialog>
            <Modal.Header className="flex-row items-center gap-3">
              <Modal.Heading>Search</Modal.Heading>
              {sites.length > 0 && (
                <Select aria-label="Site" className="w-56 min-w-0" value={site} onChange={(next) => setChosen(String(next))} onOpenChange={(isOpen) => !isOpen && focus()}>
                  <SelectList options={[{ value: ALL, label: "All sites" }, ...sites.map(({ id, name }) => ({ value: String(id), label: name }))]} />
                </Select>
              )}
              <Modal.CloseTrigger aria-label="Close search" />
            </Modal.Header>

            <Modal.Body className="flex flex-col gap-3 p-4">
              <div ref={bodyRef} className="flex flex-col gap-3" onKeyDown={onKeyDown}>
                <SearchInput
                  value={query}
                  onChange={setQuery}
                  placeholder="Search all content"
                  aria-autocomplete="list"
                  aria-controls={listId}
                  aria-activedescendant={active < 0 ? undefined : `${listId}-${active}`}
                />
                <div
                  role="status"
                  className={results.length > 0 ? "sr-only" : `flex items-center justify-center gap-2 py-8 text-center text-sm ${error ? "text-danger-soft-foreground" : "text-muted"}`}
                >
                  {loading && <Spinner size="sm" aria-hidden="true" />}
                  {said}
                </div>
                {results.length > 0 && (
                <div id={listId} className="max-h-[420px] low:max-h-none space-y-1.5 overflow-y-auto pr-1" role="listbox" aria-label="Search results">
                  {results.map((r, i) => (
                    <div
                      key={`${r.type}:${r.id}`}
                      id={`${listId}-${i}`}
                      role="option"
                      aria-selected={i === active}
                      onClick={() => openResult(r)}
                      onMouseEnter={() => setActive(i)} // the pointer and the arrows move the same highlight
                      className={`flex cursor-pointer flex-col gap-0.5 rounded-lg border px-3 py-2 transition-colors ${
                        i === active ? "border-focus bg-accent-soft" : "border-border bg-surface"
                      }`}
                    >
                      <span className="flex w-full items-center gap-2">
                        <span className="line-clamp-2 min-w-0 flex-1 text-sm font-medium wrap-anywhere text-foreground">{r.title || "Untitled"}</span>
                        {r.live === false && (
                          <Chip color="warning" variant="soft" size="sm">
                            Draft
                          </Chip>
                        )}
                      </span>
                      <span className="block text-xs text-muted wrap-anywhere">
                        {r.type_label}
                        {r.site && ` · ${r.site}`}
                      </span>
                      {r.snippet && <span className="block text-xs text-muted line-clamp-2">{r.snippet}</span>}
                    </div>
                  ))}
                </div>
                )}
              </div>
            </Modal.Body>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </Modal>
  );
}

const MOD = /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent) ? "⌘" : "Ctrl";

// The sidebar's search button. onOpen runs just before the modal opens.
export function SearchButton({ narrow, onOpen }: { narrow: boolean; onOpen: () => void }) {
  const [open, setOpen] = useState(false);
  const show = () => {
    onOpen();
    setOpen(true);
  };
  const latest = useLatest(show);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key.toLowerCase() !== "k") return;
      e.preventDefault();
      latest.current();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  return (
    <>
      <Named name="Search" narrow={narrow}>
        <button
          type="button"
          aria-label={narrow ? "Search" : undefined}
          onClick={show}
          className={`mt-3 mb-1 flex h-9 w-full shrink-0 cursor-pointer items-center gap-2 rounded-xl border border-white/15 text-sm text-zinc-300 transition-colors hover:border-white/25 hover:bg-white/10 hover:text-white focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${narrow ? "justify-center" : "px-3"}`}
        >
          <SearchIcon className="size-4 shrink-0" />
          {!narrow && (
            <>
              <span>Search</span>
              <span className="ms-auto inline-flex gap-0.5">
                <kbd className="rounded-md border border-white/20 bg-white/10 px-1.5 font-sans text-xs">{MOD}</kbd>
                <kbd className="rounded-md border border-white/20 bg-white/10 px-1.5 font-sans text-xs">K</kbd>
              </span>
            </>
          )}
        </button>
      </Named>
      <SearchModal open={open} onOpenChange={setOpen} />
    </>
  );
}
