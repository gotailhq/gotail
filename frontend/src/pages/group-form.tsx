import { useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Checkbox, Chip, Description } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import { invalidateApi, useApiQuery } from "../query";
import type { PermissionGroupView, RoleForm } from "../types";
import {
  ActionButton,
  ErrorBanner,
  FormActionBar,
  MutedText,
  PageHeader,
  SectionTitle,
  UnsavedChangesDialog,
} from "../ui";
import { FormActions } from "../extension-actions";
import { GroupsIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";

// One section of the permission matrix: a card with a checkbox per permission.
// Ticking nothing in a section means the group never reaches that part of the
// admin.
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

// samePermissions compares two permission selections without caring about the
// order the boxes were ticked in.
function samePermissions(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  const have = new Set(a);
  return b.every((k) => have.has(k));
}

// One group: its name, its label and description, and the matrix of admin
// sections it may reach. The matrix is submitted with the form, so saving is a
// single request.
export function GroupFormPage({ mode }: { mode: "new" | "edit" }) {
  const { name } = useParams();
  // The group is part of the path — and the permission catalog travels with its
  // answer, so one query serves both (see query.tsx).
  const path = mode === "new" ? "/roles/new" : `/roles/${name}`;
  const { data } = useApiQuery<RoleForm>(path);
  const [selected, setSelected] = useState<string[]>([]);
  // The matrix as it was loaded, so a tick counts as an unsaved edit just like
  // a typed field does.
  const [loaded, setLoaded] = useState<string[]>([]);
  // The path of the current query and whether its answer has seeded the boxes.
  // The record at the head of this query seeds the matrix once, and a later
  // revalidation of the same record must not undo ticks that have not been
  // saved yet.
  const flag = useRef(path);
  const seeded = useRef(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const dirty = form.dirty || !samePermissions(selected, loaded);
  const guard = useUnsavedChanges(dirty);

  useDocumentTitle(mode === "new" ? "Add group" : "Edit group");
  useSaveShortcut(save);

  if (path !== flag.current) {
    // A different group is a different query: start its own matrix.
    flag.current = path;
    seeded.current = false;
  }
  if (data && !seeded.current) {
    seeded.current = true;
    const current = data.permissions.selected ?? [];
    setSelected(current);
    setLoaded(current);
  }

  function toggle(key: string, on: boolean) {
    setSelected((s) => (on ? (s.includes(key) ? s : [...s, key]) : s.filter((k) => k !== key)));
  }

  function toggleSection(keys: string[], on: boolean) {
    setSelected((s) => (on ? [...s.filter((k) => !keys.includes(k)), ...keys] : s.filter((k) => !keys.includes(k))));
  }

  async function save() {
    if (!data || busy) return;
    const groupName = (form.values["name"] ?? "").trim();
    if (!groupName) {
      setError("Name is required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const payload = { ...formPayload(textFields, form), name: groupName, permissions: selected };
      const saved =
        mode === "new"
          ? await api.post<RoleForm>("/roles", payload)
          : await api.put<RoleForm>(`/roles/${name}`, payload);
      toast("ok", mode === "new" ? `Group “${saved.label || saved.name}” created` : "Group saved");
      form.reset();
      // The ticked matrix is the new baseline: nothing is unsaved any more.
      setLoaded(selected);
      guard.allow();
      // The groups list and every account form that offers the group as a
      // choice are now out of date.
      await invalidateApi("/roles", "/users");
      nav("/settings/groups");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the group");
      setBusy(false);
    }
  }

  const title = mode === "new" ? "Add group" : data?.display_name || data?.name || "Edit group";
  // The permission matrix travels with the form description but is rendered
  // below (checkboxes grouped by admin section), never as a generic field. The
  // filtered list is memoized on the description itself: the form hook compares
  // that slice by reference and must not see a new one on every render.
  const fields = data?.fields ?? [];
  const textFields = useMemo(() => fields.filter((f) => f.name !== "permissions"), [fields]);
  const totalPermissions = (data?.permissions.groups ?? []).reduce((n, g) => n + g.permissions.length, 0);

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

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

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
            <form
              id="group-form"
              onSubmit={(e) => {
                e.preventDefault();
                void save();
              }}
            >
              <Card.Content className="space-y-5">
                {textFields.map((f) => (
                  <Field key={f.name} field={f} form={form} />
                ))}
                {data.is_built_in ? (
                  <MutedText>
                    This group ships with goTail as a default. Its permissions, its label and its name are yours to change,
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
            </form>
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
        <FormActionBar secondary={<FormActions resource="groups" targets={[{ id: name || "new", label: form.values["name"] || name || "Group" }]} data={form.values} save={save} />} hint={dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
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
