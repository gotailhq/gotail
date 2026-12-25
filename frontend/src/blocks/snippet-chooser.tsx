// Choosing a snippet, or making one.

import { useEffect, useState } from "react";
import { ScrollShadow, Select } from "@heroui/react";
import { api, ApiError } from "../api";
import { PERM, useCan } from "../auth";
import { ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { snippetChoice, snippetChoices, snippetItemPath, snippetRowsPath, useSnippetTypes } from "./chooserdata";
import { type FormScope, FormScopeContext } from "../actions";
import { Field } from "../fields";
import { SelectList } from "../form-layout";
import { useFormState } from "../formstate";
import { SnippetIcon } from "../icons";
import { useApiQuery } from "../query";
import type { FieldView } from "../types";
import { MutedText } from "../ui";

export function SnippetChooser({
  value,
  onChange,
  types,
}: {
  value: { type: string; id: number };
  onChange: (type: string, id: number) => void;
  types?: string[];
}) {
  // For one type only (a field, or Go: RegisterSnippetChooser) there is no type picker.
  const only = types?.length === 1 ? types[0] : undefined;
  const wanted = only ?? value.type;
  const [open, setOpen] = useState(false);
  const [type, setType] = useState(wanted);
  useEffect(() => {
    if (open) setType(wanted);
  }, [open]);

  const { sel, isGone } = useSelected(value.id && value.type ? snippetItemPath(value.type, value.id) : "", PERM.snippetView, snippetChoice);

  const allTypes = useSnippetTypes();
  const offered = allTypes.filter((t) => !types?.length || types.includes(t.table));
  const canAdd = useCan()(PERM.snippetCreate);

  const typeName = allTypes.find((t) => t.table === value.type)?.display_name;

  return (
    <div>
      <ChooserCard
        icon={<SnippetIcon className="size-5" />}
        title={sel?.label ?? (value.id ? `Snippet #${value.id}` : "No snippet chosen")}
        gone={isGone ? "snippet" : undefined}
        subtitle={typeName}
        actionLabel={value.type && value.id ? "Change snippet" : "Choose snippet"}
        onOpen={() => setOpen(true)}
        onClear={wanted && value.id ? () => onChange(wanted, 0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="snippet"
        list={{
          path: (q, page) => (type ? snippetRowsPath(type, q, page) : ""),
          items: snippetChoices,
        }}
        initialId={type === value.type ? value.id : 0}
        toolbar={
          only ? undefined : (
            <Select className="w-full" name="snippet-type" value={type || "__none__"} placeholder="— Choose snippet type —" onChange={(v) => setType(v === "__none__" ? "" : String(v ?? ""))}>
              <SelectList options={[{ value: "__none__", label: "— Choose snippet type —" }, ...offered.map((t) => ({ value: t.table, label: t.display_name }))]} />
            </Select>
          )
        }
        create={
          type && canAdd
            ? {
                label: "Add snippet",
                render: (formId, onCreated) => <SnippetCreatePanel formId={formId} table={type} onCreated={onCreated} />,
              }
            : undefined
        }
        emptyHint={<span className="mt-1 block">{type ? "No snippets of this type yet." : "Pick a snippet type above."}</span>}
        onPick={(id) => onChange(type, id)}
      />
    </div>
  );
}

function SnippetCreatePanel({ formId, table, onCreated }: { formId: string; table: string; onCreated: (id: number) => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const { data, error: loadError } = useApiQuery<{ type_name: string; fields: FieldView[] }>(
    `/snippets/${table}/new`,
    { staleTime: 5 * 60_000 }
  );
  const form = useFormState(data?.fields ?? []);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await form.submit((body) => api.post<{ id: number }>(`/snippets/${table}`, body));
      onCreated(res.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save");
      setBusy(false);
    }
  }

  const scope: FormScope = { resource: "snippets", form, read: () => ({ targets: [{ id: "new", label: "New entry", type: table }], data: { ...form.values } }), save };

  return (
    <form
      id={formId}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        e.stopPropagation(); // or React also submits the form the chooser is in
        void save();
      }}
      className="space-y-3"
    >
      {failed && <p className="text-xs text-danger-soft-foreground">{failed}</p>}
      <ScrollShadow.Root className="max-h-90 space-y-3 pr-1">
        {data ? (
          <FormScopeContext.Provider value={scope}>
            {data.fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
          </FormScopeContext.Provider>
        ) : (
          <MutedText>Loading the form…</MutedText>
        )}
      </ScrollShadow.Root>
    </form>
  );
}
