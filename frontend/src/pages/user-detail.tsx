import { useNavigate, useParams } from "react-router-dom";
import { Button, Chip } from "@heroui/react";
import { PERM, useAuth, useCan } from "../auth";
import { formatDateTime, parseServerTime } from "../format";
import { LogoutIcon } from "../icons";
import { RecordScreen, SEE_ONLY, useRecordForm } from "../record-form";
import type { FieldView, UserDetail } from "../types";
import { ActionButton, MutedText } from "../ui";

export function UserDetailPage() {
  const { id = "" } = useParams();
  const nav = useNavigate();
  const can = useCan();
  // Known without the record, so that the way out is there even when that cannot be loaded.
  const isSelf = String(useAuth().user?.id) === id;
  const record = useRecordForm<{ user: UserDetail; fields: FieldView[] }>({
    base: "/users",
    id,
    noun: "account",
    whyReadOnly: ({ user }) => {
      if (user.can_edit) return "";
      return can(PERM.userManage) ? "This account is a superuser. Only another superuser can change it." : SEE_ONLY;
    },
    saved: () => "Account saved",
    // The groups screen counts accounts, so it changes too.
    invalidates: ["/users", "/roles"],
  });
  const { data, readOnly } = record;
  const user = data?.user;
  const name = user?.name || user?.email || "Account";
  const [back, crumbs] = can(PERM.userView)
    ? ["/users", [{ label: "Users", url: "/users" }, { label: isSelf ? "Your profile" : name }]]
    : ["/", [{ label: "Dashboard", url: "/" }, { label: "Your profile" }]];
  // The API sends the role field only to accounts that may assign groups.
  const managesGroups = !!data?.fields.some((f) => f.name === "role") && can(PERM.settingsView);
  return (
    <RecordScreen
      record={record}
      title={name}
      description={
        user &&
        (user.last_login_at ? `Last signed in ${formatDateTime(parseServerTime(user.last_login_at))}` : "Has not signed in yet")
      }
      crumbs={crumbs}
      chips={
        <>
          {user && !user.is_active && <Chip color="default" variant="soft">Inactive</Chip>}
          {user && (
            <Chip color={user.is_superuser ? "accent" : "default"} variant="soft">
              {user.is_superuser ? "Superuser" : user.role_label || user.role || "No group"}
            </Chip>
          )}
          {managesGroups && !isSelf && (
            <ActionButton to="/settings/groups" variant="outline">
              Manage groups
            </ActionButton>
          )}
          {isSelf && (
            <Button size="sm" variant="danger" onPress={() => nav("/logout", { state: "asked" })}>
              <LogoutIcon className="size-4" />
              Log out
            </Button>
          )}
        </>
      }
      target={{ resource: "users", label: user?.email ?? "Account" }}
      back={back}
      heading="Account"
      note={
        isSelf && (
          <MutedText>
            You cannot deactivate, delete or change the superuser access of your own account — ask another superuser to do it.
          </MutedText>
        )
      }
      deletionWarning={
        !isSelf && !readOnly && can(PERM.userManage) && (
          <>
            <strong>{user?.email}</strong> will be removed and signed out everywhere. Pages and revisions they wrote stay in place. This
            cannot be undone.
          </>
        )
      }
    />
  );
}
