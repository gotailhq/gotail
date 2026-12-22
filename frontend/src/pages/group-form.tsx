import { useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Checkbox, Chip, Description } from "@heroui/react";
import { api } from "../api";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { PermissionGroupView, RoleForm } from "../types";
import {
  ActionButton,
  FailureBanner,
  FormActionBar,
  MutedText,
  PageHeader,
  SectionTitle,
  UnsavedChangesDialog,
} from "../ui";
import { FormActions, ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { GroupsIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";

function PermissionSection({
  group,
  selected,
  onToggle,
  onToggleSection,
}: {
  group: PermissionGroupView;
  selected: string[];
  onToggle: (key: string, on: boolean) => void;
  onToggleSection: (keys: string[], on: boolean) => void;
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
              onChange={(on: boolean) => onToggleSection(keys, on)}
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
              isDisabled={p.unavailable}
              onChange={(on: boolean) => onToggle(p.key, on)}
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

export function GroupFormPage({ mode }: { mode: "new" | "edit" }) {
  const { name } = useParams();
  const path = mode === "new" ? "/roles/new" : `/roles/${name}`;
  const { data, error: loadError } = useApiQuery<RoleForm>(path);
  const failure = useFailure(loadError, "Failed to load the group");
  // The ticked boxes, or null until one is changed.
  const [ticked, setTicked] = useState<string[] | null>(null);
  const loaded = data?.permissions.selected ?? [];
  const selected = ticked ?? loaded;
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const dirty = form.dirty || !samePermissions(selected, loaded);
  const guard = useUnsavedChanges(dirty);

  useDocumentTitle(mode === "new" ? "Add group" : "Edit group");
  useSaveShortcut(save);

  function toggle(key: string, on: boolean) {
    toggleSection([key], on);
  }

  function toggleSection(keys: string[], on: boolean) {
    setTicked((now) => [...(now ?? loaded).filter((k) => !keys.includes(k)), ...(on ? keys : [])]);
  }

  async function save() {
    if (!data || busy) return;
    const groupName = (form.values["name"] ?? "").trim();
    if (!groupName) {
      failure.show("Name is required.");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      const saved = await form.submit((body) => {
        const group = { ...body, name: groupName, permissions: selected };
        return mode === "new" ? api.post<RoleForm>("/roles", group) : api.put<RoleForm>(`/roles/${name}`, group);
      });
      toast("ok", mode === "new" ? `Group “${saved.label || saved.name}” created` : "Group saved");
      await invalidateApi("/roles", "/users");
      flushSync(() => setTicked(null));
      nav("/settings/groups");
    } catch (err) {
      failure.show(err, "Failed to save the group");
      setBusy(false);
    }
  }

  const title = mode === "new" ? "Add group" : data?.display_name || data?.name || "Edit group";
  const fields = data?.fields ?? [];
  const textFields = useMemo(() => fields.filter((f) => f.name !== "permissions"), [fields]);
  const totalPermissions = (data?.permissions.groups ?? []).reduce((n, g) => n + g.permissions.length, 0);

  const scope: FormScope = { resource: "groups", targets: [{ id: name || "new", label: form.values["name"] || name || "Group" }], data: { ...form.data, permissions: selected }, save };

  return (
    <div>
      <PageHeader
        title={title}
        description="Tick everything this group may reach in the admin. Unticked sections are hidden from its accounts and refused by the API."
        crumbs={[
          { label: "Settings", url: "/settings" },
          { label: "Groups", url: "/settings/groups" },
          { label: mode === "new" ? "New group" : data?.label || data?.name || "…" },
        ]}
      >
        {dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
        {data?.is_built_in && (
          <Chip color="default" variant="soft">Default group</Chip>
        )}
      </PageHeader>

      <FailureBanner failure={failure} />

      {data && (
        <>
          <Card className="max-w-3xl">
            <Card.Header>
              <SectionTitle>
                <span className="flex items-center gap-2">
                  <GroupsIcon className="size-4 text-muted" />
                  Group
                </span>
              </SectionTitle>
            </Card.Header>
            <ScopedForm id="group-form" scope={scope} locked={busy}>
              <Card.Content className="space-y-5">
                {textFields.map((f) => (
                  <Field key={f.name} field={f} form={form} />
                ))}
                {data.is_built_in ? (
                  <MutedText>
                    This group ships with GoTail as a default. Its permissions, its label and its name are yours to change,
                    and a project that has no use for it can delete it — it will not be created again.
                  </MutedText>
                ) : (
                  <MutedText>
                    The name identifies the group in the database and in the accounts that hold it — renaming it carries those
                    accounts over.
                  </MutedText>
                )}
                {data.user_count > 0 && (
                  <MutedText>
                    {data.user_count} account{data.user_count === 1 ? "" : "s"} currently use this group; a saved change applies
                    to them immediately.
                  </MutedText>
                )}
              </Card.Content>
            </ScopedForm>
          </Card>

          <div className="mt-6">
            <h3 className="mb-1 text-base font-semibold">Permissions</h3>
            <Description className="mb-4 block">
              {selected.length} of {totalPermissions} permissions selected.
            </Description>
            <div className="grid gap-4 lg:grid-cols-2">
              {data.permissions.groups.map((g) => (
                <PermissionSection
                  key={g.name}
                  group={g}
                  selected={selected}
                  onToggle={toggle}
                  onToggleSection={toggleSection}
                />
              ))}
            </div>
          </div>
        </>
      )}

      {data && (
        <FormActionBar secondary={<FormActions {...scope} />} hint={dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
          <Button type="submit" form="group-form" isPending={busy}>
            {mode === "new" ? "Create group" : "Save group"}
          </Button>
          <ActionButton to="/settings/groups" variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
