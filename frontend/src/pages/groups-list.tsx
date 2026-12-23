import { Chip } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { RowActions } from "../extension-actions";
import { count } from "../format";
import { useDocumentTitle, useFailure } from "../hooks";
import { GroupsIcon, PencilIcon, PlusIcon } from "../icons";
import { ListTable } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { useToast } from "../toast";
import type { RoleRow } from "../types";
import { ActionButton, DeleteAction, EmptyState, FailureBanner, IconLink, LinkButton, MutedText, PageHeader } from "../ui";

// The sections a group reaches, or a count when there are many.
function reachOf(role: RoleRow) {
  if (role.permission_count === 0) return <Chip color="default" variant="soft">No access</Chip>;
  const sections = role.sections ?? [];
  if (sections.length === 0) return count(role.permission_count, "permission");
  if (sections.length <= 3) return sections.join(" · ");
  return `${count(role.permission_count, "permission")} across ${sections.length} sections`;
}

export function GroupsListPage() {
  const toast = useToast();
  useDocumentTitle("Groups");
  const { data, error, refetch } = useApiQuery<{ roles: RoleRow[] }>("/roles");
  const failure = useFailure(error, "Failed to load groups");

  async function remove(role: RoleRow) {
    await api.del(`/roles/${role.name}`);
    toast("ok", "Group deleted");
    await invalidateApi("/roles", "/users");
  }

  const newGroup = (
    <Allowed perm={PERM.settingsEdit}>
      <ActionButton to="/settings/groups/new" icon={<PlusIcon className="size-4" />}>
        New group
      </ActionButton>
    </Allowed>
  );
  return (
    <div>
      <PageHeader
        title="Groups"
        description="Every account has one group, which decides what it may open and change. Superusers may do everything."
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Groups" }]}
      >
        {newGroup}
      </PageHeader>
      <FailureBanner failure={failure} retry={refetch} />
      {data?.roles.length === 0 ? (
        <EmptyState
          icon={<GroupsIcon className="size-5" />}
          title="No groups yet"
          description="Add a group, tick the parts of the admin it may use, then give it to an account."
          action={newGroup}
        />
      ) : (
        <ListTable
          label="Groups"
          rows={data?.roles}
          error={error}
          id={(r) => r.name}
          columns={[
            {
              title: "Group",
              min: 240,
              cell: (r) => (
                <>
                  <LinkButton to={`/settings/groups/${r.name}`} className="font-medium">
                    {r.label}
                  </LinkButton>
                  {r.description && <MutedText className="mt-0.5 block text-xs">{r.description}</MutedText>}
                </>
              ),
            },
            { title: "What it may do", min: 240, className: "text-muted", cell: reachOf },
            { title: "Accounts", className: "text-muted", cell: (r) => r.user_count || "—" },
          ]}
          actions={(r) => (
            <>
              <RowActions resource="groups" target={{ id: r.name, label: r.label }} />
              <IconLink to={`/settings/groups/${r.name}`} label={`Edit ${r.label}`} icon={<PencilIcon className="size-4" />} />
              <Allowed perm={PERM.settingsEdit}>
                <DeleteAction
                  title={`Delete ${r.label}?`}
                  body={
                    r.user_count > 0 ? (
                      <>
                        {count(r.user_count, "account")} still in <strong>{r.label}</strong>. Move them to another group first.
                      </>
                    ) : (
                      <>
                        <strong>{r.label}</strong> will be removed for good.
                      </>
                    )
                  }
                  action={() => remove(r)}
                />
              </Allowed>
            </>
          )}
        />
      )}
    </div>
  );
}
