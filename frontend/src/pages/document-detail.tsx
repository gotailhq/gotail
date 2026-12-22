import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import type { DocumentDetailData } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, FailureBanner, FormActionBar, IconAction, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions, ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { ExternalLinkIcon, FileIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";

// The editable fields include those that the project's Config.DocumentModel adds.
export function DocumentDetailPage() {
  const { id } = useParams();
  const [busy, setBusy] = useState(false);

  const { data, error: loadError } = useApiQuery<DocumentDetailData>(`/documents/${id}`);
  const failure = useFailure(loadError, "Failed to load the document");

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const title = data?.document.title || "Document";
  useDocumentTitle(title);

  async function save() {
    if (!data || busy) return;
    if (!form.hasEdits()) {
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => api.put(`/documents/${id}`, body));
      toast("ok", "Document saved");
      await invalidateApi("/documents");
    } catch (err) {
      failure.show(err, "Failed to save the document");
    } finally {
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  async function del() {
    if (!data) return;
    await api.del(`/documents/${id}`);
    toast("ok", `“${data.document.title}” deleted`);
    await invalidateApi("/documents");
    guard.allow();
    nav("/documents");
  }

  if (loadError && !data) {
    return (
      <div>
        <ErrorBanner>{failure.message}</ErrorBanner>
        <ActionButton to="/documents" variant="outline">
          Back to documents
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { document: doc, fields } = data;

  const scope: FormScope = { resource: "documents", targets: [{ id: id || "new", label: form.values["title"] || "Document", type: doc.mime }], data: form.data, save };

  return (
    <div>
      <PageHeader
        title={title}
        description={`${doc.size_kb} · ${doc.mime}`}
        crumbs={[{ label: "Documents", url: "/documents" }, { label: title }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      <FailureBanner failure={failure} />

      <div className="mb-6 flex max-w-3xl items-center gap-3 rounded-xl border border-border bg-surface px-4 py-3">
        <span className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-surface-secondary text-muted">
          <FileIcon className="size-4" />
        </span>
        <div className="min-w-0 flex-1" title={doc.file_url}>
          <p className="text-sm font-medium">Stored file</p>
          <MutedText className="truncate">{doc.file_url}</MutedText>
        </div>
        <IconAction label="Download the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
      </div>

      <Card className="max-w-3xl">
        <Card.Header>
          <SectionTitle>Details</SectionTitle>
        </Card.Header>
        <ScopedForm id="document-detail-form" scope={scope}>
          <Card.Content className="space-y-5">
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
            <MutedText>Editing these fields never touches the stored file.</MutedText>
          </Card.Content>
        </ScopedForm>
      </Card>

      <FormActionBar
        secondary={<FormActions {...scope} />}
        hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
        destructive={
          <ConfirmAction
            title="Delete document"
            body={
              <>
                <strong>{doc.title}</strong> will be removed from the library. Pages and blocks that reference it will lose the
                link.
              </>
            }
            label="Delete"
            confirmLabel="Delete document"
            icon={<TrashIcon className="size-4" />}
            action={del}
          />
        }
      >
        <Button type="submit" form="document-detail-form" isPending={busy}>
          Save
        </Button>
        <ActionButton to="/documents" variant="outline">
          Cancel
        </ActionButton>
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
