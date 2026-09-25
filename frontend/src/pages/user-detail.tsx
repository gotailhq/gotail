import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView, UserDetail } from "../types";
import {
  ActionButton,
  ConfirmAction,
  ErrorBanner,
  FormActionBar,
  MutedText,
  PageHeader,
  SectionTitle,
  UnsavedChangesDialog,
} from "../ui";
import { TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";
import { formatDateTime, parseServerTime } from "../format";

type UserData = { user: UserDetail; fields: FieldView[] };

// One account: name, email, role, password and active state — the same
// open-a-record pattern the page and snippet editors use.
export function UserDetailPage() {
  const { id } = useParams();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");

  // The id is the cache key: opening another account is another query, and the
  // one for this account is still there when the editor comes back to it.
  const { data, error: loadError } = useApiQuery<UserData>(`/users/${id}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the account") : error;
  const message = failed === dismissed ? "" : failed;

  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  const name = data?.user.name || data?.user.email || "Account";
  useDocumentTitle(name);

  async function save() {
    if (!data || busy) return;
    if (!form.dirty) {
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await api.put(`/users/${id}`, formPayload(data.fields, form));
      toast("ok", "Account saved");
      form.reset();
      // This account, every listing of it, and the groups screen — which counts
      // the accounts holding each group.
      await invalidateApi("/users", "/roles");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the account");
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
        <ErrorBanner>{failed}</ErrorBanner>
        <ActionButton to="/users" variant="outline">
          Back to users
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { user, fields } = data;
  // The API only describes the group picker for someone who may assign groups,
  // so its presence is also the signal for offering the Groups screen.
  const canManage = fields.some((f) => f.name === "role");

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
        {canManage && (
          <ActionButton to="/settings/groups" variant="outline" size="sm">
            Manage groups
          </ActionButton>
        )}
      </PageHeader>
      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      <Card className="max-w-3xl">
        <Card.Header>
          <SectionTitle>Account</SectionTitle>
        </Card.Header>
        <form
          id="user-detail-form"
          onSubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <Card.Content className="space-y-5">
            {fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
            {user.is_self && (
              <MutedText>
                You cannot deactivate, delete or change the superuser access of your own account — ask another superuser to do it.
              </MutedText>
            )}
          </Card.Content>
        </form>
      </Card>

      <FormActionBar
        hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
        destructive={
          // Nobody deletes their own account: the API refuses it, and the card
          // above says so.
          !user.is_self ? (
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
        <Button type="submit" form="user-detail-form" isPending={busy}>
          Save
        </Button>
        <ActionButton to="/users" variant="outline">
          Cancel
        </ActionButton>
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
