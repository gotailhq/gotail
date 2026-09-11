import { useCallback, useEffect, useState } from "react";
import { api, ApiError } from "../api";
import type { UserRow } from "../types";
import { inputClass } from "../fields";
import { badgeDraft, badgeLive, btn, card, muted, table, td, th, tr } from "../ui";
import { useToast } from "../toast";

type ListData = { users: UserRow[] };

export function UsersListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>("/users").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load users"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  async function create(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      await api.post("/users", { email, password, first_name: firstName, last_name: lastName });
      toast("ok", "User created");
      setEmail("");
      setPassword("");
      setFirstName("");
      setLastName("");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to create user");
    } finally {
      setBusy(false);
    }
  }

  async function toggle(id: number, field: "active" | "superuser") {
    try {
      await api.post(`/users/${id}/toggle-${field}`, undefined);
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to update user");
    }
  }

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">Users</h1>

      <div className={card}>
        <h2 className="mb-3 text-base font-semibold text-slate-800">Add user</h2>
        <form onSubmit={create} className="grid gap-3 sm:grid-cols-2">
          <label className="block text-sm font-medium text-slate-700">
            Email
            <input type="email" required value={email} onChange={(e) => setEmail(e.target.value)} className={inputClass} />
          </label>
          <label className="block text-sm font-medium text-slate-700">
            Password
            <input type="password" required value={password} onChange={(e) => setPassword(e.target.value)} className={inputClass} />
          </label>
          <label className="block text-sm font-medium text-slate-700">
            First name
            <input type="text" value={firstName} onChange={(e) => setFirstName(e.target.value)} className={inputClass} />
          </label>
          <label className="block text-sm font-medium text-slate-700">
            Last name
            <input type="text" value={lastName} onChange={(e) => setLastName(e.target.value)} className={inputClass} />
          </label>
          <div className="sm:col-span-2">
            <button disabled={busy} className={`${btn} ${busy ? "cursor-wait opacity-60" : ""}`}>
              {busy ? "Creating…" : "Create user"}
            </button>
          </div>
        </form>
      </div>

      {error && <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
      {!data && !error && <p className={muted}>Loading…</p>}

      {data && (
        <table className={table}>
          <thead>
            <tr className="border-b border-slate-200 bg-slate-50">
              <th className={th}>Email</th>
              <th className={th}>Name</th>
              <th className={th}>Status</th>
              <th className={th}>Role</th>
            </tr>
          </thead>
          <tbody>
            {data.users.length === 0 && (
              <tr>
                <td colSpan={4} className={`${td} ${muted}`}>No users.</td>
              </tr>
            )}
            {data.users.map((u) => (
              <tr key={u.id} className={tr}>
                <td className={`${td} font-medium text-slate-800`}>{u.email}</td>
                <td className={`${td} ${muted}`}>{u.name || "—"}</td>
                <td className={td}>
                  <button onClick={() => void toggle(u.id, "active")} className="cursor-pointer">
                    {u.is_active ? <span className={badgeLive}>Active</span> : <span className={badgeDraft}>Inactive</span>}
                  </button>
                </td>
                <td className={td}>
                  <button onClick={() => void toggle(u.id, "superuser")} className="cursor-pointer">
                    {u.is_superuser ? <span className={badgeLive}>Superuser</span> : <span className={badgeDraft}>Editor</span>}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </>
  );
}
