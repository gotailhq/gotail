import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { btn, btnGhost, card } from "../ui";
import { useToast } from "../toast";

export function PageNewPage() {
  const [fields, setFields] = useState<FieldView[] | null>(null);
  const [error, setError] = useState("");
  const form = useFormState(fields ?? []);
  const nav = useNavigate();
  const toast = useToast();

  useEffect(() => {
    api.get<{ fields: FieldView[] }>("/pages/new").then((d) => setFields(d.fields)).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load form"));
  }, []);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!fields) return;
    setError("");
    try {
      const d = await api.post<{ id: number }>("/pages", formPayload(fields, form));
      toast("ok", "Page created");
      nav(`/pages/${d.id}`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to create page");
    }
  }

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">Add page</h1>
      <div className={card}>
        {error && <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
        <form onSubmit={submit} className="space-y-4">
          {(fields ?? []).map((f) => (
            <Field key={f.name} field={f} form={form} />
          ))}
          {!fields && !error && <p className="text-sm text-slate-500">Loading…</p>}
          {fields && (
            <div className="flex gap-2 pt-1">
              <button className={btn}>Create page</button>
              <Link to="/pages" className={btnGhost}>Cancel</Link>
            </div>
          )}
        </form>
      </div>
    </>
  );
}
