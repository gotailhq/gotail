// Choosing a snippet, or making one.

import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { api } from "../api";
import { PERM, useCan } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { itemsPath, snippetChoice, snippetChoices, snippetRowsPath, useSnippetTypes } from "./chooserdata";
import { EditedPage } from "./page-chooser";
import { type FormScope, FormScopeContext } from "../actions";
import { Field } from "../fields";
import { useWaiting } from "../form-layout";
import { useFormState } from "../formstate";
import { enter, useFailure } from "../hooks";
import { SnippetIcon } from "../icons";
import { useApiQuery } from "../query";
import type { FieldView } from "../types";
import { DialogError, MutedText } from "../ui";

export function SnippetChooser({ value, onChange, table }: { value: number; onChange: (id: number) => void; table: string }) {
  const [open, setOpen] = useState(false);
  const { sel, isGone, mayChoose } = useSelected(value ? itemsPath("snippet", table, [value]) : "", PERM.snippetView, snippetChoice);
  const typeName = useSnippetTypes().find((t) => t.table === table)?.display_name;

  return (
    <div>
      <ChooserCard
        noun="entry"
        choose="Choose"
        icon={<SnippetIcon className="size-5" />}
        title={sel?.title ?? (value ? `Entry #${value}` : "None chosen")}
        isChosen={!!value}
        isGone={isGone}
        mayChoose={mayChoose}
        view={sel ? `/snippets/${table}/${value}` : ""}
        subtitle={typeName}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal open={open} onOpenChange={setOpen} {...useSnippetsToChoose(table)} initialId={value} onPick={onChange} />
    </div>
  );
}

export function useSnippetsToChoose(table: string): Choices {
  const canAdd = useCan()(PERM.snippetCreate);
  const name = useSnippetTypes().find((t) => t.table === table)?.display_name ?? "Entries";
  return {
    noun: "entry",
    nouns: "entries",
    of: inSentence(name),
    list: {
      path: (q, page) => snippetRowsPath(table, q, page),
      items: (d: any) => snippetChoices(d),
    },
    create: canAdd
      ? {
          heading: `New entry in ${name}`,
          render: (formId, onCreated, onBusy, searched, onEdit) => <SnippetCreatePanel formId={formId} table={table} searched={searched} onCreated={onCreated} onBusy={onBusy} onEdit={onEdit} />,
        }
      : undefined,
  };
}

// inSentence writes "Blog Posts" as "blog posts", and "FAQs" as it is.
export const inSentence = (name: string) => name.replace(/(?<!\p{L})\p{Lu}\p{Ll}*(?!\p{L})/gu, (word) => word.toLowerCase());

// start has values that are known already, by the names of the fields. searched is for the first one that takes a text. onEdit also hears
// of what nobody types: a text that is pasted, or a picture that is chosen.
export function SnippetCreatePanel({ formId, table, start, searched, onCreated, onBusy, onEdit }: { formId: string; table: string; start?: Record<string, string>; searched?: string; onCreated: (id: number) => void; onBusy: (isBusy: boolean) => void; onEdit: () => void }) {
  const [busy, setBusy] = useState(false);
  useEffect(() => onBusy(busy), [busy]);
  const { data, error } = useApiQuery<{ type_name: string; fields: FieldView[] }>(
    `/snippets/${table}/new`,
    { staleTime: 5 * 60_000 }
  );
  const fields = useMemo(() => {
    const first = searched && data?.fields.find((f) => f.kind === "text")?.name;
    const known = first ? { [first]: searched } : start;
    return data?.fields.map((f) => (known?.[f.name] === undefined ? f : { ...f, value: known[f.name] }));
  }, [data]);
  const form = useFormState(fields ?? []);
  useEffect(() => void (form.dirty && onEdit()), [form.dirty]);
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
      className="space-y-4"
    >
      {failure.message && <DialogError className="text-xs">{failure.message}</DialogError>}
      <p role="status" className={waiting ? "text-sm text-muted" : "sr-only"}>
        {waiting}
      </p>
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
    </form>
  );
}
