import { useCallback, useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { Crumb, FieldView } from "../types";
import { ActionButton, ConfirmAction, Crumbs, ErrorBanner, Loading, PageHeader } from "../ui";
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
    await api.del(`/pages/${id}`);
    toast("ok", "Page deleted");
    nav("/pages");
  }

  if (error && !data) return <ErrorBanner>{error}</ErrorBanner>;
  if (!data) return <Loading />;

  const { page, fields } = data;

  return (
    <div>
      <Crumbs crumbs={page.breadcrumbs} />

      <PageHeader title="Edit page">
        <span className="flex items-center gap-2">
          {page.live ? <Chip color="success" variant="soft">Live</Chip> : <Chip color="warning" variant="soft">Draft</Chip>}
          {page.has_unpublished_changes && <span className="text-xs text-muted">unpublished changes</span>}
        </span>
      </PageHeader>

      {error && <ErrorBanner>{error}</ErrorBanner>}

      <Card className="max-w-3xl">
        <form onSubmit={(e) => { e.preventDefault(); void save(); }}>
          <Card.Content className="space-y-4">
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
          </Card.Content>
        </form>
      </Card>

      <div className="sticky bottom-0 mt-5 flex flex-wrap items-center gap-2 border-t border-[var(--border)] bg-white/95 px-1 py-3 backdrop-blur">
        <Button type="button" isPending={busy} onPress={save}>
          Save draft
        </Button>
        {/* A live page can both publish new draft changes and go offline; an
            unpublished page only has Publish. Publishing with no pending
            changes is a no-op, so it stays disabled in that case. */}
        <Button
          type="button"
          variant="outline"
          isDisabled={busy || (page.live && !page.has_unpublished_changes)}
          onPress={publish}
        >
          Publish
        </Button>
        {page.live && (
          <Button type="button" variant="outline" isDisabled={busy} onPress={unpublish}>
            Unpublish
          </Button>
        )}
        <div className="flex-1" />
        <ActionButton to={`/pages/${id}/revisions`} variant="tertiary">
          Revisions
        </ActionButton>
        <ConfirmAction
          title="Delete page"
          body={`Delete "${page.path}" and everything under it? This cannot be undone.`}
          label="Delete page"
          action={del}
        />
      </div>
    </div>
  );
}
