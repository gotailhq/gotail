import { Chip } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { RowActions } from "../action-buttons";
import { count } from "../format";
import { useDocumentTitle, useFailure } from "../hooks";
import { GroupsIcon, PlusIcon } from "../icons";
import { EditLink, ListTable } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { toast } from "../toast";
import type { RoleRow } from "../types";
import { ButtonLink, TextLink } from "../buttons";
import { DeleteAction } from "../confirm";
import { EmptyState, FailureBanner, MutedText, PageHeader } from "../ui";

// The sections a group reaches, or a count when there are many.
function reachOf(role: RoleRow) {
  if (role.permission_count === 0) return <Chip color="default" variant="soft">No access</Chip>;
  const sections = role.sections ?? [];
  if (sections.length === 0) return count(role.permission_count, "permission");
  if (sections.length <= 3) return sections.join(" · ");
  return `${count(role.permission_count, "permission")} across ${sections.length} sections`;
}

export function GroupsListPage() {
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
      <ButtonLink to="/settings/groups/new" icon={<PlusIcon className="size-4" />}>
        New group
      </ButtonLink>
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
              cell: (r) => (
                <>
                  <TextLink to={`/settings/groups/${r.name}`} className="font-medium">
                    {r.label}
                  </TextLink>
                  {r.description && <MutedText className="mt-0.5 block text-xs">{r.description}</MutedText>}
                </>
              ),
            },
            { title: "What it may do", className: "text-muted", cell: reachOf },
            { title: "Accounts", className: "text-muted", cell: (r) => r.user_count || "" },
          ]}
          actions={(r) => (
            <>
              <RowActions resource="groups" target={{ id: r.name, label: r.label }} />
              <EditLink to={`/settings/groups/${r.name}`} name={r.label} perm={PERM.settingsEdit} />
              <Allowed perm={PERM.settingsEdit}>
                <DeleteAction
                  of={r.label}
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
