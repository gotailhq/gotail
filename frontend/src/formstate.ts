// The state of a form that the API describes as a list of FieldView.

import { useState } from "react";
import { flushSync } from "react-dom";
import type { FieldView } from "./types";
import type { FormState } from "./fields";

type Values = Record<string, string>;
type Flags = Record<string, boolean>;
type Content = { values: Values; checked: Flags };

function contentOf(fields: FieldView[]): Content {
  const out: Content = { values: {}, checked: {} };
  for (const f of fields) {
    out.values[f.name] = (f.kind === "select" ? f.options?.find((o) => o.selected)?.value : f.value) ?? "";
    out.checked[f.name] = !!f.checked;
  }
  return out;
}

// merge takes the new values, but keeps what was edited since base.
function merge<T>(edited: Record<string, T>, base: Record<string, T>, next: Record<string, T>): Record<string, T> {
  return Object.fromEntries(Object.entries(next).map(([name, v]) => [name, edited[name] === base[name] ? v : edited[name]]));
}

const differs = <T,>(a: Record<string, T>, b: Record<string, T>) => Object.keys(a).some((name) => a[name] !== b[name]);

export function useFormState(fields: FieldView[], opts: { excludePageId?: number } = {}): FormState {
  const [seen, setSeen] = useState(fields);
  // What the server holds, used to tell "edited" from "untouched".
  const [saved, setSaved] = useState(() => contentOf(fields));
  const [values, setValues] = useState(saved.values);
  const [checked, setChecked] = useState(saved.checked);

  if (fields.length > 0 && fields !== seen) {
    const next = contentOf(fields);
    setSeen(fields);
    setSaved(next);
    setValues(seen.length > 0 ? merge(values, saved.values, next.values) : next.values);
    setChecked(seen.length > 0 ? merge(checked, saved.checked, next.checked) : next.checked);
  }

  const data: Values = {};
  for (const f of fields) data[f.name] = f.kind === "checkbox" ? (checked[f.name] ? "1" : "") : (values[f.name] ?? "");

  return {
    values,
    checked,
    dirty: differs(values, saved.values) || differs(checked, saved.checked),
    setValue: (name, value) => setValues((s) => ({ ...s, [name]: value })),
    setCheckedValue: (name, b) => setChecked((s) => ({ ...s, [name]: b })),
    data,
    submit: async (send) => {
      const answer = await send(data);
      // A password is not shown again, unless a new one was typed meanwhile.
      const sent = { ...values };
      for (const f of fields) if (f.kind === "password") sent[f.name] = "";
      // At once, so that a navigation right after it does not find unsaved edits.
      flushSync(() => {
        setSaved({ values: sent, checked });
        setValues((now) => merge(now, values, sent));
      });
      return answer;
    },
    excludePageId: opts.excludePageId,
  };
}
