import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { api, ApiError } from "../api";
import type { DiffResult, RevisionListData } from "../types";
import { btn, btnGhost, card, muted, RevisionStatus, table, td, th, tr } from "../ui";

const statusBadge: Record<string, string> = {
  added: "rounded-full bg-green-100 px-2.5 py-0.5 text-xs font-semibold text-green-700",
  removed: "rounded-full bg-red-100 px-2.5 py-0.5 text-xs font-semibold text-red-700",
  changed: "rounded-full bg-amber-100 px-2.5 py-0.5 text-xs font-semibold text-amber-700",
  blocks_reordered: "rounded-full bg-blue-100 px-2.5 py-0.5 text-xs font-semibold text-blue-700",
};

function fmtValue(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v;
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

function short(s: string, n = 140): string {
  return s.length > n ? s.slice(0, n) + "…" : s;
}

export function PageRevisionsPage() {
  const { id } = useParams();
  const [data, setData] = useState<RevisionListData | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffMode, setDiffMode] = useState("");
  const [fromSel, setFromSel] = useState("");
  const [toSel, setToSel] = useState("");

  const load = useCallback(() => {
    setError("");
    setNotice("");
    setDiff(null);
    api
      .get<RevisionListData>(`/pages/${id}/revisions`)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load revisions"));
  }, [id]);

  useEffect(() => {
    load();
  }, [load]);

  const compare = (revId: number) => {
    setBusy(true);
    api
      .get<DiffResult>(`/pages/${id}/revisions/${revId}/compare`)
      .then((d) => {
        setDiff(d);
        setDiffMode(`Revision ${revId} vs current content`);
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Compare failed"))
      .finally(() => setBusy(false));
  };

  const diffPair = () => {
    const from = Number(fromSel);
    const to = Number(toSel);
    if (!from || !to) return;
    setBusy(true);
    api
      .get<DiffResult>(`/pages/${id}/revisions/diff?from=${from}&to=${to}`)
      .then((d) => {
        setDiff(d);
        setDiffMode(`Revision ${from} → revision ${to}`);
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Diff failed"))
      .finally(() => setBusy(false));
  };

  const restore = (revId: number) => {
    if (!window.confirm(`Restore revision ${revId}? The page will be updated to this version and published.`)) return;
    setBusy(true);
    api
      .post<{ message: string }>(`/pages/${id}/revisions/${revId}/restore`)
      .then(() => {
        setNotice("Revision restored and published.");
        load();
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Restore failed"))
      .finally(() => setBusy(false));
  };

  const revLabel = (r: { id: number; created_at: string }) =>
    `#${r.id} · ${r.created_at.replace("T", " ").slice(0, 19)}`;

  return (
    <>
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-bold text-slate-800">Revisions</h1>
        <Link to={`/pages/${id}`} className={btnGhost}>Back to page</Link>
      </div>

      {error && <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {notice && <div className="mb-4 rounded-lg border border-green-200 bg-green-50 px-3 py-2 text-sm text-green-700">{notice}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <>
          <div className={card}>
            <div className="flex flex-wrap items-end gap-3">
              <label className="flex flex-col gap-1 text-sm font-medium text-slate-600">
                From revision
                <select
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm"
                  value={fromSel}
                  onChange={(e) => setFromSel(e.target.value)}
                >
                  <option value="">—</option>
                  {data.revisions.map((r) => (
                    <option key={r.id} value={r.id}>{revLabel(r)}</option>
                  ))}
                </select>
              </label>
              <label className="flex flex-col gap-1 text-sm font-medium text-slate-600">
                To revision
                <select
                  className="rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm"
                  value={toSel}
                  onChange={(e) => setToSel(e.target.value)}
                >
                  <option value="">—</option>
                  {data.revisions.map((r) => (
                    <option key={r.id} value={r.id}>{revLabel(r)}</option>
                  ))}
                </select>
              </label>
              <button className={btn} onClick={diffPair} disabled={busy || !fromSel || !toSel}>
                Compare pair
              </button>
            </div>
          </div>

          <table className={table}>
            <thead>
              <tr className="border-b border-slate-200 bg-slate-50">
                <th className={th}>Revision</th>
                <th className={th}>Date</th>
                <th className={th}>Author</th>
                <th className={th}>Status</th>
                <th className={th}>Actions</th>
              </tr>
            </thead>
            <tbody>
              {data.revisions.length === 0 && (
                <tr>
                  <td colSpan={5} className={`${td} ${muted}`}>No revisions recorded for this page yet.</td>
                </tr>
              )}
              {data.revisions.map((r) => (
                <tr key={r.id} className={tr}>
                  <td className={`${td} font-medium`}>
                    #{r.id}
                    {r.id === data.latest_revision_id && (
                      <span className="ml-2 text-xs text-slate-400">latest</span>
                    )}
                  </td>
                  <td className={`${td} ${muted}`}>{r.created_at.replace("T", " ").slice(0, 19)}</td>
                  <td className={`${td} ${muted}`}>{r.created_by || "—"}</td>
                  <td className={td}>
                    <RevisionStatus status={r.status} />
                  </td>
                  <td className={td}>
                    <div className="flex gap-3">
                      <button className="cursor-pointer text-sm text-blue-700 hover:underline" onClick={() => compare(r.id)} disabled={busy}>
                        Compare
                      </button>
                      <button className="cursor-pointer text-sm text-red-600 hover:underline" onClick={() => restore(r.id)} disabled={busy}>
                        Restore
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>

          {diff && (
            <div className={card}>
              <h2 className="mb-3 text-base font-semibold text-slate-800">{diffMode}</h2>
              {diff.fields.length === 0 ? (
                <p className={muted}>No differences.</p>
              ) : (
                <table className={table}>
                  <thead>
                    <tr className="border-b border-slate-200 bg-slate-50">
                      <th className={th}>Field</th>
                      <th className={th}>Change</th>
                      <th className={th}>Old</th>
                      <th className={th}>New</th>
                    </tr>
                  </thead>
                  <tbody>
                    {diff.fields.map((f, i) => (
                      <tr key={i} className={tr}>
                        <td className={`${td} font-medium`}>{f.field}</td>
                        <td className={td}>
                          <span className={statusBadge[f.status] ?? statusBadge.changed}>{f.status.replace("_", " ")}</span>
                        </td>
                        <td className={`${td} ${muted}`}>
                          {short(fmtValue(f.old)) || <em>—</em>}
                        </td>
                        <td className={`${td} ${muted}`}>
                          {short(fmtValue(f.new)) || <em>—</em>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </div>
          )}
        </>
      )}
    </>
  );
}
