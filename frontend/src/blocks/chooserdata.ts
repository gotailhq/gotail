// Chooser picker data (pages, media, documents, snippet types). List fetches
// are server-paginated with ?q search (?page/?per_page); single-item fetches
// (?id) resolve a pre-selected value for the picker trigger cards.

import type { MediaDocument, MediaImage, PageRow } from "../types";
import { api } from "../api";

export type PageChoice = { id: number; title: string; url?: string; live: boolean };
// icon is three-state: null when no icon was registered (show the section's
// default glyph), "" when explicitly disabled, or a /static/ URL. direct
// marks types that get their own sidebar entry instead of being listed under
// Snippets.
export type SnippetType = { table: string; display_name: string; icon: string | null; direct: boolean };
export type SnippetRow = { id: number; label: string };

// One page of results from a list endpoint.
export type Paged<T> = { items: T[]; total: number };

// Page size shared by the chooser modals and the library list pages.
export const CHOOSER_PER_PAGE = 20;

function listParams(q: string, page: number): string {
  const p = new URLSearchParams({ q, page: String(page), per_page: String(CHOOSER_PER_PAGE) });
  return `?${p.toString()}`;
}

export function fetchPagesPaged(q: string, page: number): Promise<Paged<PageChoice>> {
  return api.get<{ rows: PageRow[]; total: number }>(`/pages?flat=true${listParams(q, page)}`).then((d) => ({
    items: d.rows,
    total: d.total,
  }));
}

// Single page by id (trigger-card resolution).
export function fetchPageItem(id: number): Promise<PageChoice | null> {
  return api.get<{ rows: PageRow[] }>(`/pages?flat=true&id=${id}`).then((d) => d.rows[0] ?? null);
}

// Fresh page index (no pagination, no session cache): used where a stale URL
// would be wrong, e.g. the "view live" link on the page being edited and the
// parent picker on the create form.
export function fetchPageIndex(): Promise<PageChoice[]> {
  return api.get<{ rows: PageRow[] }>("/pages?flat=true").then((d) => d.rows);
}

export function fetchMediaPaged(q: string, page: number): Promise<Paged<MediaImage>> {
  return api.get<{ images: MediaImage[]; total: number }>(`/media${listParams(q, page)}`).then((d) => ({
    items: d.images,
    total: d.total,
  }));
}

export function fetchMediaItem(id: number): Promise<MediaImage | null> {
  return api.get<{ images: MediaImage[] }>(`/media?id=${id}`).then((d) => d.images[0] ?? null);
}

export function fetchDocumentsPaged(q: string, page: number): Promise<Paged<MediaDocument>> {
  return api.get<{ documents: MediaDocument[]; total: number }>(`/documents${listParams(q, page)}`).then((d) => ({
    items: d.documents,
    total: d.total,
  }));
}

export function fetchDocumentItem(id: number): Promise<MediaDocument | null> {
  return api.get<{ documents: MediaDocument[] }>(`/documents?id=${id}`).then((d) => d.documents[0] ?? null);
}

let snippetTypesPromise: Promise<SnippetType[]> | null = null;
export function fetchSnippetTypes(): Promise<SnippetType[]> {
  if (!snippetTypesPromise) {
    snippetTypesPromise = api.get<{ types: SnippetType[] }>("/snippet-types").then((d) => d.types);
  }
  return snippetTypesPromise;
}

// Rows of one fixed snippet type. Label is the joined display cells (the
// first cell is usually the title).
export function fetchSnippetRowsPaged(table: string, q: string, page: number): Promise<Paged<SnippetRow>> {
  return api
    .get<{ rows: { id: number; cells: string[] }[]; total: number }>(`/snippets/${table}${listParams(q, page)}`)
    .then((d) => ({
      items: d.rows.map((r) => ({ id: r.id, label: r.cells.join(" ") || `#${r.id}` })),
      total: d.total,
    }));
}

export function fetchSnippetItem(table: string, id: number): Promise<SnippetRow | null> {
  return api.get<{ rows: { id: number; cells: string[] }[] }>(`/snippets/${table}?id=${id}`).then((d) => {
    const r = d.rows[0];
    return r ? { id: r.id, label: r.cells.join(" ") || `#${r.id}` } : null;
  });
}
