import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, FailureBanner, FormActionBar, MutedText, PageHeader, SectionTitle } from "../ui";
import { FormActions, ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useFailure } from "../hooks";

type Form = { fields: FieldView[] };

export function UserFormPage() {
  const [busy, setBusy] = useState(false);

  const { data, error: loadError } = useApiQuery<Form>("/users/new");
  const failure = useFailure(loadError, "Failed to load the form");

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  useDocumentTitle("Add user");

  async function save() {
    if (!data || busy) return;
    if (!(form.values["email"] ?? "").trim() || !(form.values["password"] ?? "")) {
      failure.show("Email and password are required.");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      const created = await form.submit((body) => api.post<{ id: number }>("/users", body));
      toast("ok", `${form.values["email"]} can now sign in`);
      // The groups screen counts accounts, so it changes too.
      await invalidateApi("/users", "/roles");
      nav(`/users/${created.id}`, { replace: true });
    } catch (err) {
      failure.show(err, "Could not create the user");
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  const scope: FormScope = { resource: "users", targets: [{ id: "new", label: form.values["email"] || "New account" }], data: form.data, save };

  return (
    <div>
      <PageHeader
        title="Add user"
        description="The account is created straight away; share the password over a trusted channel."
        crumbs={[{ label: "Users", url: "/users" }, { label: "Add user" }]}
      />

      <FailureBanner failure={failure} />

      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Account</SectionTitle>
          </Card.Header>
          <ScopedForm id="user-new-form" scope={scope} locked={busy}>
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
              <MutedText>GoTail does not send invitation emails yet — pass the password on yourself.</MutedText>
            </Card.Content>
          </ScopedForm>
        </Card>
      )}

      {data && (
        <FormActionBar secondary={<FormActions {...scope} />} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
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
