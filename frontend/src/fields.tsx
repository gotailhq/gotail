// Client-side renderer for one FieldView (the JSON form description sent by
// the Go API). The control is chosen by `kind`; state lives in the parent
// form (see formstate.ts) and values are submitted as raw strings.

import type { FieldView } from "./types";
import { StreamEditor, parseStreamValue, serializeStreamItems } from "./blocks";

export const inputClass =
  "mt-1 block w-full rounded-lg border border-slate-300 bg-white px-3 py-2 text-sm text-slate-800 placeholder:text-slate-400 focus:border-blue-500 focus:outline-none focus:ring-2 focus:ring-blue-100";

export type FormState = {
  values: Record<string, string>;
  checked: Record<string, boolean>;
  setValue: (name: string, value: string) => void;
  setCheckedValue: (name: string, checked: boolean) => void;
};

export function Field({ field, form }: { field: FieldView; form: FormState }) {
  const label = (
    <label className="block text-sm font-medium text-slate-700">
      {field.label}
      {field.required && <span className="text-red-500"> *</span>}
    </label>
  );

  switch (field.kind) {
    case "select": {
      const value = form.values[field.name] ?? field.options?.find((o) => o.selected)?.value ?? "";
      return (
        <div>
          {label}
          <select className={inputClass} value={value} onChange={(e) => form.setValue(field.name, e.target.value)}>
            {(field.options ?? []).map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    }
    case "checkbox":
      return (
        <label className="mt-2 flex items-center gap-2 text-sm text-slate-700">
          <input
            type="checkbox"
            className="h-4 w-4 rounded border-slate-300 accent-blue-600"
            checked={!!form.checked[field.name]}
            onChange={(e) => form.setCheckedValue(field.name, e.target.checked)}
          />
          {field.label}
        </label>
      );
    case "stream": {
      if (field.allowed_blocks && field.allowed_blocks.length > 0) {
        const items = parseStreamValue(form.values[field.name]);
        return (
          <div>
            {label}
            <StreamEditor
              allowed={field.allowed_blocks}
              items={items}
              onChange={(next) => form.setValue(field.name, serializeStreamItems(next))}
            />
            {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
          </div>
        );
      }
      // No block descriptions (unknown/custom field): fall back to raw JSON.
      return (
        <div>
          {label}
          <textarea
            className={`${inputClass} min-h-40 font-mono text-xs`}
            value={form.values[field.name] ?? ""}
            onChange={(e) => form.setValue(field.name, e.target.value)}
          />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    }
    case "textarea":
      return (
        <div>
          {label}
          <textarea
            className={`${inputClass} min-h-28`}
            value={form.values[field.name] ?? ""}
            onChange={(e) => form.setValue(field.name, e.target.value)}
          />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    case "number":
      return (
        <div>
          {label}
          <input
            type="number"
            className={inputClass}
            value={form.values[field.name] ?? ""}
            onChange={(e) => form.setValue(field.name, e.target.value)}
          />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    case "datetime":
      return (
        <div>
          {label}
          <input
            type="datetime-local"
            className={inputClass}
            value={form.values[field.name] ?? ""}
            onChange={(e) => form.setValue(field.name, e.target.value)}
          />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    case "file":
      return (
        <div>
          {label}
          <input type="file" className={inputClass} onChange={(e) => form.setValue(field.name, e.target.files?.[0]?.name ?? "")} />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
    case "email":
    case "password":
    default:
      return (
        <div>
          {label}
          <input
            type={field.kind === "email" ? "email" : field.kind === "password" ? "password" : "text"}
            className={inputClass}
            value={form.values[field.name] ?? ""}
            onChange={(e) => form.setValue(field.name, e.target.value)}
          />
          {field.help_text && <p className="mt-1 text-xs text-slate-500">{field.help_text}</p>}
        </div>
      );
  }
}
