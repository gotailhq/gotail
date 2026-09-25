import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { singularName } from "../format";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, FormActionBar, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

type Form = { type_name: string; fields: FieldView[] };

// Group consecutive fields by panel heading (FieldView.group); an empty
// group renders without a heading.
function sections(fields: FieldView[]): { title: string; fields: FieldView[] }[] {
  const out: { title: string; fields: FieldView[] }[] = [];
  for (const f of fields) {
    const last = out[out.length - 1];
    if (last && last.title === f.group) {
      last.fields.push(f);
    } else {
      out.push({ title: f.group ?? "", fields: [f] });
    }
  }
  return out;
}

export function SnippetFormPage({ mode }: { mode: "new" | "edit" }) {
  const { table: snippetTable, id } = useParams();
  // The form description is one cached answer per path (see query.tsx): the
  // "new" form and one record are different queries, so moving from one snippet
  // to another never shows the previous one's form.
  const { data, error: loadError } = useApiQuery<Form>(
    mode === "new" ? `/snippets/${snippetTable}/new` : `/snippets/${snippetTable}/${id}`
  );
  const [error, setError] = useState("");
  const [dismissed, setDismissed] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const listPath = `/snippets/${snippetTable}`;
  const name = data?.type_name ?? "snippet";
  const secs = data ? sections(data.fields) : [];
  const hasGroups = secs.some((s) => s.title !== "");
  useDocumentTitle(`${mode === "new" ? "New" : "Edit"} ${name}`);

  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;
  // A load error the editor dismissed stays dismissed until it changes; a write
  // error is cleared by the next attempt.
  const message = failed === dismissed ? "" : failed;

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      if (mode === "new") {
        await api.post(`/snippets/${snippetTable}`, formPayload(data.fields, form));
      } else {
        await api.put(`/snippets/${snippetTable}/${id}`, formPayload(data.fields, form));
      }
      toast("ok", `${name} saved`);
      form.reset();
      guard.allow();
      // Every listing and count of this type is now out of date.
      await invalidateApi("/snippets");
      nav(listPath);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save");
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  // Delete only makes sense for a stored snippet: there is nothing to remove
  // while the "new" form is open.
  async function del() {
    if (mode !== "edit" || !id) return;
    await api.del(`/snippets/${snippetTable}/${id}`);
    toast("ok", `${name} deleted`);
    guard.allow();
    await invalidateApi("/snippets");
    nav(listPath);
  }

  return (
    <div>
      <PageHeader
        title={mode === "new" ? `Add ${singularName(name) || name}` : `Edit ${singularName(name) || name}`}
        crumbs={[{ label: data?.type_name ?? "Snippets", url: listPath }, { label: mode === "new" ? "New" : "Edit" }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}
      
      {data && (
        <Card className="max-w-3xl">
          {!hasGroups && (
            <Card.Header>
              <SectionTitle>Details</SectionTitle>
            </Card.Header>
          )}
          <form
            id="snippet-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content className="space-y-5">
              {secs.map((s, i) => (
                <div key={i} className="space-y-5">
                  {s.title !== "" && <SectionTitle>{s.title}</SectionTitle>}
                  {s.fields.map((f) => (
                    <Field key={f.name} field={f} form={form} />
                  ))}
                </div>
              ))}
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar
          hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
          secondary={
            // History exists once the snippet does; the same action sits in the
            // same place on a page.
            mode === "edit" ? (
              <ActionButton
                to={`/snippets/${snippetTable}/${id}/revisions`}
                variant="tertiary"
                icon={<HistoryIcon className="size-4" />}
              >
                Revisions
              </ActionButton>
            ) : undefined
          }
          destructive={
            mode === "edit" ? (
              <ConfirmAction
                title={`Delete this ${singularName(name) || name}?`}
                body={
                  <>
                    <strong>{name}</strong> will be removed, along with anything that references it. This cannot be undone.
                  </>
                }
                label="Delete"
                confirmLabel="Delete"
                icon={<TrashIcon className="size-4" />}
                action={del}
              />
            ) : undefined
          }
        >
          <Button type="submit" form="snippet-form" isPending={busy}>
            Save
          </Button>
          <ActionButton to={listPath} variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
