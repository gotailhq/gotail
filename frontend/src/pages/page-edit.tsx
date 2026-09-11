import { useCallback, useEffect, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { Crumb, FieldView } from "../types";
import { badgeDraft, badgeLive, btn, btnDanger, btnSecondary, card, muted } from "../ui";
import { useToast } from "../toast";

type EditData = {
  page: { id: number; path: string; live: boolean; has_unpublished_changes?: boolean; breadcrumbs: Crumb[] };
  fields: FieldView[];
};

export function PageEditPage() {
  const { id } = useParams();
  const [data, setData] = useState<EditData | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();

  const load = useCallback(() => {
    api.get<EditData>(`/pages/${id}`).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load page"));
  }, [id]);

  useEffect(() => {
    load();
  }, [load]);

  async function save() {
    if (!data) return;
    setBusy(true);
    try {
      await api.put(`/pages/${id}`, formPayload(data.fields, form));
      toast("ok", "Draft saved");
      load(); // refresh live/has_unpublished_changes so the action bar stays accurate
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save draft");
    } finally {
      setBusy(false);
    }
  }

  async function publish() {
    if (!data) return;
    setBusy(true);
    try {
      await api.post(`/pages/${id}/publish`, undefined);
      toast("ok", "Page published");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to publish");
    } finally {
      setBusy(false);
    }
  }

  async function unpublish() {
    if (!data) return;
    setBusy(true);
    try {
      await api.post(`/pages/${id}/unpublish`, undefined);
      toast("ok", "Page unpublished");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to unpublish");
    } finally {
      setBusy(false);
    }
  }

  async function del() {
    if (!data) return;
    if (!window.confirm(`Delete "${data.page.path}" and everything under it?`)) return;
    setBusy(true);
    try {
      await api.del(`/pages/${id}`);
      toast("ok", "Page deleted");
      nav("/pages");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to delete page");
      setBusy(false);
    }
  }

  if (error && !data) {
    return <div className="rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>;
  }
  if (!data) return <p className={muted}>Loading…</p>;

  const { page, fields } = data;

  return (
    <>
      <nav className="mb-3 flex flex-wrap items-center gap-1 text-sm text-slate-500">
        {page.breadcrumbs.map((c, i) => (
          <span key={i} className="flex items-center gap-1">
            {i > 0 && <span>/</span>}
            {c.url ? (
              <Link to={c.url} className="hover:text-blue-600">{c.label}</Link>
            ) : (
              <span className="font-medium text-slate-800">{c.label}</span>
            )}
          </span>
        ))}
      </nav>

      <div className="mb-4 flex items-center gap-3">
        <h1 className="text-xl font-bold text-slate-800">Edit page</h1>
        {page.live ? <span className={badgeLive}>Live</span> : <span className={badgeDraft}>Draft</span>}
        {page.has_unpublished_changes && (
          <span className={`${muted} text-xs`}>unpublished changes</span>
        )}
      </div>

      {error && <div className="mb-3 rounded-lg border border-red-200 bg-red-50 px-3 py-2 text-sm text-red-700">{error}</div>}

      <div className={card}>
        <form onSubmit={(e) => { e.preventDefault(); void save(); }} className="space-y-4">
          {fields.map((f) => (
            <Field key={f.name} field={f} form={form} />
          ))}
        </form>
      </div>

      <div className="sticky bottom-0 mt-5 flex gap-2 border-t border-slate-200 bg-white/95 px-1 py-3 backdrop-blur">
        <button onClick={save} disabled={busy} className={`${btn} ${busy ? "cursor-wait opacity-60" : ""}`}>
          Save draft
        </button>
        {/* A live page can both publish new draft changes and go offline; an
            unpublished page only has Publish. Publishing with no pending
            changes is a no-op, so it stays disabled in that case. */}
        <button
          onClick={publish}
          disabled={busy || (page.live && !page.has_unpublished_changes)}
          className={`${btnSecondary} ${busy || (page.live && !page.has_unpublished_changes) ? "cursor-wait opacity-60" : ""}`}
        >
          Publish
        </button>
        {page.live && (
          <button onClick={unpublish} disabled={busy} className={`${btnSecondary} ${busy ? "cursor-wait opacity-60" : ""}`}>
            Unpublish
          </button>
        )}
        <div className="flex-1" />
        <Link to={`/pages/${id}/revisions`} className={btnSecondary}>
          Revisions
        </Link>
        <button onClick={del} disabled={busy} className={`${btnDanger} ${busy ? "cursor-wait opacity-60" : ""}`}>
          Delete page
        </button>
      </div>
    </>
  );
}
