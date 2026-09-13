// Read-only index of every page (id → title, public URL, live state), used
// wherever a screen needs to show where a page lives or link to it live.
//
// The data comes from `GET /pages?flat=true`, fetched fresh on mount so a
// just-renamed slug is not shown stale (the session-wide cache in
// blocks/chooserdata.ts is for pickers, where that hardly matters).

import { useEffect, useState } from "react";
import { fetchPageIndex, type PageChoice } from "./blocks/chooserdata";

export type PageIndex = {
  data: PageChoice[] | null;
  error: string | null;
};

export function usePageIndex(): PageIndex {
  const [data, setData] = useState<PageChoice[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    fetchPageIndex()
      .then((rows) => {
        if (alive) setData(rows);
      })
      .catch((e: Error) => {
        if (alive) setError(e.message);
      });
    return () => {
      alive = false;
    };
  }, []);

  return { data, error };
}
