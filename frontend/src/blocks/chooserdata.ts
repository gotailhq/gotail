// Chooser picker data (pages, media, documents, snippet types). A picker asks
// for a *path* — the same server-paginated list endpoints the library screens
// use (?q + ?page/?per_page) — and the path is the cache key, so two pickers
// asking the same thing share one request (see query.tsx). The item mappers
// live with the components that render them (blocks/choosers.tsx).

import type { PageRow } from "../types";
import { useApiQuery } from "../query";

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
export type ChooserItem = { id: number; title: string; subtitle?: string; thumbnail?: string };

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
// which is what an unconstrained chooser sends.
export function restrictionParams(opts?: { types?: string[]; formats?: string[]; liveOnly?: boolean }): Record<string, string> {
  const out: Record<string, string> = {};
  if (opts?.types?.length) out.types = opts.types.join(",");
  if (opts?.formats?.length) out.formats = opts.formats.join(",");
  if (opts?.liveOnly) out.live_only = "true";
  return out;
}

// ---------------------------------------------------------------------------
// Paths
// ---------------------------------------------------------------------------

// One page of the flat page tree, as the page picker asks for it.
export function pagesPath(q: string, page: number, opts?: { types?: string[]; liveOnly?: boolean }): string {
  return `/pages?flat=true&${listParams(q, page, restrictionParams(opts))}`;
}

// A single page, for resolving a picker's trigger card.
export function pageItemPath(id: number): string {
  return `/pages?flat=true&id=${id}`;
}

// The whole page tree in one answer: the parent picker and the URL preview on
// the page screens read it, and it is short enough for one request.
export function pageIndexPath(): string {
  return "/pages?flat=true";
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
export function pageChoices(d: { rows: PageRow[]; total: number }, excludeId = 0): Paged<PageChoice> {
  const rows = d.rows.filter((r) => r.type !== ROOT_CONTENT_TYPE && (!excludeId || r.id !== excludeId));
  return { items: rows, total: d.total - (d.rows.length - rows.length) };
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
