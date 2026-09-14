// Chooser picker data (pages, media, snippet types). Fetched lazily and cached
// once per app session; shared by all chooser editors.

import { useEffect, useState } from "react";
import type { MediaDocument, MediaImage, PageRow } from "../types";
import { api } from "../api";

export type PageChoice = { id: number; title: string; url?: string; live: boolean };
// icon is three-state: null when no icon was registered (show the section's
// default glyph), "" when explicitly disabled, or a /static/ URL. direct
// marks types that get their own sidebar entry instead of being listed under
// Snippets.
export type SnippetType = { table: string; display_name: string; icon: string | null; direct: boolean };
export type SnippetRow = { id: number; label: string };

let pagesPromise: Promise<PageChoice[]> | null = null;
export function fetchPages(): Promise<PageChoice[]> {
  if (!pagesPromise) {
    pagesPromise = api.get<{ rows: PageRow[] }>("/pages?flat=true").then((d) => d.rows);
  }
  return pagesPromise;
}

// Fresh page index (no session cache): used where a stale URL would be wrong,
// e.g. the "view live" link on the page being edited and the parent picker on
// the create form.
export function fetchPageIndex(): Promise<PageChoice[]> {
  return api.get<{ rows: PageRow[] }>("/pages?flat=true").then((d) => d.rows);
}

let mediaPromise: Promise<MediaImage[]> | null = null;
export function fetchMedia(): Promise<MediaImage[]> {
  if (!mediaPromise) {
    mediaPromise = api.get<{ images: MediaImage[] }>("/media").then((d) => d.images);
  }
  return mediaPromise;
}

let documentsPromise: Promise<MediaDocument[]> | null = null;
export function fetchDocuments(): Promise<MediaDocument[]> {
  if (!documentsPromise) {
    documentsPromise = api.get<{ documents: MediaDocument[] }>("/documents").then((d) => d.documents);
  }
  return documentsPromise;
}

let snippetTypesPromise: Promise<SnippetType[]> | null = null;
export function fetchSnippetTypes(): Promise<SnippetType[]> {
  if (!snippetTypesPromise) {
    snippetTypesPromise = api.get<{ types: SnippetType[] }>("/snippet-types").then((d) => d.types);
  }
  return snippetTypesPromise;
}

// Rows of one fixed snippet type (for typed snippet ref fields). Cached per
// table for the session.
const snippetRowsCache = new Map<string, Promise<SnippetRow[]>>();
export function fetchSnippetRows(table: string): Promise<SnippetRow[]> {
  let p = snippetRowsCache.get(table);
  if (!p) {
    p = api
      .get<{ rows: { id: number; cells: string[] }[] }>(`/snippets/${table}`)
      .then((d) => d.rows.map((r) => ({ id: r.id, label: r.cells.join(" ") || `#${r.id}` })));
    snippetRowsCache.set(table, p);
  }
  return p;
}

// Small hook for lazy fetch with per-mount cleanup.
export function useAsync<T>(fetcher: () => Promise<T>): { data: T | null; error: string | null } {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    let alive = true;
    fetcher()
      .then((d) => {
        if (alive) setData(d);
      })
      .catch((e: Error) => {
        if (alive) setError(e.message);
      });
    return () => {
      alive = false;
    };
  }, [fetcher]);
  return { data, error };
}
