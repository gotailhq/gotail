import { useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { btn, btnGhost, card } from "../ui";
import { useToast } from "../toast";

type Form = { type_name: string; fields: FieldView[] };

export function SnippetFormPage({ mode }: { mode: "new" | "edit" }) {
  const { table: snippetTable, id } = useParams();
  const [data, setData] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();

  useEffect(() => {
    const path = mode === "new" ? `/snippets/${snippetTable}/new` : `/snippets/${snippetTable}/${id}`;
    api.get<Form>(path).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load form"));
  }, [mode, snippetTable, id]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!data) return;
    setError("");
    try {
      if (mode === "new") {
        await api.post(`/snippets/${snippetTable}`, formPayload(data.fields, form));
      } else {
        await api.put(`/snippets/${snippetTable}/${id}`, formPayload(data.fields, form));
      }
      toast("ok", "Snippet saved");
      nav(`/snippets/${snippetTable}`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save snippet");
    }
  }

  return (
    <>
      <h1 className="mb-4 text-xl font-bold text-slate-800">
        {mode === "new" ? `Add ${data?.type_name ?? "snippet"}` : `Edit ${data?.type_name ?? "snippet"}`}
      </h1>
      <div className={card}>
        {error && <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}
        <form onSubmit={submit} className="space-y-4">
          {(data?.fields ?? []).map((f) => (
            <Field key={f.name} field={f} form={form} />
          ))}
          {!data && !error && <p className="text-sm text-slate-500">Loading…</p>}
          {data && (
            <div className="flex gap-2 pt-1">
              <button className={btn}>Save snippet</button>
              <Link to={`/snippets/${snippetTable}`} className={btnGhost}>Cancel</Link>
            </div>
          )}
        </form>
      </div>
    </>
  );
}
