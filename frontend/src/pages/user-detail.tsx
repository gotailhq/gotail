import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api } from "../api";
import { hasPermission, PERM, useAuth } from "../auth";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import type { FieldView, UserDetail } from "../types";
import {
  ActionButton,
  ConfirmAction,
  ErrorBanner,
  FailureBanner,
  FormActionBar,
  MutedText,
  PageHeader,
  SectionTitle,
  UnsavedChangesDialog,
} from "../ui";
import { FormActions, ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";
import { formatDateTime, parseServerTime } from "../format";

type UserData = { user: UserDetail; fields: FieldView[] };

export function UserDetailPage() {
  const { id } = useParams();
  const { user: me } = useAuth();
  const [busy, setBusy] = useState(false);

  const { data, error: loadError } = useApiQuery<UserData>(`/users/${id}`);
  const failure = useFailure(loadError, "Failed to load the account");

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const name = data?.user.name || data?.user.email || "Account";
  useDocumentTitle(name);

  async function save() {
    if (!data || busy) return;
    if (!form.hasEdits()) {
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => api.put(`/users/${id}`, body));
      toast("ok", "Account saved");
      // The groups screen counts accounts, so it changes too.
      await invalidateApi("/users", "/roles");
    } catch (err) {
      failure.show(err, "Failed to save the account");
    } finally {
      setBusy(false);
    }
  }

  useSaveShortcut(save);

  async function del() {
    if (!data) return;
    await api.del(`/users/${id}`);
    toast("ok", `${data.user.email} deleted`);
    await invalidateApi("/users", "/roles");
    guard.allow();
    nav("/users");
  }

  if (loadError && !data) {
    return (
      <div>
        <ErrorBanner>{failure.message}</ErrorBanner>
        <ActionButton to="/users" variant="outline">
          Back to users
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { user, fields } = data;
  // The API sends the role field only to accounts that may assign groups.
  const canManage = fields.some((f) => f.name === "role");
  const readOnly = !user.can_edit;

  const scope: FormScope = { resource: "users", targets: [{ id: user.id, label: user.email }], data: form.data, save: readOnly ? undefined : save };

  return (
    <div>
      <PageHeader
        title={name}
        crumbs={[{ label: "Users", url: "/users" }, { label: user.email }]}
        description={
          user.last_login_at
            ? `Last signed in ${formatDateTime(parseServerTime(user.last_login_at))}`
            : "Has not signed in yet"
        }
      >
        {user.is_self && <Chip color="accent" variant="soft">This is you</Chip>}
        {!user.is_active && <Chip color="default" variant="soft">Inactive</Chip>}
        {user.is_superuser ? (
          <Chip color="accent" variant="soft">Superuser</Chip>
        ) : (
          <Chip color="default" variant="soft">{user.role_label || user.role || "No group"}</Chip>
        )}
        {canManage && hasPermission(me, PERM.settingsView) && (
          <ActionButton to="/settings/groups" variant="outline" size="sm">
            Manage groups
          </ActionButton>
        )}
      </PageHeader>
      <FailureBanner failure={failure} />

      <Card className="max-w-3xl">
        <Card.Header>
          <SectionTitle>Account</SectionTitle>
        </Card.Header>
        <ScopedForm id="user-detail-form" scope={scope}>
          <Card.Content className="space-y-5">
            {readOnly && <MutedText>This account is a superuser. Only another superuser can change it.</MutedText>}
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
            {user.is_self && (
              <MutedText>
                You cannot deactivate, delete or change the superuser access of your own account — ask another superuser to do it.
              </MutedText>
            )}
          </Card.Content>
        </ScopedForm>
      </Card>

      <FormActionBar
        hint={readOnly ? undefined : form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
        secondary={<FormActions {...scope} />}
        destructive={
          // The API refuses to delete your own account.
          !user.is_self && !readOnly ? (
            <ConfirmAction
              title="Delete this account?"
              body={
                <>
                  <strong>{user.email}</strong> will be removed and signed out everywhere. Pages and revisions they wrote stay in
                  place. This cannot be undone.
                </>
              }
              label="Delete"
              confirmLabel="Delete account"
              icon={<TrashIcon className="size-4" />}
              action={del}
            />
          ) : undefined
        }
      >
        {!readOnly && (
          <Button type="submit" form="user-detail-form" isPending={busy}>
            Save
          </Button>
        )}
        <ActionButton to="/users" variant="outline">
          {readOnly ? "Back to users" : "Cancel"}
        </ActionButton>
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
