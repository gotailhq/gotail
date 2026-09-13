// Shared form state for API-driven forms. The Go API describes each form as a
// list of FieldView; this hook initializes values from that description and
// builds the raw-string payload the API expects (checkboxes submit "1"/"").

import { useEffect, useRef, useState } from "react";
import type { FieldView } from "./types";
import type { FormState } from "./fields";

export function useFormState(fields: FieldView[]): FormState {
  const [values, setValues] = useState<Record<string, string>>({});
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  // Tracks the field description we last initialized from, so re-renders that
  // pass the same description (or a fresh empty one while loading) do not
  // clobber in-progress edits.
  const lastFields = useRef<FieldView[] | null>(null);

  // (Re)initialize whenever a new field description arrives/changes.
  useEffect(() => {
    if (fields.length === 0 || fields === lastFields.current) return;
    lastFields.current = fields;
    const v: Record<string, string> = {};
    const c: Record<string, boolean> = {};
    for (const f of fields) {
      if (f.kind === "select") {
        v[f.name] = f.options?.find((o) => o.selected)?.value ?? "";
      } else if (f.value !== undefined) {
        v[f.name] = f.value;
      }
      c[f.name] = !!f.checked;
    }
    setValues(v);
    setChecked(c);
  }, [fields]);

  return {
    values,
    checked,
    setValue: (name, value) => setValues((s) => ({ ...s, [name]: value })),
    setCheckedValue: (name, b) => setChecked((s) => ({ ...s, [name]: b })),
  };
}

// Builds the JSON body: every field as a raw string, checkbox as "1"/"".
export function formPayload(fields: FieldView[], form: FormState): Record<string, string> {
  const out: Record<string, string> = {};
  for (const f of fields) {
    if (f.kind === "checkbox") {
      out[f.name] = form.checked[f.name] ? "1" : "";
    } else {
      out[f.name] = form.values[f.name] ?? "";
    }
  }
  return out;
}
