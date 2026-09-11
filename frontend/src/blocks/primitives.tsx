// Primitive (scalar) block editors: text, number, checkbox, date/time.

import { inputClass } from "../fields";

export function PrimitiveEditor({ kind, value, onChange }: { kind: string; value: any; onChange: (v: any) => void }) {
  const s = typeof value === "string" ? value : "";
  switch (kind) {
    case "textarea":
      return (
        <textarea
          className={`${inputClass} min-h-24`}
          value={s}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "number":
      return (
        <input
          type="number"
          step="any"
          className={inputClass}
          value={value == null ? "" : String(value)}
          onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
        />
      );
    case "checkbox":
      return (
        <label className="mt-2 flex items-center gap-2 text-sm text-slate-700">
          <input
            type="checkbox"
            className="h-4 w-4 rounded border-slate-300 accent-blue-600"
            checked={!!value}
            onChange={(e) => onChange(e.target.checked)}
          />
          Value
        </label>
      );
    case "date":
      return <input type="date" className={inputClass} value={s} onChange={(e) => onChange(e.target.value)} />;
    case "time":
      return <input type="time" className={inputClass} value={s} onChange={(e) => onChange(e.target.value)} />;
    case "datetime":
      return (
        <input type="datetime-local" className={inputClass} value={s} onChange={(e) => onChange(e.target.value)} />
      );
    default: {
      const type = kind === "email" ? "email" : kind === "url" ? "url" : "text";
      return <input type={type} className={inputClass} value={s} onChange={(e) => onChange(e.target.value)} />;
    }
  }
}
