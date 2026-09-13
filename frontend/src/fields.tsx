// Client-side renderer for one FieldView (the JSON form description sent by
// the Go API). The control is chosen by `kind`; state lives in the parent
// form (see formstate.ts) and values are submitted as raw strings.
//
// Controls are HeroUI v3 components (heroui.com/docs/react/components):
// TextField/Input for scalar fields, Select/ListBox for choices, Checkbox
// for booleans; block editors live under ./blocks.

import { useMemo, type ReactNode } from "react";
import { Checkbox, Description, Input, Label, ListBox, Select, TextArea, TextField } from "@heroui/react";
import type { FieldView, Option } from "./types";
import { StreamEditor, parseStreamValue, serializeStreamItems } from "./blocks";
import { MediaChooser } from "./blocks/choosers";
import { fetchSnippetRows, useAsync } from "./blocks/chooserdata";
import { RichTextEditor } from "./blocks/richtext";

export type FormState = {
  values: Record<string, string>;
  checked: Record<string, boolean>;
  // True while the form differs from the loaded record (see formstate.ts).
  dirty: boolean;
  setValue: (name: string, value: string) => void;
  setCheckedValue: (name: string, checked: boolean) => void;
  reset: () => void;
};

// Single-select over one fixed snippet type (typed snippet ref fields).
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
  const fetcher = useMemo(() => () => fetchSnippetRows(table), [table]);
  const { data, error } = useAsync(fetcher);
  return (
    <div>
      {label}
      {error ? (
        <p className="mt-1 text-xs text-danger">{error}</p>
      ) : (
        <Select className="w-full" name="snippet" value={value} placeholder="— Choose snippet —" onChange={(v) => onChange(String(v ?? "0"))}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="0" textValue="Choose snippet">
                — Choose snippet —
                <ListBox.ItemIndicator />
              </ListBox.Item>
              {(data ?? []).map((r) => (
                <ListBox.Item key={r.id} id={String(r.id)} textValue={r.label}>
                  {r.label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      )}
      {helpText && <Description className="mt-1">{helpText}</Description>}
    </div>
  );
}

export function Field({
  field,
  form,
  onValueChange,
  optionLabel,
  hint,
}: {
  field: FieldView;
  form: FormState;
  // Notified after every user edit (used for slug autofill, URL previews, …).
  onValueChange?: (name: string, value: string) => void;
  // Overrides how a select option is displayed (e.g. humanized type names).
  optionLabel?: (option: Option) => string;
  // Extra line rendered under the control (independent of the API help text).
  hint?: ReactNode;
}) {
  const set = (value: string) => {
    form.setValue(field.name, value);
    onValueChange?.(field.name, value);
  };

  // The required marker is our own: HeroUI's `isRequired` renders a second
  // asterisk, and Select/stream/chooser kinds cannot carry it at all.
  const labelText = (
    <>
      {field.label}
      {field.required && (
        <>
          <span aria-hidden="true" className="text-danger"> *</span>
          <span className="sr-only"> (required)</span>
        </>
      )}
    </>
  );
  const help = field.help_text ? <Description>{field.help_text}</Description> : null;

  // Hints render *outside* the field control on purpose: HeroUI's TextField and
  // Select publish a react-aria TextContext whose only slots are "description"
  // and "errorMessage", and any RAC Text (which heroUI's Typography is) inside
  // them without a slot prop throws at render time. `Description` is fine
  // because it carries slot="description".
  const withHint = (control: ReactNode) => (hint ? <div>{control}{hint}</div> : control);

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
                <ListBox.Item key={o.value} id={o.value} textValue={optionLabel ? optionLabel(o) : o.label}>
                  {optionLabel ? optionLabel(o) : o.label}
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
          <Checkbox isSelected={!!form.checked[field.name]} onChange={(b) => form.setCheckedValue(field.name, b)}>
            <Checkbox.Content>
              <Checkbox.Control>
                <Checkbox.Indicator />
              </Checkbox.Control>
              {field.label}
            </Checkbox.Content>
          </Checkbox>
          {help}
          {hint}
        </div>
      );
    case "stream": {
      if (field.allowed_blocks && field.allowed_blocks.length > 0) {
        const items = parseStreamValue(form.values[field.name]);
        return (
          <div>
            <Label className="block text-sm font-medium">{labelText}</Label>
            <StreamEditor
              allowed={field.allowed_blocks}
              items={items}
              onChange={(next) => set(serializeStreamItems(next))}
            />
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
          <RichTextEditor html={form.values[field.name] ?? ""} onChange={set} />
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
        </TextField>
      );
    case "number":
      return withHint(
        <TextField className="w-full" name={field.name} type="number" value={form.values[field.name] ?? ""} onChange={set}>
          <Label>{labelText}</Label>
          <Input />
          {help}
        </TextField>
      );
    case "datetime":
      return withHint(
        <TextField className="w-full" name={field.name} type="datetime-local" value={form.values[field.name] ?? ""} onChange={set}>
          <Label>{labelText}</Label>
          <Input />
          {help}
        </TextField>
      );
    case "file":
      // Native file input: the control we need is the File object (we submit
      // its name), which HeroUI's TextField onChange (a string) can't expose.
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
          <Input />
          {help}
        </TextField>
      );
  }
}
