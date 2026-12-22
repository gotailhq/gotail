import { useState } from "react";
import { useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { FieldView } from "../types";
import { ActionButton, FailureBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions } from "../extension-actions";
import { FormScopeContext, type FormScope } from "../extensions";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";

type SettingForm = { type_name: string; description: string; fields: FieldView[] };

// The form of one setting type, which has a single row: there is no list and no new form.
export function SettingFormPage() {
  const { table } = useParams();
  const { data, error: loadError } = useApiQuery<SettingForm>(`/settings/${table}`);
  const failure = useFailure(loadError, "Failed to load the setting");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const name = data?.type_name ?? "settings";
  useDocumentTitle(`Settings — ${name}`);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => api.put(`/settings/${table}`, body));
      toast("ok", `${name} saved`);
      await invalidateApi("/settings");
    } catch (err) {
      failure.show(err, "Failed to save");
    } finally {
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  const scope: FormScope = { resource: "settings", targets: [{ id: table ?? "", label: name, type: table }], data: form.data, save };

  return (
    <div>
      <PageHeader title={name} crumbs={[{ label: "Settings", url: "/settings" }, { label: name }]}>
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      <FailureBanner failure={failure} />

      {data && (
        <>
          {data.description && <MutedText className="mb-4 block max-w-3xl">{data.description}</MutedText>}
          <Card className="max-w-3xl">
            <Card.Header>
              <SectionTitle>Details</SectionTitle>
            </Card.Header>
            <form
              id="setting-form"
              onSubmit={(e) => {
                e.preventDefault();
                void save();
              }}
            >
              <Card.Content className="space-y-5">
                <FormScopeContext.Provider value={scope}>
                  {data.fields.map((f) => (
                    <Field key={f.name} field={f} form={form} />
                  ))}
                </FormScopeContext.Provider>
              </Card.Content>
            </form>
          </Card>

          <FormActionBar secondary={<FormActions {...scope} />} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
            <Button type="submit" form="setting-form" isPending={busy}>
              Save
            </Button>
            <ActionButton to="/settings" variant="outline">
              Cancel
            </ActionButton>
          </FormActionBar>
        </>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
