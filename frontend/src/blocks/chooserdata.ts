// Chooser picker data (pages, media, documents, snippet types). A picker asks
// for a *path* — the same server-paginated list endpoints the library screens
// use (?q + ?page/?per_page) — and the path is the cache key, so two pickers
// asking the same thing share one request (see query.tsx). The item mappers
// live with the components that render them (blocks/choosers.tsx).

import type { PageRow } from "../types";
import { humanizeContentType } from "../format";
import { useApiQuery } from "../query";

// A page as a picker trigger card shows it: the page itself, asked for by id.
export type PageChoice = { id: number; title: string; url?: string; live: boolean };
// icon is three-state: null when no icon was registered (show the section's
// default glyph), "" when explicitly disabled, or a /static/ URL. direct
// marks types that get their own sidebar entry instead of being listed under
// Snippets.
export type SnippetType = { table: string; display_name: string; icon: string | null; direct: boolean };
export type SnippetRow = { id: number; label: string };

// One page of results from a list endpoint.
export type Paged<T> = { items: T[]; total: number };

// One row of a picker list: what the chooser modal renders. A picker maps its
// endpoint's answer onto this shape, so the modal knows nothing about pages,
// images or snippets.
export type ChooserItem = {
  id: number;
  title: string;
  subtitle?: string;
  thumbnail?: string;
  // A row a picker refuses to choose here (a type it does not accept, a draft
  // when it wants published pages) is greyed rather than hidden: it may still be
  // the way to the pages that can be chosen.
  selectable?: boolean;
  // Why it cannot be chosen, for the row's tooltip. Empty when it can.
  why?: string;
  // Whether there is a level below this row worth opening.
  hasChildren?: boolean;
  // The columns a picker that shows its rows as a table fills in: what the row
  // is (a page's type), the state it is in, and how much is below it.
  meta?: string;
  status?: string;
  subpages?: number;
};

// Page size shared by the chooser modals and the library list pages.
export const CHOOSER_PER_PAGE = 20;

// The content type of the hidden abstract root (Go: page.RootPageContentType).
// It anchors the tree and serves nothing, so no picker offers it.
export const ROOT_CONTENT_TYPE = "root.RootPage";

// The paging and search parameters of a list request, without a leading "?":
// the "?" is the caller's, because some endpoints carry a parameter of their
// own already ("/pages?flat=true") and some do not ("/media"). Building it in
// here is a mistake waiting to happen — a second "?" makes the server read the
// whole tail as the value of the first parameter, so "flat=true?q=&page=1"
// leaves `flat` unset and the endpoint answers with its other shape.
//
// extra carries a chooser's declared restriction (types=, formats=,
// live_only=), which the server applies to the whole listing rather than to one
// page of it: filtering in the browser would narrow a page and leave the count
// the modal pages through wrong.
export function listParams(q: string, page: number, extra?: Record<string, string>): string {
  const p = new URLSearchParams({ q, page: String(page), per_page: String(CHOOSER_PER_PAGE), ...extra });
  return p.toString();
}

// The query parameters for a chooser that accepts only certain targets. An empty
// list is left out entirely: no parameter is how the server reads "anything",
// which is what an unconstrained chooser sends. exclude leaves whole subtrees
// out — the pages being moved, and everything below them.
export function restrictionParams(opts?: {
  types?: string[];
  formats?: string[];
  liveOnly?: boolean;
  exclude?: number[];
}): Record<string, string> {
  const out: Record<string, string> = {};
  if (opts?.types?.length) out.types = opts.types.join(",");
  if (opts?.formats?.length) out.formats = opts.formats.join(",");
  if (opts?.liveOnly) out.live_only = "true";
  if (opts?.exclude?.length) out.exclude = opts.exclude.join(",");
  return out;
}

// ---------------------------------------------------------------------------
// Paths
// ---------------------------------------------------------------------------

// One page of the flat page tree, as the page picker asks for it.
export function pagesPath(
  q: string,
  page: number,
  opts?: { types?: string[]; liveOnly?: boolean; exclude?: number[] }
): string {
  return `/pages?flat=true&${listParams(q, page, restrictionParams(opts))}`;
}

// One level of the page tree, as the page picker browses it: the children of
// parent, at the top of the tree when parent is 0 — which is asked for with no
// parent at all, because the listing reads a parent_id of 0 as "none given".
// Nothing is filtered here: a picker's own restriction is applied to the rows it
// greys out, not to the tree it walks, because a page it cannot choose may be the
// way to one it can.
export function pagesBrowsePath(parent: number, opts?: { exclude?: number[] }): string {
  const extra = restrictionParams(opts);
  const query = new URLSearchParams(extra).toString();
  const path = parent ? `/pages?parent_id=${parent}` : "/pages";
  return query ? `${path}${parent ? "&" : "?"}${query}` : path;
}

// A single page, for resolving a picker's trigger card.
export function pageItemPath(id: number): string {
  return `/pages?flat=true&id=${id}`;
}

export function mediaPath(q: string, page: number, formats?: string[]): string {
  return `/media?${listParams(q, page, restrictionParams({ formats }))}`;
}

export function mediaItemPath(id: number): string {
  return `/media?id=${id}`;
}

export function documentsPath(q: string, page: number, formats?: string[]): string {
  return `/documents?${listParams(q, page, restrictionParams({ formats }))}`;
}

export function documentItemPath(id: number): string {
  return `/documents?id=${id}`;
}

// Rows of one fixed snippet type, as the snippet pickers ask for them.
export function snippetRowsPath(table: string, q: string, page: number): string {
  return `/snippets/${table}?${listParams(q, page)}`;
}

export function snippetItemPath(table: string, id: number): string {
  return `/snippets/${table}?id=${id}`;
}

// The registered snippet types: one small list the sidebar, the dashboard, the
// snippet screens and every snippet picker read, so it is a cached query rather
// than a request per screen.
export const SNIPPET_TYPES_PATH = "/snippet-types";

export function useSnippetTypes(): SnippetType[] {
  const { data } = useApiQuery<{ types: SnippetType[] }>(SNIPPET_TYPES_PATH, { staleTime: 5 * 60_000 });
  return data?.types ?? [];
}

// ---------------------------------------------------------------------------
// What a list endpoint's answer means
// ---------------------------------------------------------------------------

// The flat listing of a page picker, as the rows the modal renders: the
// abstract root is not a page anyone can open, and the page being edited is left
// out, so the total is corrected with them — otherwise the modal pages towards
// rows it never shows.
export function pageChoices(d: { rows: PageRow[]; total: number }, excludeId = 0): Paged<ChooserItem> {
  const rows = d.rows.filter((r) => r.type !== ROOT_CONTENT_TYPE && (!excludeId || r.id !== excludeId));
  return { items: rows.map((r) => pageItem(r, "")), total: d.total - (d.rows.length - rows.length) };
}

// One level of the page tree, as the browse mode renders it: the page being
// edited and the pages this picker cannot accept are greyed, not hidden, so the
// tree keeps its shape and a greyed page can still be opened to reach the pages
// inside it.
export function pageBrowseChoices(
  d: { rows: PageRow[] },
  opts?: { types?: string[]; liveOnly?: boolean; excludeId?: number }
): ChooserItem[] {
  return (d.rows ?? [])
    .filter((r) => r.type !== ROOT_CONTENT_TYPE)
    .map((row) => pageItem(row, unchoosableBecause(row, opts)));
}

// pageItem is one page as a picker row, in the shape the pages list shows it:
// title, type, URL, publish state and how much is below it.
function pageItem(row: PageRow, why: string): ChooserItem {
  return {
    id: row.id,
    title: row.title || `#${row.id}`,
    subtitle: row.url || "/",
    meta: humanizeContentType(row.type),
    status: row.live ? (row.has_unpublished_changes ? "published + draft" : "published") : "draft",
    subpages: row.numchild ?? 0,
    selectable: why === "",
    why,
    hasChildren: (row.numchild ?? 0) > 0,
  };
}

// unchoosableBecause says why this picker will not choose the page, or "" when it
// will.
function unchoosableBecause(row: PageRow, opts?: { types?: string[]; liveOnly?: boolean; excludeId?: number }): string {
  if (opts?.excludeId && row.id === opts.excludeId) {
    return "This is the page you are editing.";
  }
  if (opts?.types?.length && !opts.types.includes(row.type)) {
    return `Only ${typesLabel(opts.types)} can be chosen here.`;
  }
  if (opts?.liveOnly && !row.live) {
    return "Only published pages can be chosen here.";
  }
  return "";
}

// typesLabel names content types for a reader: "article.HomePage, blog.PostPage"
// reads as "Home or Post pages".
function typesLabel(types: string[]): string {
  const names = types.map((t) => humanizeContentType(t).replace(/ page$/i, "")).filter(Boolean);
  if (names.length === 0) return "some pages";
  return names.join(" or ") + " pages";
}

// Snippet rows are listed as their display cells, joined; the first cell is
// usually the title, so the join reads as the row's title.
export function snippetChoices(d: { rows: { id: number; cells: string[] }[]; total: number }): Paged<ChooserItem> {
  return { items: d.rows.map(snippetLabel), total: d.total };
}

// One snippet row from an item lookup (?id=), for a picker's trigger card.
export function snippetChoice(d: { rows: { id: number; cells: string[] }[] }): SnippetRow | null {
  const row = d.rows[0];
  return row ? snippetLabel(row) : null;
}

function snippetLabel(row: { id: number; cells: string[] }): SnippetRow & ChooserItem {
  return { id: row.id, label: row.cells.join(" ") || `#${row.id}`, title: row.cells.join(" ") || `#${row.id}` };
}
