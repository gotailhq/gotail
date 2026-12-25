// The control for one FieldView, the API's description of a form field.

import { memo, useMemo, useRef, type ReactNode } from "react";
import { Description, Input, Label, Select, Switch, TextArea, TextField } from "@heroui/react";
import { useFieldValue, type FormState } from "./formstate";
import type { BlockView, FieldView } from "./types";
import { DateControl, NumberControl } from "./lazy-controls";
import { MediaChooser } from "./blocks/media-chooser";
import { PageChooser } from "./blocks/page-chooser";
import { SnippetChooser } from "./blocks/snippet-chooser";
import { StreamEditor } from "./blocks/stream-editor";
import { ReadOnly, RichTextEditor } from "./blocks/richtext";
import { parseStreamValue, serializeStreamItems, type StreamItem } from "./blocks/streamfield";
import { ExtensionEditor, useFieldEditor } from "./extension-hosts";
import { LengthHint, SelectList } from "./form-layout";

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

// Field is drawn again for its own value only, and not for every key in another field.
export const Field = memo(function Field(props: FieldProps) {
  const { field, form } = props;
  useFieldValue(form, field.name);
  if (!form.readOnly) return <FieldControl {...props} />;
  return (
    <ReadOnly.Provider value={true}>
      <fieldset disabled className="min-w-0">
        <FieldControl {...props} />
      </fieldset>
    </ReadOnly.Provider>
  );
});

// StreamField does not parse again what its own editor has sent.
function StreamField({ value, onChange, ...props }: { allowed: BlockView[]; value: string; onChange: (value: string) => void; excludePageId?: number }) {
  const sent = useRef({ value: "", items: [] as StreamItem[] });
  const items = useMemo(() => (sent.current.value === value ? sent.current.items : parseStreamValue(value)), [value]);
  const send = (items: StreamItem[]) => {
    sent.current = { value: serializeStreamItems(items), items };
    onChange(sent.current.value);
  };
  return <StreamEditor {...props} items={items} onChange={send} />;
}

type FieldProps = {
  field: FieldView;
  form: FormState;
  // Called after an edit.
  onValueChange?: (name: string, value: string) => void;
  hint?: ReactNode;
};

function FieldControl({ field, form, onValueChange, hint }: FieldProps) {
  const value = form.values[field.name] ?? "";
  const set = (value: string) => {
    form.setValue(field.name, value);
    onValueChange?.(field.name, value);
  };

  // HeroUI's isRequired would add an asterisk of its own.
  const labelText = (
    <>
      {field.label}
      {field.required && (
        <>
          <span aria-hidden="true" className="text-danger-soft-foreground"> *</span>
          <span className="sr-only"> (required)</span>
        </>
      )}
    </>
  );
  const help = field.help_text ? <Description>{field.help_text}</Description> : null;
  const room = <LengthHint text={value} max={field.max_length} />;
  // The hint goes outside the control: a react-aria Text without a slot throws inside a
  // TextField or a Select.
  const withHint = (control: ReactNode) => (hint ? <div>{control}{hint}</div> : control);
  // For a control that has no label of its own.
  const labelled = (control: ReactNode) => (
    <div>
      <Label className="block text-sm font-medium">{labelText}</Label>
      {control}
      {help}
      {hint}
    </div>
  );

  // An editor that a script registered for this kind.
  const custom = useFieldEditor(field.kind);
  if (custom) {
    return (
      <div role="group" aria-label={field.label}>
        <Label className="block text-sm font-medium">{labelText}</Label>
        <ExtensionEditor spec={custom} view={field} value={value} onChange={set} />
        {help}
        {hint}
      </div>
    );
  }

  switch (field.kind) {
    case "select":
      return withHint(
        <Select className="w-full" name={field.name} value={value} placeholder="— Choose —" onChange={(v) => set(String(v ?? ""))}>
          <Label>{labelText}</Label>
          <SelectList options={field.options ?? []} />
          {help}
        </Select>
      );
    case "checkbox":
      return (
        <div>
          <Switch isSelected={value === "1"} onChange={(isOn) => set(isOn ? "1" : "")}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              {field.label}
            </Switch.Content>
          </Switch>
          {help}
          {hint}
        </div>
      );
    case "stream":
      if (field.allowed_blocks?.length) {
        return labelled(<StreamField allowed={field.allowed_blocks} value={value} onChange={set} excludePageId={form.excludePageId} />);
      }
      // No block descriptions (unknown/custom field): fall back to raw JSON.
      return withHint(
        <TextField className="w-full" name={field.name} value={value} onChange={set}>
          <Label>{labelText}</Label>
          <TextArea rows={8} className="font-mono text-xs" />
          <Description>Raw JSON — this field type has no editor description.</Description>
          {help}
        </TextField>
      );
    case "rich_text":
      return labelled(<RichTextEditor html={value} onChange={set} label={field.label} name={field.name} features={field.features} />);
    case "page":
      // 0 is the top level for a parent, and no page for any other field.
      return labelled(<PageChooser value={Number(value) || 0} asParent={field.is_parent} onChange={(id) => set(field.is_parent || id ? String(id) : "")} />);
    case "image":
    case "document":
      return labelled(<MediaChooser kind={field.kind} value={Number(value)} onChange={(id) => set(String(id))} />);
    case "snippet": {
      const type = field.snippet_table ?? "";
      return labelled(<SnippetChooser value={{ type, id: Number(value) }} types={[type]} onChange={(_, id) => set(String(id))} />);
    }
    case "textarea":
      return withHint(
        <TextField className="w-full" name={field.name} value={value} onChange={set}>
          <Label>{labelText}</Label>
          <TextArea rows={5} />
          {help}
          {room}
        </TextField>
      );
    case "number":
      return withHint(
        <NumberControl value={value} onChange={(n) => set(n == null ? "" : String(n))} min={field.min} max={field.max} step={field.step} label={<Label>{labelText}</Label>} help={help} />
      );
    case "datetime":
      return withHint(<DateControl mode={field.date_mode ?? "datetime"} value={value} onChange={set} label={<Label>{labelText}</Label>} help={help} />);
    case "file":
      // A native input, because HeroUI's TextField does not expose the chosen file.
      return labelled(
        <input
          type="file"
          className="mt-1 block w-full cursor-pointer text-sm text-muted file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-accent-soft file:px-3 file:py-1.5 file:text-sm file:font-medium file:text-accent-soft-foreground hover:file:bg-accent-soft-hover"
          onChange={(e) => set(e.target.files?.[0]?.name ?? "")}
        />
      );
    default: // text, email, password
      return withHint(
        <TextField className="w-full" name={field.name} type={field.kind === "email" || field.kind === "password" ? field.kind : "text"} value={value} onChange={set}>
          <Label>{labelText}</Label>
          {/* On an account form Chrome would fill in the signed-in admin's saved password, and saving would set it
              on the account being edited. It ignores "off" on a password input, but not "new-password". */}
          <Input autoComplete={field.kind === "password" ? "new-password" : "off"} />
          {help}
          {room}
        </TextField>
      );
  }
}
