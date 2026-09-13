// Primitive (scalar) block editors: text, number, checkbox, date/time.
// Built on HeroUI v3 Input/TextArea/Checkbox controls.

import { Checkbox, Input, TextArea } from "@heroui/react";

export function PrimitiveEditor({ kind, value, onChange }: { kind: string; value: any; onChange: (v: any) => void }) {
  const s = typeof value === "string" ? value : "";
  switch (kind) {
    case "textarea":
      return <TextArea className="min-h-24 w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    case "number":
      return (
        <Input
          type="number"
          step="any"
          className="w-full"
          value={value == null ? "" : String(value)}
          onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
        />
      );
    case "checkbox":
      return (
        <Checkbox isSelected={!!value} onChange={(b) => onChange(b)}>
          <Checkbox.Content>
            <Checkbox.Control>
              <Checkbox.Indicator />
            </Checkbox.Control>
            Value
          </Checkbox.Content>
        </Checkbox>
      );
    case "date":
      return <Input type="date" className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    case "time":
      return <Input type="time" className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    case "datetime":
      return <Input type="datetime-local" className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    default: {
      const type = kind === "email" ? "email" : kind === "url" ? "url" : "text";
      return <Input type={type} className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    }
  }
}
