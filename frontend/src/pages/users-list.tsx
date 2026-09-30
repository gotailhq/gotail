import { useState } from "react";
import { Table } from "@heroui/react";
import { ApiError } from "../api";
import { useApiQuery } from "../query";
import type { UserRow } from "../types";
import { ActionButton, EmptyState, ErrorBanner, IconLink, LinkButton, MutedText, PageHeader, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { PencilIcon, PlusIcon, UsersIcon } from "../icons";
import { useAuth } from "../auth";
import { useDocumentTitle } from "../hooks";
import { formatDateTime, parseServerTime, timeAgo } from "../format";

type ListData = { users: UserRow[] };

// Group wording: a superuser outranks any group, so it labels the account
// instead. The label comes from the group itself (Settings → Groups).
function roleLabel(u: UserRow): string {
  if (u.is_superuser) return "Superuser";
  if (!u.role) return "No group";
  return u.role_label || u.role;
}

// Accounts are opened, not toggled: each row leads to the detail screen that
// holds the name, role, password and active state.
export function UsersListPage() {
  const { user: me } = useAuth();
  useDocumentTitle("Users");

  // One cached answer for the account list (see query.tsx): every screen that
  // lists accounts reads /users, and an account write revalidates it.
  const { data, error, refetch } = useApiQuery<ListData>("/users");
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const failed = error ? (error instanceof ApiError ? error.message : "Failed to load users") : "";
  const message = failed === dismissed ? "" : failed;

  const users = data?.users ?? [];
  const active = users.filter((u) => u.is_active).length;

  return (
    <div>
      <PageHeader
        title="Users"
        description={
          users.length > 0
            ? `${users.length} account${users.length === 1 ? "" : "s"} · ${active} active. Open an account to change its role or password.`
            : "People who can sign in to this admin."
        }
      >
        <ActionButton to="/users/new" icon={<PlusIcon className="size-4" />}>
          Add user
        </ActionButton>
      </PageHeader>

      {message && (
        <ErrorBanner onDismiss={() => setDismissed(message)}>
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}

      {data && users.length === 0 && (
        <EmptyState
          icon={<UsersIcon className="size-5" />}
          title="No users yet"
          description="Create an account for everyone who edits content, then pick what each one may do."
          action={
            <ActionButton to="/users/new" icon={<PlusIcon className="size-4" />}>
              Add user
            </ActionButton>
          }
        />
      )}

      {data && users.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Users">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "250px" }}>Email</Table.Column>
                    <Table.Column style={{ minWidth: "140px" }}>Name</Table.Column>
                    <Table.Column style={{ minWidth: "120px" }}>Group</Table.Column>
                    <Table.Column>Status</Table.Column>
                    <Table.Column style={{ minWidth: "150px" }}>Last signed in</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {users.map((u) => {
                      const isMe = !!me && me.id === u.id;
                      return (
                        <Table.Row key={u.id}>
                          <Table.Cell>
                            <span className="flex flex-wrap items-baseline gap-2">
                              <LinkButton to={`/users/${u.id}`} className="font-medium">
                                {u.email}
                              </LinkButton>
                              {isMe && <span className="text-xs text-muted">(you)</span>}
                            </span>
                          </Table.Cell>
                          <Table.Cell className="text-muted">{u.name || "—"}</Table.Cell>
                          <Table.Cell className="text-muted">{roleLabel(u)}</Table.Cell>
                          <Table.Cell>
                            <span className={u.is_active ? "text-sm text-success" : "text-sm text-muted"}>
                              {u.is_active ? "Active" : "Inactive"}
                            </span>
                          </Table.Cell>
                          <Table.Cell className="text-muted">
                            <span title={u.last_login_at ? formatDateTime(parseServerTime(u.last_login_at)) : "Never signed in"}>
                              {u.last_login_at ? timeAgo(parseServerTime(u.last_login_at)) : "never"}
                            </span>
                          </Table.Cell>
                          <Table.Cell style={{ textAlign: "right" }}>
                            <RowActions resource="users" target={{ id: u.id, label: u.email }} />
                            <IconLink to={`/users/${u.id}`} label={`Edit ${u.email}`} icon={<PencilIcon className="size-4" />} />
                          </Table.Cell>
                        </Table.Row>
                      );
                    })}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          <MutedText className="mt-3">
            A group decides what an account may do; the groups themselves are defined under{" "}
            <LinkButton to="/settings/groups" className="underline">
              Settings → Groups
            </LinkButton>
            . Superusers bypass groups entirely, and inactive accounts cannot sign in.
          </MutedText>
        </>
      )}
    </div>
  );
}
