import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { Crumb, FieldView } from "../types";
import { ActionButton, ConfirmAction, Crumbs, ErrorBanner, ExternalButton, ExternalLink, FormActionBar, PageHeader, UnsavedChangesDialog } from "../ui";
import { ExternalLinkIcon, HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { usePageIndex } from "../pagelookup";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

type EditData = {
  page: { id: number; path: string; live: boolean; has_unpublished_changes?: boolean; breadcrumbs: Crumb[] };
  fields: FieldView[];
};

export function PageEditPage() {
  const { id } = useParams();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");

  // The id is the cache key: opening another page is another query, and the one
  // for this page is still there when the editor comes back to it.
  const { data, error: loadError } = useApiQuery<EditData>(`/pages/${id}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the page") : error;
  const message = failed === dismissed ? "" : failed;

  // The page being edited is kept out of every page chooser inside its own
  // blocks: pointing a page at itself is a loop, and it is the one page an
  // editor is sure to find in the picker.
  const form = useFormState(data?.fields ?? [], { excludePageId: Number(id) || 0 });
  const index = usePageIndex();
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  // Ctrl/Cmd+S saves the draft without leaving the keyboard.
  useSaveShortcut(save);

  const title = data?.page.breadcrumbs.length ? data.page.breadcrumbs[data.page.breadcrumbs.length - 1].label : "Edit page";
  useDocumentTitle(title);

  const publicPath = index.data?.find((p) => String(p.id) === String(id))?.url;
  // The wording follows the page's own state, not the form's: a page that is
  // already live is being published over, so the action reads "Republish"
  // whether or not there are pending changes. Pending changes decide only
  // whether the button is enabled.
  const isLive = !!data?.page.live;

  async function save() {
    if (!data || busy) return;
    if (!form.dirty) {
      // The button stays enabled so the primary action never looks broken
      // (HeroUI fades a disabled solid button to near-illegible); say so
      // instead of silently doing nothing.
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    try {
      await api.put(`/pages/${id}`, formPayload(data.fields, form));
      toast("ok", "Draft saved");
      form.reset();
      // Refreshes live/has_unpublished_changes so the action bar stays accurate,
      // and the listings the page now appears in.
      await invalidateApi("/pages");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the draft");
    } finally {
      setBusy(false);
    }
  }

  async function publish() {
    if (!data) return;
    setBusy(true);
    try {
      // Publish acts on the stored draft, so unsaved edits are saved first —
      // otherwise "Publish" would silently ship the older revision.
      if (form.dirty) {
        await api.put(`/pages/${id}`, formPayload(data.fields, form));
      }
      await api.post(`/pages/${id}/publish`, undefined);
      toast("ok", isLive ? "Page republished" : "Page published");
      form.reset();
      await invalidateApi("/pages");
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
      // Deliberately no form.reset(): unsaved edits must survive taking the
      // page offline, since unpublishing does not touch the stored draft.
      await invalidateApi("/pages");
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
    guard.allow();
    // The tree and its listings no longer hold this page.
    await invalidateApi("/pages");
    nav("/pages");
  }

  if (loadError && !data) {
    return (
      <div>
        <ErrorBanner>{failed}</ErrorBanner>
        <ActionButton to="/pages" variant="outline">
          Back to pages
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { page, fields } = data;

  return (
    <div>
      <Crumbs crumbs={page.breadcrumbs} />

      <PageHeader
        title={title}
        description={
          publicPath !== undefined ? (
            <span className="inline-flex items-center gap-1.5">
              Public URL
              <ExternalLink href={publicPath || "/"} className="inline-flex items-center gap-1 font-mono text-accent hover:underline">
                {publicPath || "/"}
                <ExternalLinkIcon className="size-3.5" />
              </ExternalLink>
            </span>
          ) : undefined
        }
      >
        {page.live ? <Chip color="success" variant="soft">Live</Chip> : <Chip color="warning" variant="soft">Draft</Chip>}
        {page.has_unpublished_changes && <Chip color="warning" variant="soft">Unpublished changes</Chip>}
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      <Card className={form.dirty ? "max-w-3xl border-accent" : "max-w-3xl"}>
        <form
          id="page-form"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <Card.Content className="space-y-5">
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
          </Card.Content>
        </form>
      </Card>

      <FormActionBar
        hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves the draft." : "Ctrl/⌘+S saves the draft."}
        secondary={
          <>
            {publicPath !== undefined && (
              <ExternalButton href={publicPath || "/"} variant="ghost" icon={<ExternalLinkIcon className="size-4" />}>
                View live
              </ExternalButton>
            )}
            <ActionButton to={`/pages/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
              Revisions
            </ActionButton>
          </>
        }
        destructive={
          <ConfirmAction
            title="Delete this page?"
            body={
              <>
                <strong>{title}</strong> and everything under it will be removed from the site. This cannot be undone.
              </>
            }
            label="Delete"
            confirmLabel="Delete page"
            icon={<TrashIcon className="size-4" />}
            action={del}
          />
        }
      >
        <Button type="button" isPending={busy} onPress={save}>
          Save draft
        </Button>
        {/* A live page can both publish new draft changes and go offline; an
            unpublished page only has Publish. Publishing with nothing pending is
            a no-op, so it stays disabled in that case. Unsaved edits enable it:
            publish saves them first. */}
        <Button
          type="button"
          variant="outline"
          isDisabled={busy || (page.live && !page.has_unpublished_changes && !form.dirty)}
          onPress={publish}
        >
          {isLive ? "Republish" : "Publish"}
        </Button>
        {page.live && (
          <Button type="button" variant="outline" isDisabled={busy} onPress={unpublish}>
            Unpublish
          </Button>
        )}
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
