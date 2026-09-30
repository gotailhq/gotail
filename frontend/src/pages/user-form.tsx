import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle } from "../ui";
import { FormActions } from "../extension-actions";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut } from "../hooks";

type Form = { fields: FieldView[] };

// Create an account. The form is described by the API (GET /users/new), so the
// role picker and its wording come from the same place the detail screen uses.
export function UserFormPage() {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");

  // The form description is a GET like any other, so it is cached by its path
  // (see query.tsx) and shares the answer with any other reader of it.
  const { data, error: loadError } = useApiQuery<Form>("/users/new");
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;
  const message = failed === dismissed ? "" : failed;

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  useDocumentTitle("Add user");

  async function save() {
    if (!data || busy) return;
    if (!(form.values["email"] ?? "").trim() || !(form.values["password"] ?? "")) {
      setError("Email and password are required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const created = await api.post<{ id: number }>("/users", formPayload(data.fields, form));
      toast("ok", `${form.values["email"]} can now sign in`);
      // The account list, and the groups screen counting the accounts holding
      // each group.
      await invalidateApi("/users", "/roles");
      nav(`/users/${created.id}`, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not create the user");
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  return (
    <div>
      <PageHeader
        title="Add user"
        description="The account is created straight away; share the password over a trusted channel."
        crumbs={[{ label: "Users", url: "/users" }, { label: "Add user" }]}
      />

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Account</SectionTitle>
          </Card.Header>
          <form
            id="user-new-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>goTail does not send invitation emails yet — pass the password on yourself.</MutedText>
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar secondary={<FormActions resource="users" targets={[{ id: "new", label: form.values["email"] || "New account" }]} data={form.values} save={save} />} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
          <Button type="submit" form="user-new-form" isPending={busy}>
            Create user
          </Button>
          <ActionButton to="/users" variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}
    </div>
  );
}
