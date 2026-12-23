import { Chip } from "@heroui/react";
import { Allowed, PERM, useAuth } from "../auth";
import { RowActions } from "../extension-actions";
import { formatDateTime, parseServerTime, timeAgo } from "../format";
import { useDocumentTitle } from "../hooks";
import { PencilIcon, PlusIcon } from "../icons";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import type { UserRow } from "../types";
import { ActionButton, FailureBanner, IconLink, LinkButton, MutedText, PageHeader } from "../ui";

// A superuser bypasses groups, so the group is not shown for one.
function groupOf(u: UserRow): string {
  if (u.is_superuser) return "Superuser";
  return u.role_label || u.role || "No group";
}

export function UsersListPage() {
  const { user: me } = useAuth();
  const list = useSearchList<{ users: UserRow[]; total: number }>("/users", "users");
  const { data, failure, q } = list;
  useDocumentTitle("Users");
  return (
    <div>
      <PageHeader title="Users" description="People who can sign in to this admin.">
        <Allowed perm={PERM.userManage}>
          <ActionButton to="/users/new" icon={<PlusIcon className="size-4" />}>
            New user
          </ActionButton>
        </Allowed>
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      <ListSearch list={list} placeholder="Search by email or name" noun="user" />
      <ListTable
        label="Users"
        rows={data?.users}
        error={list.error}
        id={(u) => u.id}
        nothing={q ? `Nobody matches “${q}”.` : undefined}
        columns={[
          {
            title: "Email",
            min: 250,
            cell: (u) => (
              <span className="flex flex-wrap items-baseline gap-2">
                <LinkButton to={`/users/${u.id}`} className="font-medium">
                  {u.email}
                </LinkButton>
                {me?.id === u.id && <span className="text-xs text-muted">(you)</span>}
              </span>
            ),
          },
          { title: "Name", min: 140, className: "text-muted", cell: (u) => u.name || "—" },
          { title: "Group", min: 120, className: "text-muted", cell: groupOf },
          {
            title: "Status",
            cell: (u) => (
              <Chip color={u.is_active ? "success" : "default"} variant="soft">
                {u.is_active ? "Active" : "Inactive"}
              </Chip>
            ),
          },
          {
            title: "Last signed in",
            min: 150,
            className: "text-muted",
            cell: (u) =>
              u.last_login_at ? <span title={formatDateTime(parseServerTime(u.last_login_at))}>{timeAgo(parseServerTime(u.last_login_at))}</span> : "Never",
          },
        ]}
        actions={(u) => (
          <>
            <RowActions resource="users" target={{ id: u.id, label: u.email }} />
            <IconLink to={`/users/${u.id}`} label={`Edit ${u.email}`} icon={<PencilIcon className="size-4" />} />
          </>
        )}
      />
      <ListPager list={list} />
      <Allowed perm={PERM.settingsView}>
        <MutedText className="mt-3">
          The group of an account decides what it may do. Groups are defined under{" "}
          <LinkButton to="/settings/groups" className="underline">
            Settings → Groups
          </LinkButton>
          .
        </MutedText>
      </Allowed>
    </div>
  );
}
