// Editors for blocks and struct fields that hold one value.

import { Input, Switch, TextArea } from "@heroui/react";
import type { BlockView } from "../types";
import { DateControl, NumberControl } from "../lazy-controls";
import { LengthHint } from "../form-layout";

export function PrimitiveEditor({
  kind,
  value,
  onChange,
  view,
  name = view?.label,
}: {
  kind: string;
  value: any;
  onChange: (v: any) => void;
  view?: BlockView;
  name?: string;
}) {
  const s = typeof value === "string" ? value : "";
  switch (kind) {
    case "textarea":
      return <TextArea aria-label={name} className="min-h-24 w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    case "number":
      return <NumberControl value={value} onChange={onChange} min={view?.min} max={view?.max} step={view?.step} name={name} />;
    case "decimal": { // as text, because a number loses the zeros at its end
      const point = (text: string) => ((1.5).toLocaleString().includes(",") ? text.replace(",", ".") : text);
      return <Input aria-label={name} inputMode="decimal" className="w-full" value={String(value ?? "")} onChange={(e) => onChange(point(e.target.value))} />;
    }
    case "checkbox":
      return (
        <Switch aria-label={name} isSelected={!!value} onChange={(b) => onChange(b)}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            {value ? "Yes" : "No"}
          </Switch.Content>
        </Switch>
      );
    case "date":
      return <DateControl mode="date" value={s} onChange={onChange} name={name} />;
    case "time":
      return <DateControl mode="time" value={s} onChange={onChange} name={name} />;
    case "datetime":
      return <DateControl mode="datetime" value={s} onChange={onChange} name={name} />;
    default: {
      const type = kind === "email" ? "email" : kind === "url" ? "url" : "text";
      return (
        <>
          <Input aria-label={name} type={type} className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />
          <LengthHint text={s} max={view?.max_length} />
        </>
      );
    }
  }
}
