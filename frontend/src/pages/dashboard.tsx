import { useEffect, useState } from "react";
import { api, ApiError } from "../api";
import { badgeDraft, badgeLive, card, muted, table, td, th, tr } from "../ui";

type Dash = {
  live_pages: number;
  images: number;
  users: number;
  snippets: { name: string; count: number }[];
  revisions: { content_type: string; object_id: number; comment: string; is_published: boolean }[];
};

export function DashboardPage() {
  const [data, setData] = useState<Dash | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<Dash>("/dashboard").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load dashboard"));
  }, []);

  if (error) return <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>;
  if (!data) return <p className={muted}>Loading…</p>;

  const stats = [
    { label: "Live pages", value: data.live_pages },
    { label: "Images", value: data.images },
    { label: "Users", value: data.users },
  ];

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">Dashboard</h1>
      <div className="mb-5 grid gap-3 sm:grid-cols-3">
        {stats.map((s) => (
          <div key={s.label} className="rounded-xl border border-slate-200 bg-white p-4 shadow-sm">
            <div className="text-2xl font-bold text-slate-800">{s.value}</div>
            <div className="mt-1 text-sm text-slate-500">{s.label}</div>
          </div>
        ))}
      </div>

      <div className={card}>
        <h2 className="mb-3 text-base font-semibold text-slate-800">Snippets</h2>
        {data.snippets.length === 0 ? (
          <p className={muted}>No snippet types registered.</p>
        ) : (
          <table className={table}>
            <thead>
              <tr className="border-b border-slate-200 bg-slate-50">
                <th className={th}>Type</th>
                <th className={th}>Count</th>
              </tr>
            </thead>
            <tbody>
              {data.snippets.map((s) => (
                <tr key={s.name} className={tr}>
                  <td className={td}>{s.name}</td>
                  <td className={`${td} ${muted}`}>{s.count}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <div className={card}>
        <h2 className="mb-3 text-base font-semibold text-slate-800">Recent revisions</h2>
        {data.revisions.length === 0 ? (
          <p className={muted}>No revisions yet.</p>
        ) : (
          <table className={table}>
            <thead>
              <tr className="border-b border-slate-200 bg-slate-50">
                <th className={th}>Content type</th>
                <th className={th}>Object</th>
                <th className={th}>Comment</th>
                <th className={th}>Status</th>
              </tr>
            </thead>
            <tbody>
              {data.revisions.map((r, i) => (
                <tr key={i} className={tr}>
                  <td className={td}>{r.content_type}</td>
                  <td className={`${td} ${muted}`}>#{r.object_id}</td>
                  <td className={td}>{r.comment || "—"}</td>
                  <td className={td}>{r.is_published ? <span className={badgeLive}>Published</span> : <span className={badgeDraft}>Draft</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}
