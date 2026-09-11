import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, ApiError } from "../api";
import { card, muted, RevisionStatus, table, td, th, tr } from "../ui";

type Dash = {
  live_pages: number;
  images: number;
  users: number;
  snippets: { name: string; count: number }[];
  revisions: { page_id: number; title: string; path?: string; created_by: string; status: string; created_at: string }[];
};

// Relative time for the revision feed ("2 minutes ago", "yesterday", …).
function timeAgo(iso: string): string {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return iso;
  const min = Math.floor((Date.now() - then) / 60000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} minute${min === 1 ? "" : "s"} ago`;
  const hrs = Math.floor(min / 60);
  if (hrs < 24) return `${hrs} hour${hrs === 1 ? "" : "s"} ago`;
  const days = Math.floor(hrs / 24);
  if (days === 1) return "yesterday";
  if (days < 7) return `${days} days ago`;
  return new Date(then).toLocaleDateString();
}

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
                <th className={th}>Page</th>
                <th className={th}>Author</th>
                <th className={th}>Status</th>
                <th className={th}>When</th>
              </tr>
            </thead>
            <tbody>
              {data.revisions.map((r, i) => (
                <tr key={i} className={tr}>
                  <td className={td}>
                    <Link to={`/pages/${r.page_id}`} className="font-medium text-blue-700 hover:underline">
                      {r.title}
                    </Link>
                  </td>
                  <td className={`${td} ${muted}`}>{r.created_by || "—"}</td>
                  <td className={td}>
                    <RevisionStatus status={r.status} />
                  </td>
                  <td className={`${td} ${muted}`}>{timeAgo(r.created_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </>
  );
}
