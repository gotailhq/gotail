// The control for one FieldView, the API's description of a form field.

import { memo, useMemo, useRef, type ReactNode } from "react";
import { Description, Input, Label, ListBox, Select, Switch, TextArea, TextField } from "@heroui/react";
import { useFieldValue, type FormState } from "./formstate";
import type { BlockView, FieldView } from "./types";
import { DateControl, NumberControl } from "./lazy-controls";
import { StreamEditor, parseStreamValue, serializeStreamItems, type StreamItem } from "./blocks";
import { MediaChooser, PageChooser, SnippetPicker } from "./blocks/choosers";
import { ReadOnly, RichTextEditor } from "./blocks/richtext";
import { LengthHint } from "./ui";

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

function SnippetSelect({
  label,
  helpText,
  table,
  value,
  onChange,
}: {
  label: ReactNode;
  helpText?: string;
  table: string;
  value: string;
  onChange: (id: string) => void;
}) {
  return (
    <div>
      {label}
      <SnippetPicker table={table} value={Number(value || "0")} onChange={(id) => onChange(String(id))} />
      {helpText && <Description className="mt-1">{helpText}</Description>}
    </div>
  );
}

// On an account form Chrome would fill in the signed-in admin's saved password, and saving
// would set it on the account being edited. It ignores "off" on a password input, but not
// "new-password".
function autoCompleteFor(kind: string): string {
  return kind === "password" ? "new-password" : "off";
}

import { ExtensionFieldEditor, useFieldEditor } from "./extensions";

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
  const room = <LengthHint text={form.values[field.name] ?? ""} max={field.max_length} />;
  const autoComplete = autoCompleteFor(field.kind);
  // The hint goes outside the control: a react-aria Text without a slot throws inside a
  // TextField or a Select.
  const withHint = (control: ReactNode) => (hint ? <div>{control}{hint}</div> : control);

  // An editor that a script registered for this kind.
  const custom = useFieldEditor(field.kind);
  if (custom) {
    return (
      <div role="group" aria-label={field.label}>
        <Label className="block text-sm font-medium">{labelText}</Label>
        <ExtensionFieldEditor
          spec={custom}
          view={field}
          value={form.values[field.name] ?? ""}
          onChange={(v) => set(v as string)}
        />
        {help}
        {hint}
      </div>
    );
  }

  switch (field.kind) {
    case "select": {
      const value = form.values[field.name] ?? field.options?.find((o) => o.selected)?.value ?? "";
      return withHint(
        <Select className="w-full" name={field.name} value={value} placeholder="— Choose —" onChange={(v) => set(String(v ?? ""))}>
          <Label>{labelText}</Label>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {(field.options ?? []).map((o) => (
                <ListBox.Item key={o.value} id={o.value} textValue={o.label}>
                  {o.label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
          {help}
        </Select>
      );
    }
    case "checkbox":
      return (
        <div>
          <Switch isSelected={form.values[field.name] === "1"} onChange={(isOn) => set(isOn ? "1" : "")}>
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
    case "stream": {
      if (field.allowed_blocks && field.allowed_blocks.length > 0) {
        return (
          <div>
            <Label className="block text-sm font-medium">{labelText}</Label>
            <StreamField allowed={field.allowed_blocks} value={form.values[field.name] ?? ""} onChange={set} excludePageId={form.excludePageId} />
            {help}
            {hint}
          </div>
        );
      }
      // No block descriptions (unknown/custom field): fall back to raw JSON.
      return withHint(
        <TextField className="w-full" name={field.name} value={form.values[field.name] ?? ""} onChange={set}>
          <Label>{labelText}</Label>
          <TextArea rows={8} className="font-mono text-xs" />
          <Description>Raw JSON — this field type has no editor description.</Description>
          {help}
        </TextField>
      );
    }
    case "rich_text":
      return (
        <div>
          <Label className="block text-sm font-medium">{labelText}</Label>
          <RichTextEditor html={form.values[field.name] ?? ""} onChange={set} label={field.label} name={field.name} features={field.features} />
          {help}
          {hint}
        </div>
      );
    case "page":
      return (
        <div>
          <Label className="block text-sm font-medium">{labelText}</Label>
          <PageChooser
            value={Number(form.values[field.name] ?? "0") || 0}
            asParent={field.is_parent}
            // 0 is the top level for a parent, and no page for any other field.
            onChange={(id) => set(field.is_parent || id ? String(id) : "")}
          />
          {help}
          {hint}
        </div>
      );
    case "image":
    case "document":
      return (
        <div>
          <Label className="block text-sm font-medium">{labelText}</Label>
          <MediaChooser
            kind={field.kind === "document" ? "document" : "image"}
            value={Number(form.values[field.name] ?? "0")}
            onChange={(id) => set(String(id))}
          />
          {help}
          {hint}
        </div>
      );
    case "snippet":
      return (
        <SnippetSelect
          label={<Label className="block text-sm font-medium">{labelText}</Label>}
          helpText={field.help_text}
          table={field.snippet_table ?? ""}
          value={form.values[field.name] ?? "0"}
          onChange={set}
        />
      );
    case "textarea":
      return withHint(
        <TextField className="w-full" name={field.name} value={form.values[field.name] ?? ""} onChange={set}>
          <Label>{labelText}</Label>
          <TextArea rows={5} />
          {help}
          {room}
        </TextField>
      );
    case "number": {
      const raw = form.values[field.name] ?? "";
      return withHint(
        <NumberControl value={raw} onChange={(n) => set(n == null ? "" : String(n))} min={field.min} max={field.max} step={field.step} label={<Label>{labelText}</Label>} help={help} />
      );
    }
    case "datetime": {
      const mode = field.date_mode ?? "datetime";
      return withHint(<DateControl mode={mode} value={form.values[field.name] ?? ""} onChange={set} label={<Label>{labelText}</Label>} help={help} />);
    }
    case "file":
      // A native input, because HeroUI's TextField does not expose the chosen file.
      return (
        <div>
          <Label className="block text-sm font-medium">{labelText}</Label>
          <input
            type="file"
            className="mt-1 block w-full cursor-pointer text-sm text-muted file:mr-3 file:cursor-pointer file:rounded-lg file:border-0 file:bg-accent-soft file:px-3 file:py-1.5 file:text-sm file:font-medium file:text-accent-soft-foreground hover:file:bg-accent-soft-hover"
            onChange={(e) => set(e.target.files?.[0]?.name ?? "")}
          />
          {help}
          {hint}
        </div>
      );
    default: // text, email, password
      return withHint(
        <TextField
          className="w-full"
          name={field.name}
          type={field.kind === "email" ? "email" : field.kind === "password" ? "password" : "text"}
          value={form.values[field.name] ?? ""}
          onChange={set}
        >
          <Label>{labelText}</Label>
          <Input autoComplete={autoComplete} />
          {help}
          {room}
        </TextField>
      );
  }
}
