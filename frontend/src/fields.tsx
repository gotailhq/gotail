// Client-side renderer for one FieldView (the JSON form description sent by
// the Go API). The control is chosen by `kind`; state lives in the parent
// form (see formstate.ts) and values are submitted as raw strings.
//
// Controls are HeroUI v3 components (heroui.com/docs/react/components):
// TextField/Input for scalar fields, Select/ListBox for choices, Switch for
// booleans, NumberField for numbers, DatePicker/TimeField for time fields;
// block editors live under ./blocks.

import { type ReactNode } from "react";
import { Description, Input, Label, ListBox, Select, Switch, TextArea, TextField } from "@heroui/react";
import type { FieldView, Option } from "./types";
import { DateControl, NumberControl } from "./lazy-controls";
import { StreamEditor, parseStreamValue, serializeStreamItems } from "./blocks";
import { MediaChooser, PageChooser, SnippetPicker } from "./blocks/choosers";
import { RichTextEditor } from "./blocks/richtext";

export type FormState = {
  values: Record<string, string>;
  checked: Record<string, boolean>;
  // True while the form differs from the loaded record (see formstate.ts).
  dirty: boolean;
  setValue: (name: string, value: string) => void;
  setCheckedValue: (name: string, checked: boolean) => void;
  reset: () => void;
  // The record this form edits, when it is a page: a block's page chooser keeps
  // it out of the picker, because a page pointing at itself is a loop and, on
  // the page an editor is looking at, an easy mistake (see formstate.ts).
  excludePageId?: number;
};

// FieldSection is one panel of a form: a heading, and the fields under it.
export type FieldSection = { title: string; fields: FieldView[] };

// fieldSections groups consecutive fields by panel heading (FieldView.group); an
// empty title renders the fields without a heading. Panels are sections rather
// than tabs — a snippet's EditFields and a page type's EditFields both land
// here — so the snippet form and the page editor lay their fields out with this
// one function.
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

// Typed snippet ref field: the same card + modal picker as the streamfield
// snippet_chooser, scoped to one fixed snippet type.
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

// autoCompleteFor keeps the browser from filling a field with what it saved for
// this admin.
//
// On the account screens a password field means "the new password for the
// account being edited" (blank = leave it alone), but Chrome reads an email
// field next to a password field as a sign-in form and fills the signed-in
// admin's own saved password — which a later save would then store on that
// account. It ignores autocomplete="off" on password inputs, while
// "new-password" is the value it honours for "this is not a login credential";
// the address beside it is marked off for the same reason.
//
// The login and first-run screens say what they are instead ("username",
// "current-password"), so the browser may fill them as usual.
function autoCompleteFor(kind: string): string {
  return kind === "password" ? "new-password" : "off";
}

import { ExtensionFieldEditor, useFieldEditor } from "./extensions";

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
  const autoComplete = autoCompleteFor(field.kind);
  // Hints render *outside* the field control on purpose: HeroUI's TextField and
  // Select publish a react-aria TextContext whose only slots are "description"
  // and "errorMessage", and any RAC Text (which heroUI's Typography is) inside
  // them without a slot prop throws at render time. `Description` is fine
  // because it carries slot="description".
  const withHint = (control: ReactNode) => (hint ? <div>{control}{hint}</div> : control);

  // A script's own editor for this field kind, when one registered it: a
  // project's field type otherwise renders as the plain input the switch falls
  // back to.
  const custom = useFieldEditor(field.kind);
  if (custom) {
    return withHint(
      <ExtensionFieldEditor
        spec={custom}
        view={field}
        value={form.values[field.name] ?? ""}
        onChange={(v) => set(v as string)}
      />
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
          <Switch isSelected={!!form.checked[field.name]} onChange={(b) => form.setCheckedValue(field.name, b)}>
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
        const items = parseStreamValue(form.values[field.name]);
        return (
          <div>
            <Label className="block text-sm font-medium">{labelText}</Label>
            <StreamEditor
              allowed={field.allowed_blocks}
              items={items}
              onChange={(next) => set(serializeStreamItems(next))}
              excludePageId={form.excludePageId}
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
          <RichTextEditor html={form.values[field.name] ?? ""} onChange={set} name={field.name} />
          {help}
          {hint}
        </div>
      );
    case "page":
      // A page chooser rather than a select of every page: it searches and pages
      // through the tree, so a site with hundreds of pages stays usable. The
      // id travels as a string like every other form value; no page is "".
      return (
        <div>
          <Label className="block text-sm font-medium">{labelText}</Label>
          <PageChooser
            value={Number(form.values[field.name] ?? "0") || 0}
            allowRoot={field.allow_root}
            // A field that accepts the top of the tree sends it as 0 rather than
            // as an empty value: "not inside any other page" is an answer, not a
            // missing one.
            onChange={(id) => set(field.allow_root ? String(id) : id ? String(id) : "")}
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
        </TextField>
      );
    case "number": {
      // The form state holds raw strings; NumberControl bridges them to
      // numbers (clearing maps back to ""). Declared min/max/step come from
      // the gotail tag on the Go field.
      const raw = form.values[field.name] ?? "";
      return withHint(
        <NumberControl value={raw} onChange={(n) => set(n == null ? "" : String(n))} min={field.min} max={field.max} step={field.step} label={labelText} help={help} />
      );
    }
    case "datetime": {
      // The gotail tag on the Go field picks the editor's control:
      // "date" (day only), "time" (TimeField) or "datetime" (the default).
      const mode = field.date_mode ?? "datetime";
      return withHint(<DateControl mode={mode} value={form.values[field.name] ?? ""} onChange={set} label={labelText} help={help} />);
    }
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
          <Input autoComplete={autoComplete} />
          {help}
        </TextField>
      );
  }
}
