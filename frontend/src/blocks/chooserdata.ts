// Chooser picker data (pages, media, snippet types). Fetched lazily and cached
// once per app session; shared by all chooser editors.

import { useEffect, useState } from "react";
import type { MediaImage, PageRow } from "../types";
import { api } from "../api";

export type PageChoice = { id: number; title: string; url?: string; live: boolean };
export type SnippetType = { table: string; display_name: string };
export type SnippetRow = { id: number; label: string };

let pagesPromise: Promise<PageChoice[]> | null = null;
export function fetchPages(): Promise<PageChoice[]> {
  if (!pagesPromise) {
    pagesPromise = api.get<{ rows: PageRow[] }>("/pages?flat=true").then((d) => d.rows);
  }
  return pagesPromise;
}

let mediaPromise: Promise<MediaImage[]> | null = null;
export function fetchMedia(): Promise<MediaImage[]> {
  if (!mediaPromise) {
    mediaPromise = api.get<{ images: MediaImage[] }>("/media").then((d) => d.images);
  }
  return mediaPromise;
}

let snippetTypesPromise: Promise<SnippetType[]> | null = null;
export function fetchSnippetTypes(): Promise<SnippetType[]> {
  if (!snippetTypesPromise) {
    snippetTypesPromise = api.get<{ types: SnippetType[] }>("/snippet-types").then((d) => d.types);
  }
  return snippetTypesPromise;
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
