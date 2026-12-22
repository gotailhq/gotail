import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field, fieldSections } from "../fields";
import { useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ConfirmAction, FailureBanner, FormActionBar, FormSection, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions } from "../extension-actions";
import { FormScopeContext, type FormScope } from "../extensions";
import { HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";

type Form = { type_name: string; fields: FieldView[] };

export function SnippetFormPage({ mode }: { mode: "new" | "edit" }) {
  const { table: snippetTable, id } = useParams();
  const { data, error: loadError } = useApiQuery<Form>(
    mode === "new" ? `/snippets/${snippetTable}/new` : `/snippets/${snippetTable}/${id}`
  );
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const listPath = `/snippets/${snippetTable}`;
  const name = data?.type_name ?? "snippet";
  const secs = data ? fieldSections(data.fields) : [];
  const hasGroups = secs.some((s) => s.title !== "");
  useDocumentTitle(`${mode === "new" ? "New" : "Edit"} ${name}`);

  const failure = useFailure(loadError, "Failed to load the form");

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => (mode === "new" ? api.post(listPath, body) : api.put(`${listPath}/${id}`, body)));
      toast("ok", "Entry saved");
      await invalidateApi("/snippets");
      nav(listPath);
    } catch (err) {
      failure.show(err, "Failed to save");
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  async function del() {
    if (mode !== "edit" || !id) return;
    await api.del(`/snippets/${snippetTable}/${id}`);
    toast("ok", "Entry deleted");
    guard.allow();
    await invalidateApi("/snippets");
    nav(listPath);
  }

  const label = form.values[data?.fields[0]?.name ?? ""] || "New entry";
  const scope: FormScope = {
    resource: "snippets",
    targets: [{ id: id || "new", label, type: snippetTable }],
    data: form.data,
    save,
  };

  return (
    <div>
      <PageHeader
        title={mode === "new" ? "New entry" : "Edit entry"}
        crumbs={[{ label: data?.type_name ?? "Snippets", url: listPath }, { label: mode === "new" ? "New" : "Edit" }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      <FailureBanner failure={failure} />
      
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
            <Card.Content>
              <FormScopeContext.Provider value={scope}>
                {secs.map((s, i) => (
                  <FormSection key={i} title={s.title}>
                    {s.fields.map((f) => (
                      <Field key={f.name} field={f} form={form} />
                    ))}
                  </FormSection>
                ))}
              </FormScopeContext.Provider>
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar
          hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
          secondary={
            <>
              <FormActions {...scope} />
              {mode === "edit" ? (
              <ActionButton
                to={`/snippets/${snippetTable}/${id}/revisions`}
                variant="tertiary"
                icon={<HistoryIcon className="size-4" />}
              >
                Revisions
              </ActionButton>
              ) : undefined}
            </>
          }
          destructive={
            mode === "edit" ? (
              <ConfirmAction
                title="Delete this entry?"
                body={
                  <>This entry will be removed. Content that references it will lose it. This cannot be undone.</>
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
