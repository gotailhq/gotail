// Primitive (scalar) block editors: text, number, boolean, date/time.
// Built on HeroUI v3 controls — the same NumberField/DatePicker/TimeField
// composition as model fields (see shared-controls.tsx).

import { Input, Switch, TextArea } from "@heroui/react";
import type { BlockView } from "../types";
import { DateControl, NumberControl } from "../shared-controls";

export function PrimitiveEditor({ kind, value, onChange, view }: { kind: string; value: any; onChange: (v: any) => void; view?: BlockView }) {
  const s = typeof value === "string" ? value : "";
  switch (kind) {
    case "textarea":
      return <TextArea className="min-h-24 w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    case "number":
      // Declared min/max/step come from the block's registration
      // (RegisterNumberBlock); clearing maps back to null.
      return <NumberControl value={value} onChange={onChange} min={view?.min} max={view?.max} step={view?.step} />;
    case "checkbox":
      return (
        <Switch isSelected={!!value} onChange={(b) => onChange(b)}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            Value
          </Switch.Content>
        </Switch>
      );
    case "date":
      return <DateControl mode="date" value={s} onChange={onChange} />;
    case "time":
      return <DateControl mode="time" value={s} onChange={onChange} />;
    case "datetime":
      return <DateControl mode="datetime" value={s} onChange={onChange} />;
    default: {
      const type = kind === "email" ? "email" : kind === "url" ? "url" : "text";
      return <Input type={type} className="w-full" value={s} onChange={(e) => onChange(e.target.value)} />;
    }
  }
}
