import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { FieldView } from "../types";
import { ActionButton, FailureBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions, ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";

type Form = { fields: FieldView[] };

export function SiteFormPage({ mode }: { mode: "new" | "edit" }) {
  const { id } = useParams();
  const path = mode === "new" ? "/sites/new" : `/sites/${id}`;
  const { data, error: loadError } = useApiQuery<Form>(path);
  const failure = useFailure(loadError, "Failed to load the site");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  useDocumentTitle(mode === "new" ? "Add site" : "Edit site");

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => (mode === "new" ? api.post("/sites", body) : api.put(`/sites/${id}`, body)));
      toast("ok", "Site saved");
      await invalidateApi("/sites");
      nav("/settings/sites");
    } catch (err) {
      failure.show(err, "Failed to save the site");
      setBusy(false);
    }
  }

  const scope: FormScope = { resource: "sites", targets: [{ id: id || "new", label: form.values["hostname"] || "Site" }], data: form.data, save };

  return (
    <div>
      <PageHeader
        title={mode === "new" ? "Add site" : "Edit site"}
        crumbs={[{ label: "Sites", url: "/settings/sites" }, { label: mode === "new" ? "New site" : "Edit site" }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      <FailureBanner failure={failure} />
      
      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Site</SectionTitle>
          </Card.Header>
          <ScopedForm id="site-form" scope={scope} locked={busy}>
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>
                A site maps a hostname to the page that serves <code className="font-mono">/</code> for that host. Exact hostnames win over
                the default site.
              </MutedText>
            </Card.Content>
          </ScopedForm>
        </Card>
      )}

      {data && (
        <FormActionBar secondary={<FormActions {...scope} />} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
          <Button type="submit" form="site-form" isPending={busy}>
            Save site
          </Button>
          <ActionButton to="/settings/sites" variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
