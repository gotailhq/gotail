import { Chip, Table } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import type { RoleRow } from "../types";
import {
  ActionButton,
  EmptyState,
  FailureBanner,
  IconConfirmAction,
  IconLink,
  MutedText,
  PageHeader,
  TableSurface,
} from "../ui";
import { RowActions } from "../extension-actions";
import { GroupsIcon, PencilIcon, PlusIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useFailure } from "../hooks";

type ListData = { roles: RoleRow[] };

// The sections a group reaches, or a count when there are many.
function scopeLabel(role: RoleRow): string {
  if (role.permission_count === 0) return "No access";
  const sections = role.sections ?? [];
  if (sections.length === 0) return `${role.permission_count} permissions`;
  if (sections.length <= 3) return sections.join(" · ");
  return `${role.permission_count} permissions across ${sections.length} sections`;
}

export function GroupsListPage() {
  const toast = useToast();
  useDocumentTitle("Groups");

  const { data, error, refetch } = useApiQuery<ListData>("/roles");
  const failure = useFailure(error, "Failed to load groups");

  const del = (name: string) =>
    api.del(`/roles/${name}`).then(async () => {
      toast("ok", "Group deleted");
      await invalidateApi("/roles", "/users");
    });

  const roles = data?.roles ?? [];

  return (
    <div>
      <PageHeader
        title="Groups"
        description={
          roles.length > 0
            ? `${roles.length} group${roles.length === 1 ? "" : "s"}. Every account is given one group, which decides what it may open and change.`
            : "Give each kind of account its own set of permissions."
        }
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Groups" }]}
      >
        <Allowed perm={PERM.settingsEdit}>
          <ActionButton to="/settings/groups/new" icon={<PlusIcon className="size-4" />}>
            Add group
          </ActionButton>
        </Allowed>
      </PageHeader>

      <FailureBanner failure={failure} retry={refetch} />

      {data && roles.length === 0 && (
        <EmptyState
          icon={<GroupsIcon className="size-5" />}
          title="No groups yet"
          description="Add a group, tick the parts of the admin it may use, then assign it to an account."
          action={
            <Allowed perm={PERM.settingsEdit}>
              <ActionButton to="/settings/groups/new" icon={<PlusIcon className="size-4" />}>
                Add group
              </ActionButton>
            </Allowed>
          }
        />
      )}

      {data && roles.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Groups">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "200px" }}>Group</Table.Column>
                    <Table.Column style={{ minWidth: "240px" }}>What it may do</Table.Column>
                    <Table.Column style={{ minWidth: "110px" }}>Accounts</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {roles.map((r) => (
                      <Table.Row key={r.name}>
                        <Table.Cell>
                          <span className="flex flex-wrap items-baseline gap-2">
                            <span className="font-medium">{r.label}</span>
                            {r.is_built_in && (
                              <span
                                className="rounded-full bg-surface-secondary px-2 py-0.5 text-[11px] text-muted"
                                title="One of the groups GoTail creates for a new project"
                              >
                                default
                              </span>
                            )}
                          </span>
                          <span className="mt-0.5 block font-mono text-xs text-muted">{r.name}</span>
                          {r.description && <MutedText className="mt-1 block text-xs">{r.description}</MutedText>}
                        </Table.Cell>
                        <Table.Cell className="text-muted">
                          {r.permission_count === 0 ? (
                            <Chip color="default" variant="soft">
                              No access
                            </Chip>
                          ) : (
                            scopeLabel(r)
                          )}
                        </Table.Cell>
                        <Table.Cell className="text-muted">
                          {r.user_count === 0 ? "—" : `${r.user_count} account${r.user_count === 1 ? "" : "s"}`}
                        </Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-1">
                            <RowActions resource="groups" target={{ id: r.name, label: r.label }} />
                            <IconLink
                              to={`/settings/groups/${r.name}`}
                              label={`Edit ${r.label}`}
                              icon={<PencilIcon className="size-4" />}
                            />
                            <Allowed perm={PERM.settingsEdit}>
                              <IconConfirmAction
                                title={`Delete ${r.label}?`}
                                body={
                                  <>
                                    <strong>{r.label}</strong>
                                    {r.is_built_in && " is one of the groups GoTail creates for a new project."} It will be
                                    removed, and no account may hold a group while it is deleted. Deleting it is permanent: it will
                                    not be created again. Accounts that need another group can be moved first.
                                  </>
                                }
                                label="Delete"
                                icon={<TrashIcon className="size-4" />}
                                action={() => del(r.name)}
                              />
                            </Allowed>
                          </div>
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          <MutedText className="mt-3">
            A change to a group applies the moment it is saved — accounts holding it see the new set of sections. Superusers
            bypass groups entirely.
          </MutedText>
        </>
      )}
    </div>
  );
}
