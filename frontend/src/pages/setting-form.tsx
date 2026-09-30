import { useState } from "react";
import { useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { FieldView } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { FormActions } from "../extension-actions";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

type SettingForm = { type_name: string; description: string; fields: FieldView[] };

// Edit-only form for one registered setting type. The backend upserts the
// singleton row, so there is no "new" mode and no list to return to: saving
// stays on this screen.
export function SettingFormPage() {
  const { table } = useParams();
  // The setting type is part of the path, so its own answer is cached under it
  // (see query.tsx): moving between two types is two queries, and neither shows
  // the other's form.
  const { data } = useApiQuery<SettingForm>(`/settings/${table}`);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const name = data?.type_name ?? "settings";
  useDocumentTitle(`Settings â ${name}`);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      await api.put(`/settings/${table}`, formPayload(data.fields, form));
      toast("ok", `${name} saved`);
      form.reset();
      guard.allow();
      // The settings overview reads the same resource.
      await invalidateApi("/settings");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save");
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  return (
    <div>
      <PageHeader title={name} crumbs={[{ label: "Settings", url: "/settings" }, { label: name }]}>
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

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
                {data.fields.map((f) => (
                  <Field key={f.name} field={f} form={form} />
                ))}
              </Card.Content>
            </form>
          </Card>

          <FormActionBar secondary={<FormActions resource="settings" targets={[{ id: table ?? "settings", label: table ?? "Settings" }]} data={form.values} save={save} />} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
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
