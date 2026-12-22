import { useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { FieldView } from "../types";
import { ActionButton, FailureBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions } from "../extension-actions";
import { LinkIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";
import type { RedirectRow } from "./redirects";

type Form = {
  fields: FieldView[];
  // Set only when editing. The path and the site cannot change, so they are not fields.
  redirect?: RedirectRow;
};

export function RedirectFormPage({ mode }: { mode: "new" | "edit" }) {
  const { id } = useParams();
  const [params] = useSearchParams();
  // ?path= fills in the old path of a new redirect.
  const pathParam = params.get("path") ?? "";
  const query = mode === "new" && pathParam ? `?path=${encodeURIComponent(pathParam)}` : "";
  const path = mode === "new" ? `/redirects/new${query}` : `/redirects/${id}`;
  const { data, error: loadError } = useApiQuery<Form>(path);
  const failure = useFailure(loadError, "Failed to load the redirect");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  useDocumentTitle(mode === "new" ? "Add redirect" : "Edit redirect");

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => (mode === "new" ? api.post("/redirects", body) : api.put(`/redirects/${id}`, body)));
      toast("ok", mode === "new" ? "Redirect added" : "Redirect saved");
      await invalidateApi("/redirects");
      nav("/settings/redirects");
    } catch (err) {
      failure.show(err, "Failed to save the redirect");
      setBusy(false);
    }
  }

  const redirect = data?.redirect;

  return (
    <div>
      <PageHeader
        title={mode === "new" ? "Add redirect" : "Edit redirect"}
        crumbs={[
          { label: "Redirects", url: "/settings/redirects" },
          { label: mode === "new" ? "New redirect" : "Edit redirect" },
        ]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      <FailureBanner failure={failure} />

      {redirect && (
        <div className="mb-5 max-w-3xl">
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className="text-muted">Answers for</span>
            <span className="font-mono font-medium">{redirect.old_path}</span>
            <span className="text-muted">on</span>
            {redirect.hostname ? (
              <span className="font-medium">{redirect.hostname}</span>
            ) : (
              <span className="text-muted">a site that no longer exists</span>
            )}
          </div>
          <MutedText className="mt-1 block">
            The path and the site cannot be changed here — delete this redirect and add another to move it.
          </MutedText>
          {redirect.broken && (
            <p className="mt-1 text-xs text-danger">
              The destination page is unpublished or no longer exists, so this redirect serves nobody — choose a new
              destination to fix it.
            </p>
          )}
        </div>
      )}

      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>
              <span className="flex items-center gap-2">
                <LinkIcon className="size-4 text-muted" />
                Redirect
              </span>
            </SectionTitle>
          </Card.Header>
          <form
            id="redirect-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>
                A page destination keeps working when the page moves again; a URL destination is for everything else, including
                paths that were never a page here.
              </MutedText>
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar
          secondary={
            <FormActions
              resource="redirects"
              targets={[{ id: id || "new", label: redirect?.old_path ?? "New redirect", type: redirect?.to_kind }]}
              data={form.data}
              save={save}
            />
          }
          hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
        >
          <Button type="submit" form="redirect-form" isPending={busy}>
            {mode === "new" ? "Create redirect" : "Save redirect"}
          </Button>
          <ActionButton to="/settings/redirects" variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
