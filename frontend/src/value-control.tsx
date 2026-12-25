// The control for one value: a text, a number, a date, or yes and no. Fields of a form and fields
// inside a block are both made of it, so that they look and work the same.

import type { ReactNode } from "react";
import { Input, Label, Switch, TextArea, TextField } from "@heroui/react";
import { LengthHint } from "./form-layout";
import { DateControl, NumberControl } from "./lazy-controls";

export const VALUE_KINDS = ["text", "textarea", "email", "url", "regex", "password", "number", "decimal", "checkbox", "date", "time", "datetime"];

type Props = {
  kind: string; // one of VALUE_KINDS
  value: any;
  onChange: (value: any) => void;
  label?: ReactNode; // above the control, or beside a switch
  title?: string; // for screen readers, where there is no label
  help?: ReactNode;
  limits?: { min?: number; max?: number; step?: number; max_length?: number };
  name?: string;
};

export function ValueControl({ kind, value, onChange, label, title, help, limits = {}, name }: Props) {
  const above = label && <Label>{label}</Label>;
  const isDecimal = kind === "decimal"; // as text, because a number loses the zeros at its end
  const text = typeof value === "string" ? value : isDecimal ? String(value ?? "") : "";
  switch (kind) {
    case "checkbox":
      return (
        <div>
          <Switch aria-label={title} isSelected={!!value} onChange={onChange}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              {label ?? (value ? "Yes" : "No")}
            </Switch.Content>
          </Switch>
          {help}
        </div>
      );
    case "number":
      return <NumberControl value={value} onChange={onChange} min={limits.min} max={limits.max} step={limits.step} label={above} name={title} help={help} />;
    case "date":
    case "time":
    case "datetime":
      return <DateControl mode={kind} value={text} onChange={onChange} label={above} name={title} help={help} />;
  }
  const usesComma = () => (1.5).toLocaleString().includes(",");
  return (
    <TextField
      className="w-full"
      name={name}
      aria-label={title}
      type={kind === "email" || kind === "url" || kind === "password" ? kind : "text"}
      value={text}
      onChange={(typed) => onChange(isDecimal && usesComma() ? typed.replace(",", ".") : typed)}
    >
      {above}
      {kind === "textarea" ? (
        <TextArea rows={5} />
      ) : (
        // On an account form Chrome would fill in the signed-in admin's saved password, and saving would set it
        // on the account being edited. It ignores "off" on a password input, but not "new-password".
        <Input inputMode={isDecimal ? "decimal" : undefined} autoComplete={kind === "password" ? "new-password" : "off"} />
      )}
      {help}
      <LengthHint text={text} max={limits.max_length} />
    </TextField>
  );
}
