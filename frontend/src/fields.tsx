// The control for one FieldView, the API's description of a form field.

import { memo, useId, useMemo, useRef, type ReactNode } from "react";
import { Description, Label, Select } from "@heroui/react";
import { ApiError } from "./api";
import { andList } from "./format";
import { useFieldValue, type FormState } from "./formstate";
import type { BlockView, FieldView } from "./types";
import { MediaChooser } from "./blocks/media-chooser";
import { PageChooser } from "./blocks/page-chooser";
import { RefList } from "./blocks/ref-list";
import { SnippetChooser } from "./blocks/snippet-chooser";
import { Refusal, StreamEditor } from "./blocks/stream-editor";
import { ReadOnly, RichTextEditor } from "./blocks/richtext";
import { parseStreamValue, serializeStreamItems, type StreamItem } from "./blocks/streamfield";
import { ExtensionEditor, useFieldEditor } from "./extension-hosts";
import { FieldName, SelectList, Ticks } from "./form-layout";
import { ZoneControl } from "./lazy-controls";
import { ValueControl } from "./value-control";

export type FieldSection = { title: string; fields: FieldView[] };

// fieldSections groups consecutive fields under the same panel heading.
export function fieldSections(fields: FieldView[]): FieldSection[] {
  const out: FieldSection[] = [];
  for (const f of fields) {
    const last = out[out.length - 1];
    if (last && last.title === (f.group ?? "")) {
      last.fields.push(f);
    } else {
      out.push({ title: f.group ?? "", fields: [f] });
    }
  }
  return out;
}

// refuseEmpty throws, as the server does, when one of these fields is empty.
export function refuseEmpty(fields: FieldView[], values: Record<string, string>, names: string[]) {
  const empty = fields.filter((f) => names.includes(f.name) && !values[f.name]?.trim());
  if (empty.length === 0) return;
  const [first, ...more] = empty.map((f) => f.label);
  const labels = andList([first, ...more.map((label) => label.toLowerCase())]);
  throw new ApiError(400, `${labels} ${more.length > 0 ? "are" : "is"} required.`, empty.map((f) => f.name));
}

// Each answer of the server has new objects for its fields, also when nothing has changed: usePoll asks again and again.
const isSame = (was: FieldProps, is: FieldProps) =>
  (Object.keys(is) as (keyof FieldProps)[]).every((prop) => was[prop] === is[prop] || (prop === "field" && JSON.stringify(was.field) === JSON.stringify(is.field)));

// Field is drawn again for its own value only, and not for every key in another field.
export const Field = memo(function Field({ refusal: refused = "", ...props }: FieldProps) {
  const { field, form } = props;
  const value = useFieldValue(form, field.name);
  const about = useRef({ refused, value }); // a refusal counts only for what was in the field then
  if (about.current.refused !== refused) about.current = { refused, value };
  const refusal = about.current.value === value ? refused : "";
  if (!form.readOnly)
    return (
      // In a list of blocks it is the one that was refused.
      <div data-field={field.kind === "stream" ? undefined : field.name}>
        <FieldControl {...props} refusal={refusal} />
      </div>
    );
  return (
    <ReadOnly.Provider value={true}>
      <fieldset disabled className="min-w-0">
        <FieldControl {...props} refusal={refusal} />
      </fieldset>
    </ReadOnly.Provider>
  );
}, isSame);

// StreamField does not parse again what its own editor has sent.
function StreamField({ name, why = "", value, onChange, allowed, ...props }: { name: string; why?: string; label: string; allowed: BlockView[]; value: string; onChange: (value: string) => void }) {
  const sent = useRef({ value: "", items: [] as StreamItem[] });
  const items = useMemo(() => (sent.current.value === value ? sent.current.items : parseStreamValue(value)), [value]);
  const send = (items: StreamItem[]) => {
    sent.current = { value: serializeStreamItems(items), items };
    onChange(sent.current.value);
  };
  const views = useMemo(() => allowed, [JSON.stringify(allowed)]); // or a save would draw every block again
  const refusal = useMemo(() => ({ field: name, why }), [name, why]);
  return (
    <Refusal value={refusal}>
      <StreamEditor {...props} allowed={views} items={items} onChange={send} />
    </Refusal>
  );
}

type FieldProps = {
  field: FieldView;
  form: FormState;
  // Called after an edit.
  onValueChange?: (name: string, value: string) => void;
  hint?: ReactNode;
  refusal?: string; // why the server has refused it
};

function FieldControl({ field, form, onValueChange, hint, refusal }: FieldProps) {
  const value = form.values[field.name] ?? "";
  const set = (value: string) => {
    form.setValue(field.name, value);
    onValueChange?.(field.name, value);
  };

  const labelText = <FieldName of={field} />;
  // A control looks for its description only once, so it is there in any case. HeroUI hides a "description" when something is
  // wrong.
  const help = (
    <Description data-slot="help" className={refusal || field.help_text ? "" : "sr-only"}>
      {refusal && <span className="block text-danger-soft-foreground">{refusal} </span>}
      {field.help_text}
    </Description>
  );
  const isInvalid = !!refusal;
  // The hint goes outside the control: a react-aria Text without a slot throws inside a
  // TextField or a Select.
  const withHint = (control: ReactNode) => (hint ? <div>{control}{hint}</div> : control);
  // For a control that has no label of its own. A screen reader would say "Choose image", and not for what.
  const id = useId();
  const labelled = (control: ReactNode) => (
    <div role="group" aria-labelledby={`${id}-name`} aria-describedby={`${id}-help`} data-refused={isInvalid || undefined}>
      <Label id={`${id}-name`} elementType="span" isInvalid={isInvalid} className="block text-sm font-medium">
        {labelText}
      </Label>
      {control}
      <div id={`${id}-help`}>{help}</div>
      {hint}
    </div>
  );

  // An editor that a script registered for this kind.
  const custom = useFieldEditor(field.kind);
  if (custom) return labelled(<ExtensionEditor spec={custom} view={field} value={value} onChange={set} />);

  switch (field.kind) {
    case "select":
      return withHint(
        <Select className="w-full" name={field.name} value={value} placeholder="— Choose —" isInvalid={isInvalid} validationBehavior="aria" onChange={(v) => set(String(v ?? ""))}>
          <Label>{labelText}</Label>
          <SelectList options={field.options ?? []} />
          {help}
        </Select>
      );
    case "multi_choice":
      return labelled(<Ticks options={field.options ?? []} limits={field} values={value ? JSON.parse(value) : []} onChange={(values) => set(JSON.stringify(values))} />);
    case "list":
      return labelled(
        <RefList
          of={field.of ?? ""}
          ids={value ? JSON.parse(value).map(Number) : []}
          onChange={(ids) => set(JSON.stringify(ids.map(String)))}
          label={field.label}
          limits={field}
          formats={field.formats}
          types={field.page_types}
          table={field.snippet_table}
          tagBy={field.tag_by}
        />
      );
    case "checkbox":
      return withHint(<ValueControl kind="checkbox" value={value === "1"} onChange={(isOn) => set(isOn ? "1" : "")} label={field.label} help={help} />);
    case "stream":
      return labelled(<StreamField name={field.name} why={refusal} label={field.label} allowed={field.allowed_blocks ?? []} value={value} onChange={set} />);
    case "rich_text":
      return labelled(<RichTextEditor html={value} onChange={set} label={field.label} name={field.name} features={field.features} />);
    case "page":
      // 0 is the top level for a parent, and no page for any other field.
      return labelled(
        <PageChooser
          value={Number(value) || 0}
          asParent={field.is_parent}
          types={field.page_types}
          liveOnly={field.live_only}
          onChange={(id) => set(field.is_parent || id ? String(id) : "")}
        />
      );
    case "image":
    case "document":
      return labelled(<MediaChooser kind={field.kind} value={Number(value)} formats={field.formats} onChange={(id) => set(String(id))} />);
    case "snippet": {
      const type = field.snippet_table ?? "";
      return labelled(<SnippetChooser value={{ type, id: Number(value) }} types={[type]} onChange={(_, id) => set(String(id))} />);
    }
    case "number":
      return withHint(<ValueControl kind="number" value={value} onChange={(n) => set(n == null ? "" : String(n))} limits={field} label={labelText} help={help} isInvalid={isInvalid} />);
    case "datetime":
      return withHint(<ValueControl kind={field.date_mode ?? "datetime"} value={value} onChange={set} label={labelText} help={help} isInvalid={isInvalid} />);
    case "timezone":
      return withHint(<ZoneControl value={value} onChange={set} label={<Label>{labelText}</Label>} />);
    case "file":
      // A native input, because HeroUI's TextField does not expose the chosen file.
      return labelled(
        <input
          type="file"
          aria-label={field.label}
          className="mt-1 block w-full cursor-pointer text-sm text-muted file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-accent-soft file:px-3 file:py-1.5 file:text-sm file:font-medium file:text-accent-soft-foreground hover:file:bg-accent-soft-hover"
          onChange={(e) => set(e.target.files?.[0]?.name ?? "")}
        />
      );
    default: // text, textarea, email, password
      return withHint(<ValueControl kind={field.kind} name={field.name} value={value} onChange={set} limits={field} label={labelText} help={help} isInvalid={isInvalid} />);
  }
}
