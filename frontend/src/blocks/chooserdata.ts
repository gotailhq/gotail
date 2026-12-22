// The API paths the choosers read, and what their answers mean.

import type { PageRow } from "../types";
import { humanizeContentType } from "../format";
import { useApiQuery } from "../query";

export type PageChoice = { id: number; title: string; url?: string; live: boolean };
// icon is a URL; null means the default glyph and "" none. A direct type has its own
// sidebar entry.
export type SnippetType = { table: string; display_name: string; icon: string | null; direct: boolean };
export type SnippetRow = { id: number; label: string };

export type Paged<T> = { items: T[]; total: number };

// One row of the chooser modal, whatever the record is.
export type ChooserItem = {
  id: number;
  title: string;
  subtitle?: string;
  thumbnail?: string;
  // False greys the row instead of hiding it, because it may lead to rows that can be
  // chosen.
  selectable?: boolean;
  // Why it cannot be chosen.
  why?: string;
  hasChildren?: boolean;
  // Only for the table: the type, the state and the number of pages below.
  meta?: string;
  status?: string;
  subpages?: number;
};

export const CHOOSER_PER_PAGE = 20;

// The content type of the hidden abstract root (Go: page.RootPageContentType).
export const ROOT_CONTENT_TYPE = "root.RootPage";

// listParams builds the search and paging parameters without a leading "?", because some
// paths already have one.
export function listParams(q: string, page: number, extra?: Record<string, string>): string {
  const p = new URLSearchParams({ q, page: String(page), per_page: String(CHOOSER_PER_PAGE), ...extra });
  return p.toString();
}

// restrictionParams narrows a list on the server. exclude leaves out these pages and
// everything below them.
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

// pagesPath searches all pages, whatever their level in the tree.
export function pagesPath(
  q: string,
  page: number,
  opts?: { types?: string[]; liveOnly?: boolean; exclude?: number[] }
): string {
  return `/pages?flat=true&${listParams(q, page, restrictionParams(opts))}`;
}

// pagesBrowsePath lists the children of parent, or the top level for 0, which the API
// refuses as a parent_id.
export function pagesBrowsePath(parent: number, opts?: { exclude?: number[] }): string {
  const extra = restrictionParams(opts);
  const query = new URLSearchParams(extra).toString();
  const path = parent ? `/pages?parent_id=${parent}` : "/pages";
  return query ? `${path}${parent ? "&" : "?"}${query}` : path;
}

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

export function snippetRowsPath(table: string, q: string, page: number): string {
  return `/snippets/${table}?${listParams(q, page)}`;
}

export function snippetItemPath(table: string, id: number): string {
  return `/snippets/${table}?id=${id}`;
}

export const SNIPPET_TYPES_PATH = "/snippet-types";

export function useSnippetTypes(): SnippetType[] {
  const { data } = useApiQuery<{ types: SnippetType[] }>(SNIPPET_TYPES_PATH, { staleTime: 5 * 60_000 });
  return data?.types ?? [];
}

// pageChoices turns search results into rows, without the page being edited.
export function pageChoices(d: { rows: PageRow[]; total: number }, excludeId = 0): Paged<ChooserItem> {
  const rows = d.rows.filter((r) => r.type !== ROOT_CONTENT_TYPE && (!excludeId || r.id !== excludeId));
  return { items: rows.map((r) => pageItem(r, "")), total: d.total - (d.rows.length - rows.length) };
}

// pageBrowseChoices turns one level of the tree into rows. A page that cannot be chosen
// stays, because the pages inside it may be.
export function pageBrowseChoices(
  d: { rows: PageRow[] },
  opts?: { types?: string[]; liveOnly?: boolean; excludeId?: number }
): ChooserItem[] {
  return (d.rows ?? [])
    .filter((r) => r.type !== ROOT_CONTENT_TYPE)
    .map((row) => pageItem(row, unchoosableBecause(row, opts)));
}

function pageItem(row: PageRow, why: string): ChooserItem {
  return {
    id: row.id,
    title: row.title || `#${row.id}`,
    subtitle: row.url || "Not on any site",
    meta: humanizeContentType(row.type),
    status: row.live ? (row.has_unpublished_changes ? "published + draft" : "published") : "draft",
    subpages: row.numchild ?? 0,
    selectable: why === "",
    why,
    hasChildren: (row.numchild ?? 0) > 0,
  };
}

// unchoosableBecause says why a page cannot be chosen, or "".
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

// typesLabel turns "article.HomePage" and "blog.PostPage" into "Home or Post pages".
function typesLabel(types: string[]): string {
  const names = types.map((t) => humanizeContentType(t).replace(/ page$/i, "")).filter(Boolean);
  if (names.length === 0) return "some pages";
  return names.join(" or ") + " pages";
}

export function snippetChoices(d: { rows: { id: number; cells: string[] }[]; total: number }): Paged<ChooserItem> {
  return { items: d.rows.map(snippetLabel), total: d.total };
}

export function snippetChoice(d: { rows: { id: number; cells: string[] }[] }): SnippetRow | null {
  const row = d.rows[0];
  return row ? snippetLabel(row) : null;
}

function snippetLabel(row: { id: number; cells: string[] }): SnippetRow & ChooserItem {
  return { id: row.id, label: row.cells.join(" ") || `#${row.id}`, title: row.cells.join(" ") || `#${row.id}` };
}
