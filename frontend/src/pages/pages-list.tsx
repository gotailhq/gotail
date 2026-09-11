import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { api, ApiError } from "../api";
import type { Crumb, PageRow } from "../types";
import { badgeDraft, badgeLive, btn, muted, table, td, th, tr } from "../ui";

type ListData = { rows: PageRow[]; crumbs: Crumb[] };

export function PagesListPage() {
  const [params] = useSearchParams();
  const section = params.get("section");
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api
      .get<ListData>(`/pages${section ? `?parent_id=${section}` : ""}`)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load pages"));
  }, [section]);

  return (
    <>
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-bold text-slate-800">Pages</h1>
        <Link to="/pages/new" className={btn}>Add page</Link>
      </div>

      {data && data.crumbs.length > 1 && (
        <nav className="mb-3 flex flex-wrap items-center gap-1 text-sm text-slate-500">
          {data.crumbs.map((c, i) => (
            <span key={i} className="flex items-center gap-1">
              {i > 0 && <span>/</span>}
              {c.url ? (
                <Link to={c.url} className="hover:text-blue-600">{c.label}</Link>
              ) : (
                <span className="font-medium text-slate-800">{c.label}</span>
              )}
            </span>
          ))}
        </nav>
      )}

      {error && <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <table className={table}>
          <thead>
            <tr className="border-b border-slate-200 bg-slate-50">
              <th className={th}>Title</th>
              <th className={th}>Type</th>
              <th className={th}>URL</th>
              <th className={th}>Status</th>
              <th className={th}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.rows.length === 0 && (
              <tr>
                <td colSpan={5} className={`${td} ${muted}`}>No pages at this level.</td>
              </tr>
            )}
            {data.rows.map((r) => (
              <tr key={r.id} className={tr}>
                <td className={td}>
                  <Link to={`/pages/${r.id}`} className="font-medium text-blue-700 hover:underline">
                    {r.title}
                  </Link>
                </td>
                <td className={`${td} ${muted}`}>{r.type}</td>
                <td className={`${td} ${muted}`}>{r.url ?? ""}</td>
                <td className={td}>
                  {r.live ? (
                    <span className={badgeLive}>Live</span>
                  ) : (
                    <span className={badgeDraft}>Draft{r.has_unpublished_changes ? " · unpublished changes" : ""}</span>
                  )}
                </td>
                <td className={td}>
                  <div className="flex gap-2">
                    <Link to={`/pages/${r.id}`} className="text-sm text-blue-700 hover:underline">Edit</Link>
                    {r.numchild > 0 && (
                      <Link to={`/pages?section=${r.id}`} title="Open this section" className="text-sm text-slate-400 hover:text-blue-600">
                        ›
                      </Link>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}
