// Shared form state for API-driven forms. The Go API describes each form as a
// list of FieldView; this hook initializes values from that description, tracks
// whether they differ from the loaded record, and builds the raw-string payload
// the API expects (checkboxes submit "1"/"").

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { FieldView } from "./types";
import type { FormState } from "./fields";

type Snapshot = { values: Record<string, string>; checked: Record<string, boolean> };

export function useFormState(fields: FieldView[], opts: { excludePageId?: number } = {}): FormState {
  const [values, setValues] = useState<Record<string, string>>({});
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  // Tracks the field description we last initialized from, so re-renders that
  // pass the same description (or a fresh empty one while loading) do not
  // clobber in-progress edits.
  const lastFields = useRef<FieldView[] | null>(null);
  // The loaded values, used to tell "edited" from "untouched".
  const snapshot = useRef<Snapshot>({ values: {}, checked: {} });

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
    snapshot.current = { values: { ...v }, checked: { ...c } };
    setValues(v);
    setChecked(c);
  }, [fields]);

  // Discards edits, returning the form to the loaded record.
  const reset = useCallback(() => {
    setValues({ ...snapshot.current.values });
    setChecked({ ...snapshot.current.checked });
  }, []);

  const dirty = useMemo(() => {
    if (fields.length === 0) return false;
    return JSON.stringify(values) !== JSON.stringify(snapshot.current.values) || JSON.stringify(checked) !== JSON.stringify(snapshot.current.checked);
  }, [values, checked, fields.length]);

  return {
    values,
    checked,
    dirty,
    setValue: (name, value) => setValues((s) => ({ ...s, [name]: value })),
    setCheckedValue: (name, b) => setChecked((s) => ({ ...s, [name]: b })),
    reset,
    // Carried rather than consumed here: the field renderer needs it to keep a
    // page out of its own block choosers (see FieldView's page_chooser kind).
    excludePageId: opts.excludePageId,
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
