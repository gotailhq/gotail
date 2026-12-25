// The API paths the choosers read, and what their answers mean.

import { PERM, useCan } from "../auth";
import type { PageRow, TypeEntry } from "../types";
import { humanizeContentType } from "../format";
import { useApiQuery } from "../query";
import type { Thumb } from "../ui";

export type PageChoice = { id: number; title: string; url?: string; live: boolean };
export type SnippetRow = { id: number; label: string };

export type Paged<T> = { items: T[]; total: number };

// One row of the chooser modal, whatever the record is.
export type ChooserItem = {
  id: number;
  title: string;
  subtitle?: string;
  thumbnail?: Thumb;
  // False greys the row instead of hiding it, because it may lead to rows that can be
  // chosen.
  selectable?: boolean;
  // Why it cannot be chosen.
  why?: string;
  hasChildren?: boolean;
  // Only for the table: the type, the state and the number of pages below.
  meta?: string;
  live?: boolean;
  changed?: boolean;
  subpages?: number;
};

export const CHOOSER_PER_PAGE = 20;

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
  childType?: string;
}): Record<string, string> {
  const out: Record<string, string> = {};
  if (opts?.types?.length) out.types = opts.types.join(",");
  if (opts?.formats?.length) out.formats = opts.formats.join(",");
  if (opts?.liveOnly) out.live_only = "true";
  if (opts?.exclude?.length) out.exclude = opts.exclude.join(",");
  if (opts?.childType) out.child_type = opts.childType;
  return out;
}

// pagesPath searches all pages, whatever their level in the tree.
export function pagesPath(
  q: string,
  page: number,
  opts?: { types?: string[]; liveOnly?: boolean; exclude?: number[]; childType?: string }
): string {
  return `/pages?flat=true&${listParams(q, page, restrictionParams(opts))}`;
}

// pagesBrowsePath lists the children of parent, or the top level for 0, which the API
// refuses as a parent_id.
export function pagesBrowsePath(parent: number, page: number, opts?: { exclude?: number[]; childType?: string }): string {
  return `/pages?${listParams("", page, { ...(parent && { parent_id: String(parent) }), ...restrictionParams(opts) })}`;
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

export function useSnippetTypes(): TypeEntry[] {
  const { data } = useApiQuery<{ types: TypeEntry[] }>("/snippet-types", { enabled: useCan()(PERM.snippetView), staleTime: 5 * 60_000 });
  return data?.types ?? [];
}

export function useSettingTypes(): TypeEntry[] {
  const { data } = useApiQuery<{ types: TypeEntry[] }>("/settings-types", { staleTime: 5 * 60_000 });
  return data?.types ?? [];
}

// parentOf is what goes below the chosen page: "page", or a type.
export type PageLimits = { types?: string[]; liveOnly?: boolean; excludeId?: number; parentOf?: string };

// pageChoices turns pages into rows. One that cannot be chosen stays, because the pages
// below it may be.
export function pageChoices(d: { rows: PageRow[]; total: number }, limits: PageLimits = {}): Paged<ChooserItem> {
  return { items: d.rows.map((row) => pageItem(row, unchoosableBecause(row, limits))), total: d.total };
}

function pageItem(row: PageRow, why: string): ChooserItem {
  return {
    id: row.id,
    title: row.title || `#${row.id}`,
    subtitle: row.location || row.url || "Not on any site",
    meta: row.type_label,
    live: row.live,
    changed: row.has_unpublished_changes,
    subpages: row.numchild ?? 0,
    selectable: why === "",
    why,
    hasChildren: (row.numchild ?? 0) > 0,
  };
}

// unchoosableBecause says why a page cannot be chosen, or "".
function unchoosableBecause(row: PageRow, { types, liveOnly, excludeId, parentOf }: PageLimits): string {
  if (excludeId && row.id === excludeId) return "This is the page you are editing.";
  if (types?.length && !types.includes(row.type)) return `Only ${typesLabel(types)} can be chosen here.`;
  if (liveOnly && !row.live) return "Only published pages can be chosen here.";
  if (parentOf && !row.takes_pages) return `No ${parentOf} goes below this one.`;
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
