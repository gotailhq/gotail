import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

type Form = { fields: FieldView[] };

export function SiteFormPage({ mode }: { mode: "new" | "edit" }) {
  const { id } = useParams();
  const [data, setData] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  useDocumentTitle(mode === "new" ? "Add site" : "Edit site");

  useEffect(() => {
    // Clear the previous record before loading another one (history
    // back/forward between two sites): a stale form must never be editable.
    setData(null);
    setError("");
    const path = mode === "new" ? "/sites/new" : `/sites/${id}`;
    api
      .get<Form>(path)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load the form"));
  }, [mode, id]);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      const payload = formPayload(data.fields, form);
      if (mode === "new") {
        await api.post("/sites", payload);
      } else {
        await api.put(`/sites/${id}`, payload);
      }
      toast("ok", "Site saved");
      form.reset();
      guard.allow();
      nav("/settings/sites");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the site");
      setBusy(false);
    }
  }

  return (
    <div>
      <PageHeader
        title={mode === "new" ? "Add site" : "Edit site"}
        crumbs={[{ label: "Sites", url: "/settings/sites" }, { label: mode === "new" ? "New site" : "Edit site" }]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      
      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Site</SectionTitle>
          </Card.Header>
          <form id="site-form" onSubmit={(e) => { e.preventDefault(); void save(); }}>
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>
                A site maps a hostname to the page that serves <code className="font-mono">/</code> for that host. Exact hostnames win over
                the default site.
              </MutedText>
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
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
