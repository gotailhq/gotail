// Choosing a snippet, or making one.

import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { ScrollShadow, Select } from "@heroui/react";
import { api } from "../api";
import { PERM, useCan } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { snippetChoice, snippetChoices, snippetItemPath, snippetRowsPath, useSnippetTypes } from "./chooserdata";
import { EditedPage } from "./page-chooser";
import { type FormScope, FormScopeContext } from "../actions";
import { Field } from "../fields";
import { SelectList, useWaiting } from "../form-layout";
import { useFormState } from "../formstate";
import { enter, useFailure } from "../hooks";
import { SnippetIcon } from "../icons";
import { useApiQuery } from "../query";
import type { FieldView } from "../types";
import { DialogError, MutedText } from "../ui";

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

  const { sel, isGone, mayChoose } = useSelected(value.id && value.type ? snippetItemPath(value.type, value.id) : "", PERM.snippetView, snippetChoice);

  const allTypes = useSnippetTypes();
  const offered = allTypes.filter((t) => !types?.length || types.includes(t.table));

  const typeName = allTypes.find((t) => t.table === value.type)?.display_name;

  return (
    <div>
      <ChooserCard
        noun="snippet"
        icon={<SnippetIcon className="size-5" />}
        title={sel?.title ?? (value.id ? `Snippet #${value.id}` : "No snippet chosen")}
        isChosen={!!value.type && !!value.id}
        isGone={isGone}
        mayChoose={mayChoose}
        view={sel ? `/snippets/${value.type}/${value.id}` : ""}
        subtitle={typeName}
        onOpen={() => setOpen(true)}
        onClear={wanted && value.id ? () => onChange(wanted, 0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        {...useSnippetsToChoose(type)}
        initialId={type === value.type ? value.id : 0}
        toolbar={
          only ? undefined : (
            <Select aria-label="Snippet type" className="w-full" name="snippet-type" value={type || "__none__"} placeholder="— Choose snippet type —" onChange={(v) => setType(v === "__none__" ? "" : String(v ?? ""))}>
              <SelectList options={[{ value: "__none__", label: "— Choose snippet type —" }, ...offered.map((t) => ({ value: t.table, label: t.display_name }))]} />
            </Select>
          )
        }
        onPick={(id) => onChange(type, id)}
      />
    </div>
  );
}

export function useSnippetsToChoose(type: string): Choices {
  const canAdd = useCan()(PERM.snippetCreate);
  return {
    noun: "snippet",
    list: {
      path: (q, page) => (type ? snippetRowsPath(type, q, page) : ""),
      items: (d: any) => snippetChoices(d),
    },
    create:
      type && canAdd
        ? {
            label: "Add snippet",
            render: (formId, onCreated, onBusy) => <SnippetCreatePanel formId={formId} table={type} onCreated={onCreated} onBusy={onBusy} />,
          }
        : undefined,
    emptyHint: <span className="mt-1 block">{type ? "No snippets of this type yet." : "Pick a snippet type above."}</span>,
  };
}

// start has values that are known already, by the names of the fields.
export function SnippetCreatePanel({ formId, table, start, onCreated, onBusy }: { formId: string; table: string; start?: Record<string, string>; onCreated: (id: number) => void; onBusy: (isBusy: boolean) => void }) {
  const [busy, setBusy] = useState(false);
  useEffect(() => onBusy(busy), [busy]);
  const { data, error } = useApiQuery<{ type_name: string; fields: FieldView[] }>(
    `/snippets/${table}/new`,
    { staleTime: 5 * 60_000 }
  );
  const fields = useMemo(() => data?.fields.map((f) => (start?.[f.name] === undefined ? f : { ...f, value: start[f.name] })), [data]);
  const form = useFormState(fields ?? []);
  const failure = useFailure(error, "Failed to load the form");
  const waiting = useWaiting(form);
  const box = useRef<HTMLFormElement>(null);
  const { above } = useContext(EditedPage);
  const aside = useMemo(() => ({ id: 0, above }), [above]); // a snippet may point at the page that it is made for
  useEffect(() => {
    if (data) enter(box.current); // the button that has opened the form is gone
  }, [data]);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    failure.clear();
    try {
      const res = await form.submit((body) => api.post<{ id: number }>(`/snippets/${table}`, body));
      onCreated(res.id);
    } catch (err) {
      failure.show(err, "Failed to save");
      setBusy(false);
    }
  }

  const scope: FormScope = { resource: "snippets", form, read: () => ({ targets: [{ id: "new", label: "New entry", type: table }], data: { ...form.values } }), save };

  return (
    <form
      ref={box}
      id={formId}
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        e.stopPropagation(); // or React also submits the form the chooser is in
        void save();
      }}
      className="space-y-3"
    >
      {failure.message && <DialogError className="text-xs">{failure.message}</DialogError>}
      <p role="status" className={waiting ? "text-sm text-muted" : "sr-only"}>
        {waiting}
      </p>
      <ScrollShadow.Root className="max-h-90 low:max-h-none space-y-3 pr-1">
        {data ? (
          <FormScopeContext.Provider value={scope}>
            <EditedPage.Provider value={aside}>
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} refusal={failure.of(f.name)} />
              ))}
            </EditedPage.Provider>
          </FormScopeContext.Provider>
        ) : (
          <MutedText>Loading the form…</MutedText>
        )}
      </ScrollShadow.Root>
    </form>
  );
}
