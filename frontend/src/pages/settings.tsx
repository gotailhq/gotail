import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, ApiError } from "../api";
import { btn, card, muted } from "../ui";

type SettingsData = { locales: string; show_sites: boolean };

export function SettingsPage() {
  const [data, setData] = useState<SettingsData | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<SettingsData>("/settings").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load settings"));
  }, []);

  if (error) return <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>;
  if (!data) return <p className={muted}>Loading…</p>;

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">Settings</h1>

      <div className={card}>
        <h2 className="mb-3 text-base font-semibold text-slate-800">Site settings</h2>
        <dl className="space-y-2 text-sm">
          <div className="flex gap-2">
            <dt className="w-40 shrink-0 text-slate-500">Locales</dt>
            <dd className="text-slate-800">{data.locales || "—"}</dd>
          </div>
        </dl>
        {data.show_sites && (
          <div className="mt-4 flex gap-2">
            <Link to="/settings/sites" className={btn}>Manage sites</Link>
            <Link to="/settings/sites/new" className={`${btn} bg-white text-blue-700 border border-blue-600 hover:bg-blue-50`}>Add site</Link>
          </div>
        )}
      </div>
    </>
  );
}
