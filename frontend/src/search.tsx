// Global search: a dialog over /search, opened from the sidebar or with Ctrl/Cmd+K.

import { useEffect, useId, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode, type RefObject } from "react";
import { Modal, Select, Spinner } from "@heroui/react";
import { useLocation, useNavigate } from "react-router-dom";
import { ApiError } from "./api";
import { useAuth, type User } from "./auth";
import { Named } from "./buttons";
import { count } from "./format";
import { SelectList } from "./form-layout";
import { useLate, useLatest, useMedia } from "./hooks";
import { CloseIcon, SearchIcon } from "./icons";
import { isShortcut } from "./keyboard";
import { useApiQuery } from "./query";
import { FACE, LINE, ResultLine, ResultPicture, wordsOf, type SearchResult } from "./search-results";

// The section with the best result is the first one. count is MOST+1 if there are more than that.
type Section = { name: string; count: number; whole?: boolean; results: SearchResult[] };
type Answer = { q: string; sections: Section[] };

const SEARCH_DEBOUNCE_MS = 250;
const MOST = 50; // of a whole section (Go: searchMost)
const ALL = "all";
const AGAIN = "again";

// What somebody was at when the search was closed: one opens a result, comes back, and goes on with the one below it.
type Last = { words: string; whole: string[]; at: string };

type Props = {
  opened?: SearchResult[]; // what was opened last, or undefined until the server has answered
  last: RefObject<Last | undefined>;
  chosen: string; // site
  onChoose: (site: string) => void;
  onClose: () => void;
};

function Search({ opened, last, chosen, onChoose, onClose }: Props) {
  const nav = useNavigate();
  const { sites } = useAuth();
  const site = sites.some(({ id }) => String(id) === chosen) ? chosen : ALL;
  const isNarrow = useMedia("(width < 40rem)");
  const [before] = useState(last.current);
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [whole, setWhole] = useState<string[]>([]); // the sections that show all of their results
  const [at, setAt] = useState("");
  const listId = useId();
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const show = (id: string) => document.getElementById(`${listId}-${id}`)?.scrollIntoView({ block: "nearest" });

  const wanted = query.trim();
  useEffect(() => {
    const t = setTimeout(() => setQ(wanted), wanted ? SEARCH_DEBOUNCE_MS : 0);
    return () => clearTimeout(t);
  }, [wanted]);

  const path = `/search?q=${encodeURIComponent(q)}${site === ALL ? "" : `&site=${site}`}${whole.map((name) => `&all=${name}`).join("")}`;
  const { data, error } = useApiQuery<Answer>(path, { enabled: !!q });
  // The last answer stays until the next one is there, so that nothing jumps while somebody types.
  const [kept, setKept] = useState<Answer>();
  useEffect(() => setKept((now) => (wanted ? (data ?? now) : undefined)), [wanted, data]);
  const answer = wanted ? (data ?? kept) : undefined;
  const isLoading = wanted !== q || (!!q && !data && !error);
  const isLate = useLate(isLoading, 600);

  useEffect(() => {
    if (data?.sections.length) last.current = { words: q, whole, at };
  }, [data, at]);
  useEffect(() => {
    if (at) show(at);
    else if (list.current) list.current.scrollTop = 0;
  }, [data]);

  const type = (text: string) => {
    setQuery(text);
    setWhole([]);
    setAt("");
  };
  const goOn = ({ words, whole, at }: Last) => {
    setQuery(words);
    setQ(words);
    setWhole(whole);
    setAt(at);
    input.current?.focus();
  };
  const toggle = (name: string) => {
    setWhole(whole.includes(name) ? whole.filter((other) => other !== name) : [...whole, name]);
    setAt(allOf(name));
  };
  const open = (r: SearchResult) => {
    nav(r.url);
    onClose();
  };

  const sections = (answer?.sections ?? []).map((section) => {
    const results = section.whole ? section.results : section.results.slice(0, isNarrow && section.name === "images" ? 3 : 4); // a row of images
    const hidden = section.count - results.length;
    const more = section.whole ? "Show fewer" : section.count > MOST ? `Show the first ${MOST}` : hidden > 0 ? `Show all ${section.count}` : "";
    return { ...section, results, more };
  });
  const lines = new Map<string, () => void>(); // from top to bottom, with what each of them does
  if (!answer) {
    if (before) lines.set(AGAIN, () => goOn(before));
    for (const r of opened ?? []) lines.set(r.url, () => open(r));
  }
  for (const { name, more, results } of sections) {
    if (more) lines.set(allOf(name), () => toggle(name));
    for (const r of results) lines.set(r.url, () => open(r));
  }
  const ids = [...lines.keys()];
  const active = error ? undefined : lines.has(at) ? at : ids.find((id) => !id.startsWith(allOf("")));
  const option = (id: string) => ({
    id: `${listId}-${id}`,
    role: "option",
    "aria-selected": id === active,
    onClick: lines.get(id),
    onMouseMove: () => setAt(id), // and not when it appears below a mouse that lies still
  });

  // The keyboard stays in the box. A browser also lets Tab into a list that scrolls.
  const onKeyDown = (e: ReactKeyboardEvent) => {
    if (!active || e.nativeEvent.isComposing) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault(); // keep the caret still and the list from scrolling
      const next = ids[(ids.indexOf(active) + (e.key === "ArrowDown" ? 1 : -1) + ids.length) % ids.length];
      setAt(next);
      show(next);
    } else if (e.key === "Enter") {
      e.preventDefault(); // no form here, but Enter must not activate anything else
      if (!isLoading) lines.get(active)!(); // or it would open what was found for other words
    }
  };

  const said = error
    ? error instanceof ApiError ? error.message : "Search failed"
    : answer
      ? sections.map((s) => (s.count > MOST ? `More than ${MOST} ${s.name}` : count(s.count, s.name.slice(0, -1), s.name))).join(", ") || `No matches for “${answer.q}”.`
      : opened && !active
        ? "Find pages, images and more."
        : "";
  const words = wordsOf(answer?.q ?? "");
  const siteSelect = sites.length > 0 && (
    <Select
      aria-label="Site"
      className={isNarrow ? "w-full" : "w-44 shrink-0"}
      value={site}
      onChange={(next) => onChoose(String(next))}
      onOpenChange={(isOpen) => !isOpen && requestAnimationFrame(() => input.current?.focus())} // a frame later, because the list focuses its button first
    >
      <SelectList options={[{ value: ALL, label: "All sites" }, ...sites.map(({ id, name }) => ({ value: String(id), label: name }))]} />
    </Select>
  );

  return (
    <>
      <div className="flex shrink-0 items-center gap-3 border-b border-separator px-5 max-sm:px-4">
        <span className="grid size-5 shrink-0 place-items-center text-muted">{isLate ? <Spinner size="sm" aria-hidden="true" /> : <SearchIcon className="size-5" />}</span>
        <input
          ref={input}
          autoFocus
          role="searchbox"
          value={query}
          onChange={(e) => type(e.target.value)}
          onKeyDown={onKeyDown}
          placeholder="Search all content"
          aria-label="Search all content"
          aria-autocomplete="list"
          aria-controls={active && listId}
          aria-activedescendant={active && `${listId}-${active}`}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          enterKeyHint="go"
          className="h-15 min-w-0 flex-1 bg-transparent text-base text-foreground outline-none placeholder:text-muted"
        />
        {!isNarrow && siteSelect}
        <button type="button" onClick={onClose} className="grid min-h-6 min-w-6 shrink-0 cursor-pointer place-items-center rounded-md text-xs text-muted hover:text-foreground">
          <span className="sr-only">Close search</span>
          <span className="rounded-md border border-border bg-surface-secondary px-1.5 py-0.5 max-sm:hidden pointer-coarse:hidden">Esc</span>
          <CloseIcon className="size-5 sm:not-pointer-coarse:hidden" />
        </button>
      </div>
      {isNarrow && siteSelect && <div className="shrink-0 border-b border-separator px-4 py-2">{siteSelect}</div>}
      <div role="status" className={active ? "sr-only" : `px-5 py-14 text-center text-sm ${error ? "text-danger-soft-foreground" : "text-muted"}`}>
        {said}
      </div>
      {active && (
        <div
          ref={list}
          id={listId}
          role="listbox"
          aria-label={answer ? "Search results" : "Opened last"}
          onKeyDown={onKeyDown}
          onMouseDown={(e) => matchMedia("(pointer: coarse)").matches || e.preventDefault()} // the box keeps the keyboard, but not that of a phone
          className="min-h-0 flex-1 overflow-y-auto p-2 pb-3"
        >
          {!answer && before && (
            <Part label="Searched last">
              <div {...option(AGAIN)} className={LINE}>
                <span className={FACE}>
                  <SearchIcon className="size-4.5" />
                </span>
                <span className="truncate text-sm font-medium text-foreground">{before.words}</span>
              </div>
            </Part>
          )}
          {!answer && !!opened?.length && (
            <Part label="Opened last">
              {opened.map((r) => (
                <ResultLine key={r.url} result={r} words={[]} isNarrow={isNarrow} {...option(r.url)} />
              ))}
            </Part>
          )}
          {sections.map(({ name, count, whole, more, results }) => (
            <Part
              key={name}
              label={name[0].toUpperCase() + name.slice(1)}
              end={
                more ? (
                  <span {...option(allOf(name))} aria-label={`${more} ${name}`} className="-mr-2 flex min-h-6 scroll-mt-2 cursor-pointer items-center rounded-md px-2 text-accent-soft-foreground hover:underline aria-selected:bg-accent-soft">
                    {more}
                  </span>
                ) : (
                  <span className="tabular-nums">{count}</span>
                )
              }
            >
              {name === "images" ? (
                <div className="grid grid-cols-3 gap-2 px-3 pt-0.5 pb-1 sm:grid-cols-4">
                  {results.map((r) => (
                    <ResultPicture key={r.url} result={r} words={words} {...option(r.url)} />
                  ))}
                </div>
              ) : (
                results.map((r) => <ResultLine key={r.url} result={r} words={words} isNarrow={isNarrow} {...option(r.url)} />)
              )}
              {whole && count > MOST && <p className="px-3 py-2 text-xs text-muted">Only the first {MOST}. Add a word to see fewer.</p>}
            </Part>
          ))}
        </div>
      )}
      {active && (
        <div aria-hidden="true" className="flex shrink-0 items-center gap-4 border-t border-separator bg-surface-secondary/60 px-5 py-2.5 text-xs text-muted max-sm:hidden low:hidden pointer-coarse:hidden">
          <span className="flex items-center gap-1.5">
            <Key>↑</Key>
            <Key>↓</Key> to move
          </span>
          <span className="flex items-center gap-1.5">
            <Key>Enter</Key> to open
          </span>
        </div>
      )}
    </>
  );
}

const allOf = (name: string) => `all-${name}`;

const Key = ({ children }: { children: ReactNode }) => <kbd className="rounded border border-border bg-surface px-1 font-sans text-[11px] leading-4">{children}</kbd>;

function Part({ label, end, children }: { label: string; end?: ReactNode; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="not-first:mt-2 not-first:border-t not-first:border-separator not-first:pt-1">
      <div className="flex min-h-9 items-center justify-between gap-3 px-3 pt-1 text-xs font-medium text-muted">
        <span id={id}>{label}</span>
        {end}
      </div>
      {children}
    </div>
  );
}

// The screens that an account has opened last in this browser, the newest first.
const SCREEN = /^\/(pages|media|documents|snippets\/[^/]+)\/\d+$/;
const keyOf = (user: User | null) => `gotail.opened.${user?.id}`;
const openedBy = (user: User | null) => (localStorage.getItem(keyOf(user)) ?? "").split(" ").filter(Boolean);

const MOD = /mac|iphone|ipad/i.test(navigator.platform || navigator.userAgent) ? "⌘" : "Ctrl";

// The sidebar's search button. onOpen runs just before the modal opens.
export function SearchButton({ narrow, onOpen }: { narrow: boolean; onOpen: () => void }) {
  const { user } = useAuth();
  const { pathname } = useLocation();
  const [open, setOpen] = useState(false);
  const [site, setSite] = useState(ALL);
  const last = useRef<Last>(undefined);
  useEffect(() => {
    if (SCREEN.test(pathname)) localStorage.setItem(keyOf(user), [pathname, ...openedBy(user).filter((at) => at !== pathname)].slice(0, 8).join(" "));
  }, [pathname, user]);
  // Without the one that is open now, and with more than there is room for, because some may be gone.
  const screens = open ? openedBy(user).filter((at) => at !== pathname) : [];
  const { data, error } = useApiQuery<{ results: SearchResult[] }>(`/search/opened?${screens.map((at) => `at=${at}`).join("&")}`, { enabled: screens.length > 0, staleTime: 0 });
  const opened = screens.length > 0 && !error ? data?.results.slice(0, 5) : [];
  const show = () => {
    onOpen();
    setOpen(true);
  };
  const latest = useLatest(show);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!isShortcut(e, "k")) return;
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
      <Modal isOpen={open} onOpenChange={setOpen}>
        <Modal.Backdrop>
          <Modal.Container placement="top" className="sm:pt-[12vh] low:p-2">
            <Modal.Dialog className="max-w-2xl p-0! low:overflow-clip!">
              <Modal.Heading className="sr-only">Search</Modal.Heading>
              <Search opened={opened} last={last} chosen={site} onChoose={setSite} onClose={() => setOpen(false)} />
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      </Modal>
    </>
  );
}
