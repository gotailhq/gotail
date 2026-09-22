import { useCallback, useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { DocumentDetailData } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, FormActionBar, IconAction, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { ExternalLinkIcon, FileIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

// One document, the same arrangement as the image screen: the file facts, then
// the editable fields the API describes — the ones every document has, followed
// by whatever the project's own document model adds (Config.DocumentModel).
export function DocumentDetailPage() {
  const { id } = useParams();
  const [data, setData] = useState<DocumentDetailData | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const load = useCallback(() => {
    api
      .get<DocumentDetailData>(`/documents/${id}`)
      .then((d) => {
        setData(d);
        setError("");
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load the document"));
  }, [id]);

  useEffect(() => {
    setData(null);
    setError("");
    load();
  }, [load]);

  const title = data?.document.title || "Document";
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
      await api.put(`/documents/${id}`, formPayload(data.fields, form));
      toast("ok", "Document saved");
      form.reset();
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the document");
    } finally {
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  async function del() {
    if (!data) return;
    await api.del(`/documents/${id}`);
    toast("ok", `“${data.document.title}” deleted`);
    guard.allow();
    nav("/documents");
  }

  if (error && !data) {
    return (
      <div>
        <ErrorBanner>{error}</ErrorBanner>
        <ActionButton to="/documents" variant="outline">
          Back to documents
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { document: doc, fields } = data;

  return (
    <div>
      <PageHeader
        title={title}
        description={`${doc.size_kb} · ${doc.mime}`}
        crumbs={[{ label: "Documents", url: "/documents" }, { label: title }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

      <Card className="mb-6">
        <Card.Content className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <span className="grid size-10 shrink-0 place-items-center rounded-lg border border-border bg-surface-secondary text-muted">
              <FileIcon className="size-5" />
            </span>
            <MutedText className="break-all">{doc.file_url}</MutedText>
          </div>
          <IconAction label="Download the original in a new tab" icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
        </Card.Content>
      </Card>

      <Card className="max-w-3xl">
        <Card.Header>
          <SectionTitle>Details</SectionTitle>
        </Card.Header>
        <form
          id="document-detail-form"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <Card.Content className="space-y-5">
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
            <MutedText>The stored file is never modified: only the record's own fields change here.</MutedText>
          </Card.Content>
        </form>
      </Card>

      <FormActionBar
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
