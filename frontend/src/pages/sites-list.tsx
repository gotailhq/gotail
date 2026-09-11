import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../api";
import type { SiteRow } from "../types";
import { badgeLive, btn, muted, table, td, th, tr } from "../ui";
import { useToast } from "../toast";

type ListData = { sites: SiteRow[] };

export function SitesListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>("/sites").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load sites"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  async function del(id: number) {
    if (!window.confirm("Delete this site?")) return;
    try {
      await api.del(`/sites/${id}`);
      toast("ok", "Site deleted");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete site");
    }
  }

  return (
    <>
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-bold text-slate-800">Sites</h1>
        <Link to="/settings/sites/new" className={btn}>Add site</Link>
      </div>

      {error && <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <table className={table}>
          <thead>
            <tr className="border-b border-slate-200 bg-slate-50">
              <th className={th}>Hostname</th>
              <th className={th}>Site name</th>
              <th className={th}>Port</th>
              <th className={th}>Default</th>
              <th className={th}>Root page</th>
              <th className={th}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.sites.length === 0 && (
              <tr>
                <td colSpan={6} className={`${td} ${muted}`}>No sites yet.</td>
              </tr>
            )}
            {data.sites.map((s) => (
              <tr key={s.id} className={tr}>
                <td className={`${td} font-medium text-slate-800`}>{s.hostname}</td>
                <td className={`${td} ${muted}`}>{s.site_name || "—"}</td>
                <td className={`${td} ${muted}`}>{s.port}</td>
                <td className={td}>{s.is_default_site ? <span className={badgeLive}>Default</span> : <span className={muted}>—</span>}</td>
                <td className={`${td} ${muted}`}>{s.root_page_title || "—"}</td>
                <td className={td}>
                  <div className="flex gap-2">
                    <Link to={`/settings/sites/${s.id}`} className="text-sm text-blue-700 hover:underline">Edit</Link>
                    <button onClick={() => void del(s.id)} className="cursor-pointer text-sm text-red-600 hover:underline">Delete</button>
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
