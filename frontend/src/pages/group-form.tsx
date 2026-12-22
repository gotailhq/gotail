import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Card, Checkbox, Chip, Description } from "@heroui/react";
import { PERM } from "../auth";
import { GroupsIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { PermissionGroupView, RoleForm } from "../types";
import { MutedText, SectionTitle } from "../ui";

function PermissionSection({
  group,
  selected,
  readOnly,
  onToggle,
}: {
  group: PermissionGroupView;
  selected: string[];
  readOnly: boolean;
  onToggle: (keys: string[], on: boolean) => void;
}) {
  const keys = group.permissions.filter((p) => !p.unavailable).map((p) => p.key);
  const chosen = keys.filter((k) => selected.includes(k));
  const all = keys.length > 0 && chosen.length === keys.length;
  const some = chosen.length > 0 && !all;

  return (
    <Card>
      <Card.Header>
        <SectionTitle
          action={
            <Checkbox
              isSelected={all}
              isIndeterminate={some}
              isDisabled={readOnly}
              onChange={(on: boolean) => onToggle(keys, on)}
            >
              <Checkbox.Content>
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                <span className="text-xs text-muted">{all ? "Clear all" : "Select all"}</span>
              </Checkbox.Content>
            </Checkbox>
          }
        >
          {group.name}
        </SectionTitle>
      </Card.Header>
      <Card.Content className="space-y-3">
        {group.description && <MutedText className="block text-xs">{group.description}</MutedText>}
        <div className="space-y-2.5">
          {group.permissions.map((p) => (
            <Checkbox
              key={p.key}
              isSelected={selected.includes(p.key)}
              isDisabled={p.unavailable || readOnly}
              onChange={(on: boolean) => onToggle([p.key], on)}
            >
              <Checkbox.Content>
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                <span className="flex flex-col">
                  <span className="text-sm">{p.label}</span>
                  <span className="font-mono text-[11px] text-muted">{p.key}</span>
                </span>
              </Checkbox.Content>
            </Checkbox>
          ))}
        </div>
      </Card.Content>
    </Card>
  );
}

// samePermissions compares two selections, ignoring their order.
function samePermissions(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const have = new Set(a);
  return b.every((k) => have.has(k));
}

export function GroupFormPage() {
  const { name } = useParams();
  const nav = useNavigate();
  // The ticked boxes, or null until one is changed.
  const [ticked, setTicked] = useState<string[] | null>(null);
  const record = useRecordForm<RoleForm, RoleForm>({
    base: "/roles",
    id: name,
    noun: "group",
    perm: PERM.settingsEdit,
    isEdited: (group) => ticked !== null && !samePermissions(ticked, group.permissions.selected),
    whyNotReady: (typed) => (typed["name"]?.trim() ? "" : "Name is required."),
    body: (typed, group) => ({ ...typed, name: typed["name"].trim(), permissions: ticked ?? group.permissions.selected }),
    saved: (group) => (name ? "Group saved" : `Group “${group.label || group.name}” created`),
    invalidates: ["/roles", "/users"],
    leave: () => nav("/settings/groups"),
  });
  const { data, form, readOnly } = record;
  const stored = data?.permissions.selected ?? [];
  const selected = ticked ?? stored;

  function toggle(keys: string[], on: boolean) {
    setTicked((now) => [...(now ?? stored).filter((k) => !keys.includes(k)), ...(on ? keys : [])]);
  }

  const groups = data?.permissions.groups ?? [];
  return (
    <RecordScreen
      record={record}
      title={name ? data?.label || "Edit group" : "Add group"}
      tabTitle={name ? "Edit group" : "Add group"}
      description="Tick everything this group may reach in the admin. Unticked sections are hidden from its accounts and refused by the API."
      crumbs={[
        { label: "Settings", url: "/settings" },
        { label: "Groups", url: "/settings/groups" },
        { label: name ? data?.label || "…" : "New group" },
      ]}
      chips={data?.is_built_in && <Chip color="default" variant="soft">Default group</Chip>}
      target={{ resource: "groups", label: form.values["name"] || name || "Group", data: { ...form.data, permissions: selected } }}
      back="/settings/groups"
      heading={
        <span className="flex items-center gap-2">
          <GroupsIcon className="size-4 text-muted" />
          Group
        </span>
      }
      saveLabel={name ? "Save group" : "Create group"}
      note={data && <Notes group={data} />}
    >
      <div className="mt-6">
        <h3 className="mb-1 text-base font-semibold">Permissions</h3>
        <Description className="mb-4 block">
          {selected.length} of {groups.reduce((n, g) => n + g.permissions.length, 0)} permissions selected.
        </Description>
        <div className="grid gap-4 lg:grid-cols-2">
          {groups.map((g) => (
            <PermissionSection key={g.name} group={g} selected={selected} readOnly={readOnly !== ""} onToggle={toggle} />
          ))}
        </div>
      </div>
    </RecordScreen>
  );
}

function Notes({ group }: { group: RoleForm }) {
  return (
    <>
      <MutedText>
        {group.is_built_in
          ? "This group ships with GoTail as a default. Its permissions, its label and its name are yours to change, and a project that has no use for it can delete it — it will not be created again."
          : "The name identifies the group in the database and in the accounts that hold it — renaming it carries those accounts over."}
      </MutedText>
      {group.user_count > 0 && (
        <MutedText>
          {group.user_count} account{group.user_count === 1 ? "" : "s"} currently use this group; a saved change applies to them
          immediately.
        </MutedText>
      )}
    </>
  );
}
