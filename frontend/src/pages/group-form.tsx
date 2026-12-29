import { useRef, useState } from "react";
import { useParams } from "react-router-dom";
import { Card, Checkbox, Description } from "@heroui/react";
import { PERM } from "../auth";
import { count, slugify } from "../format";
import { GroupsIcon } from "../icons";
import { RecordScreen, useRecordForm } from "../record-form";
import type { PermissionGroupView, RoleForm } from "../types";
import { MutedText, SectionTitle } from "../ui";
import { Tick } from "../form-layout";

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
          level={3}
          action={
            <Checkbox
              aria-label={`${all ? "Clear all" : "Select all"}: ${group.name}`}
              isSelected={all}
              isIndeterminate={some}
              isDisabled={readOnly}
              onChange={(on: boolean) => onToggle(keys, on)}
            >
              <Tick>
                <span className="text-xs text-muted">{all ? "Clear all" : "Select all"}</span>
              </Tick>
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
              <Tick>
                <span className="text-sm" title={p.key}>{p.label}</span>
              </Tick>
            </Checkbox>
          ))}
        </div>
      </Card.Content>
    </Card>
  );
}

type Ticked = Record<string, boolean>; // what was ticked or unticked, by the key of the permission

const withTicked = (stored: string[], ticked: Ticked) => [...stored.filter((key) => !(key in ticked)), ...Object.keys(ticked).filter((key) => ticked[key])];

// editsOf leaves out the boxes that are back where they were.
const editsOf = (stored: string[], ticked: Ticked): Ticked => Object.fromEntries(Object.entries(ticked).filter(([key, isOn]) => isOn !== stored.includes(key)));

export function GroupFormPage() {
  const { name } = useParams();
  const [ticked, setTicked] = useState<Ticked>({});
  const record = useRecordForm<RoleForm, RoleForm>({
    base: "/roles",
    id: name,
    noun: "group",
    perm: PERM.settingsEdit,
    editsOnly: true,
    isEdited: ({ permissions }) => Object.keys(editsOf(permissions.selected, ticked)).length > 0,
    needs: ["display_name", "name"],
    body: (sent, { permissions: { selected } }) => (name ? { ...sent, ticked: editsOf(selected, ticked) } : { ...sent, permissions: withTicked(selected, ticked) }),
    saved: (group) => {
      setTicked((now) => editsOf(group.permissions.selected, now)); // what is saved is no edit any more
      return name ? "Group saved" : `Group “${group.label || group.name}” created`;
    },
    invalidates: ["/roles", "/users"],
    next: (group) => `/settings/groups/${group.name}`,
    moves: (typed) => !name || typed["name"].trim() !== name,
  });
  const { data, form, readOnly } = record;
  const selected = withTicked(data?.permissions.selected ?? [], ticked);
  const groups = data?.permissions.groups ?? [];
  const shown = groups.flatMap((g) => g.permissions);

  // Everything about an object needs the permission to see it: "page:edit" needs "page:view".
  function toggle(keys: string[], on: boolean) {
    const all = shown.map((p) => p.key);
    const viewOf = (key: string) => key.replace(/:.*/, ":view");
    const changed = on ? all.filter((k) => keys.includes(k) || keys.some((key) => viewOf(key) === k)) : all.filter((k) => keys.includes(k) || keys.includes(viewOf(k)));
    setTicked((now) => ({ ...now, ...Object.fromEntries(changed.map((key) => [key, on])) }));
  }

  const identifierEdited = useRef(false);
  function onValueChange(field: string, value: string) {
    if (field === "name") identifierEdited.current = true;
    if (field === "display_name" && !name && !identifierEdited.current) form.setValue("name", slugify(value));
  }
  const title = name ? data?.label || name : "New group";
  return (
    <RecordScreen
      record={record}
      title={title}
      description="Tick everything that the accounts of this group may do."
      crumbs={[{ label: "Settings", url: "/settings" }, { label: "Groups", url: "/settings/groups" }, { label: title }]}
      target={{ resource: "groups", label: () => form.values["name"] || name || "Group", data: { permissions: selected } }}
      back="/settings/groups"
      heading={
        <span className="flex items-center gap-2">
          <GroupsIcon className="size-4 text-muted" />
          Group
        </span>
      }
      note={data && data.user_count > 0 && <MutedText>A change applies at once to the {count(data.user_count, "account")} of this group.</MutedText>}
      onValueChange={onValueChange}
    >
      <div className="mt-6">
        <h2 className="mb-1 text-base font-semibold">Permissions</h2>
        <Description className="mb-4 block">
          {shown.filter((p) => selected.includes(p.key)).length} of {shown.length} permissions selected.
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
