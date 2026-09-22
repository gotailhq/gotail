import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

type SettingForm = { type_name: string; description: string; fields: FieldView[] };

// Edit-only form for one registered setting type. The backend upserts the
// singleton row, so there is no "new" mode and no list to return to: saving
// stays on this screen.
export function SettingFormPage() {
  const { table } = useParams();
  const [data, setData] = useState<SettingForm | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const name = data?.type_name ?? "settings";
  useDocumentTitle(`Settings â ${name}`);

  useEffect(() => {
    // Clear the previous record before loading another one (history
    // back/forward between setting types): a stale form must never be editable.
    setData(null);
    setError("");
    api
      .get<SettingForm>(`/settings/${table}`)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load the settings"));
  }, [table]);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      await api.put(`/settings/${table}`, formPayload(data.fields, form));
      toast("ok", `${name} saved`);
      form.reset();
      guard.allow();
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

          <FormActionBar hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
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
