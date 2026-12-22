import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { MediaDetailData } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, FormActionBar, IconAction, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions } from "../extension-actions";
import { ExternalLinkIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

// The editable fields include those that the project's Config.ImageModel adds.
export function MediaDetailPage() {
  const { id } = useParams();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [dismissed, setDismissed] = useState("");

  const { data, error: loadError } = useApiQuery<MediaDetailData>(`/media/${id}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the image") : error;
  const message = failed === dismissed ? "" : failed;

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const title = data?.image.title || "Image";
  useDocumentTitle(title);

  async function save() {
    if (!data || busy) return;
    if (!form.dirty) {
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await api.put(`/media/${id}`, formPayload(data.fields, form));
      toast("ok", "Image saved");
      form.reset();
      await invalidateApi("/media");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the image");
    } finally {
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  async function del() {
    if (!data) return;
    await api.del(`/media/${id}`);
    toast("ok", `“${data.image.title}” deleted`);
    await invalidateApi("/media");
    guard.allow();
    nav("/media");
  }

  if (loadError && !data) {
    return (
      <div>
        <ErrorBanner>{failed}</ErrorBanner>
        <ActionButton to="/media" variant="outline">
          Back to images
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { image, fields } = data;

  return (
    <div>
      <PageHeader
        title={title}
        description={`${image.width}×${image.height} · ${image.size_kb} · ${image.mime}`}
        crumbs={[{ label: "Images", url: "/media" }, { label: title }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      <div className="grid gap-6 lg:grid-cols-[20rem_1fr]">
        <Card>
          <Card.Header>
            <SectionTitle>Preview</SectionTitle>
          </Card.Header>
          <Card.Content className="space-y-3">
            <img
              src={image.file_url}
              alt={image.alt_text ?? ""}
              className="w-full rounded-lg border border-border bg-surface-secondary object-contain"
            />
            <div className="flex items-center justify-between gap-2" title={image.file_url}>
              <div className="min-w-0">
                <p className="text-sm font-medium">Stored file</p>
                <MutedText className="truncate">{image.file_url}</MutedText>
              </div>
              <IconAction label="Open the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={image.file_url} />
            </div>
          </Card.Content>
        </Card>

        <Card>
          <Card.Header>
            <SectionTitle>Details</SectionTitle>
          </Card.Header>
          <form
            id="media-detail-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content className="space-y-5">
              {fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>Thumbnails and crops are generated from this file; editing these fields never touches it.</MutedText>
            </Card.Content>
          </form>
        </Card>
      </div>

      <FormActionBar
        secondary={<FormActions resource="media" targets={[{ id: id || "new", label: form.values["title"] || "Image" }]} data={form.values} save={save} />}
        hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
        destructive={
          <ConfirmAction
            title="Delete image"
            body={
              <>
                <strong>{image.title}</strong> will be removed from the library, along with its thumbnails. Pages and blocks that
                reference it will lose the image.
              </>
            }
            label="Delete"
            confirmLabel="Delete image"
            icon={<TrashIcon className="size-4" />}
            action={del}
          />
        }
      >
        <Button type="submit" form="media-detail-form" isPending={busy}>
          Save
        </Button>
        <ActionButton to="/media" variant="outline">
          Cancel
        </ActionButton>
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
