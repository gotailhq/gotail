// The control for one value: a text, a number, a date, or yes and no. Fields of a form and fields
// inside a block are both made of it, so that they look and work the same.

import { type ComponentProps, type ReactNode, useId, useRef } from "react";
import { Input, Label, Switch, TextArea, TextField } from "@heroui/react";
import { LengthHint } from "./form-layout";
import { useLatest } from "./hooks";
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
  isInvalid?: boolean; // the server has refused it, and help says why
};

export function ValueControl({ kind, value, onChange, label, title, help, limits = {}, name, isInvalid }: Props) {
  const above = label && <Label>{label}</Label>;
  const isDecimal = kind === "decimal"; // as text, because a number loses the zeros at its end
  const text = typeof value === "string" ? value : isDecimal ? String(value ?? "") : "";
  const id = useId();
  switch (kind) {
    case "checkbox":
      return (
        <div>
          <Switch aria-label={title} aria-describedby={help ? id : undefined} isSelected={!!value} onChange={onChange}>
            <Switch.Content>
              <Switch.Control>
                <Switch.Thumb />
              </Switch.Control>
              {label ?? (value ? "Yes" : "No")}
            </Switch.Content>
          </Switch>
          {help && <div id={id}>{help}</div>}
        </div>
      );
    case "number":
      return <NumberControl value={value} onChange={onChange} min={limits.min} max={limits.max} step={limits.step} label={above} name={title} help={help} isInvalid={isInvalid} />;
    case "date":
    case "time":
    case "datetime":
      return <WholeDate mode={kind} value={text} onChange={onChange} label={above} name={title} help={help} isInvalid={isInvalid} />;
  }
  const usesComma = () => (1.5).toLocaleString().includes(",");
  return (
    <TextField
      className="w-full"
      name={name}
      aria-label={title}
      aria-describedby={limits.max_length ? id : undefined}
      type={kind === "email" || kind === "url" || kind === "password" ? kind : "text"}
      isInvalid={isInvalid}
      validationBehavior="aria"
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
      {!!limits.max_length && <LengthHint id={id} text={text} max={limits.max_length} />}
    </TextField>
  );
}

const UNFINISHED = "unfinished";

// WholeDate has UNFINISHED for a date without a year, a day that does not exist or a time without minutes, which the server
// refuses in words. The picker by itself says nothing about it, and goes on with the date from before.
function WholeDate({ value, onChange, ...props }: ComponentProps<typeof DateControl>) {
  const whole = useRef(value);
  if (value !== UNFINISHED) whole.current = value;
  const box = useRef<HTMLDivElement>(null);
  const look = useLatest(() => {
    const parts = [...(box.current?.querySelectorAll<HTMLElement>("[data-type]:not([data-type=literal])") ?? [])]; // on an iPhone they have another role
    if (parts.length === 0) return;
    const isOpen = (part: HTMLElement) => part.hasAttribute("data-placeholder");
    const isTyped = parts.some((part) => !isOpen(part) && part.dataset.type !== "dayPeriod"); // AM may stay by itself
    const next = !isTyped ? "" : parts.some((part) => isOpen(part) || part.hasAttribute("data-not-held")) ? UNFINISHED : whole.current;
    if (next !== value) onChange(next);
  });
  return (
    // When somebody leaves the field, the picker first makes the last day of the month out of 31 April.
    <div ref={box} onKeyUp={() => look.current()} onBlur={() => setTimeout(() => look.current())}>
      <DateControl {...props} value={whole.current} onChange={onChange} />
    </div>
  );
}
