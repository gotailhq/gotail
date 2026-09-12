import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { api, ApiError } from "../api";
import { inputClass } from "../fields";
import { btn } from "../ui";

// First-admin setup screen. The server prints a one-time link of the form
// /admin/setup?token=... on first start; this page reads the token from the
// URL and posts it to /admin/api/setup, which disappears once any superuser
// exists.
export function SetupPage() {
  const [params] = useSearchParams();
  const token = params.get("token") ?? "";
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post("/setup", { token, email, password, first_name: firstName, last_name: lastName });
      nav("/login", { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Setup failed");
      setBusy(false);
    }
  }

  if (!token) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-100 px-4">
        <div className="w-full max-w-sm rounded-xl border border-slate-200 bg-white p-6 shadow-sm">
          <h1 className="mb-1 text-xl font-bold tracking-tight text-slate-800">goTails</h1>
          <p className="text-sm text-slate-500">
            No setup link found. On first start the server prints a one-time setup URL to its
            terminal output — open that link to create the first admin account.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-slate-100 px-4">
      <form onSubmit={submit} className="w-full max-w-sm rounded-xl border border-slate-200 bg-white p-6 shadow-sm">
        <h1 className="mb-1 text-xl font-bold tracking-tight text-slate-800">goTails</h1>
        <p className="mb-4 text-sm text-slate-500">No admin account exists yet. Create the first one:</p>
        {error && (
          <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>
        )}
        <label className="block text-sm font-medium text-slate-700">Email</label>
        <input type="email" required value={email} onChange={(e) => setEmail(e.target.value)} className={inputClass} />
        <label className="mt-3 block text-sm font-medium text-slate-700">Password</label>
        <input type="password" required value={password} onChange={(e) => setPassword(e.target.value)} className={inputClass} />
        <label className="mt-3 block text-sm font-medium text-slate-700">First name</label>
        <input value={firstName} onChange={(e) => setFirstName(e.target.value)} className={inputClass} />
        <label className="mt-3 block text-sm font-medium text-slate-700">Last name</label>
        <input value={lastName} onChange={(e) => setLastName(e.target.value)} className={inputClass} />
        <button disabled={busy} className={`${btn} mt-4 w-full ${busy ? "cursor-wait opacity-60" : ""}`}>
          {busy ? "Creating admin…" : "Create admin"}
        </button>
      </form>
    </div>
  );
}
