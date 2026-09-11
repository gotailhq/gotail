import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../api";
import { btn, muted, table, td, th, tr } from "../ui";
import { useToast } from "../toast";

type ListData = { type_name: string; headers: string[]; rows: { id: number; cells: string[] }[] };

export function SnippetsListPage() {
  const { table: snippetTable } = useParams();
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>(`/snippets/${snippetTable}`).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load snippets"));
  }, [snippetTable]);

  useEffect(() => {
    load();
  }, [load]);

  async function del(id: number) {
    if (!window.confirm("Delete this snippet?")) return;
    try {
      await api.del(`/snippets/${snippetTable}/${id}`);
      toast("ok", "Snippet deleted");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete snippet");
    }
  }

  return (
    <>
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-bold text-slate-800">{data?.type_name ?? "Snippets"}</h1>
        <Link to={`/snippets/${snippetTable}/new`} className={btn}>Add snippet</Link>
      </div>

      {error && <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <table className={table}>
          <thead>
            <tr className="border-b border-slate-200 bg-slate-50">
              {data.headers.map((h) => (
                <th key={h} className={th}>{h}</th>
              ))}
              <th className={th}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {data.rows.length === 0 && (
              <tr>
                <td colSpan={data.headers.length + 1} className={`${td} ${muted}`}>No snippets yet.</td>
              </tr>
            )}
            {data.rows.map((r) => (
              <tr key={r.id} className={tr}>
                {r.cells.map((cell, i) => (
                  <td key={i} className={`${td} ${i === 0 ? "font-medium text-slate-800" : muted}`}>{cell}</td>
                ))}
                <td className={td}>
                  <div className="flex gap-2">
                    <Link to={`/snippets/${snippetTable}/${r.id}`} className="text-sm text-blue-700 hover:underline">Edit</Link>
                    <button onClick={() => void del(r.id)} className="cursor-pointer text-sm text-red-600 hover:underline">Delete</button>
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
