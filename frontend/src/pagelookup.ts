// Read-only index of every page (id → title, public URL, live state), used
// wherever a screen needs to show where a page lives or link to it live.
//
// The data comes from `GET /pages?flat=true`, which is a cached query like
// every other read (see query.tsx). A short staleTime is what keeps a
// just-renamed slug from being shown stale, while two screens on one page (the
// editor and its URL preview) share the single answer.

import { useApiQuery } from "./query";
import { pageIndexPath, type PageChoice } from "./blocks/chooserdata";
import type { PageRow } from "./types";

export type PageIndex = {
  data: PageChoice[] | null;
  error: string | null;
};

export function usePageIndex(): PageIndex {
  const { data, error } = useApiQuery<{ rows: PageRow[] }>(pageIndexPath(), { staleTime: 10_000 });
  if (error) return { data: null, error: error.message };
  if (!data) return { data: null, error: null };
  // Every page, including the hidden abstract root: a caller matches by id, and
  // dropping a row would only make an absence mean two different things.
  return { data: data.rows, error: null };
}
