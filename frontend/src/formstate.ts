// The state of a form that the API describes as a list of FieldView.

import { useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { FieldView } from "./types";
import type { FormState } from "./fields";
import { mergeBlocks } from "./mergeblocks";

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

// saved is what the server holds.
type State = Content & { fields: FieldView[]; saved: Content };

const edited = (s: State) => differs(s.values, s.saved.values) || differs(s.checked, s.saved.checked);

function dataOf(s: State): Values {
  const text = (f: FieldView) => (f.kind === "checkbox" ? (s.checked[f.name] ? "1" : "") : (s.values[f.name] ?? ""));
  return Object.fromEntries(s.fields.map((f) => [f.name, text(f)]));
}

// load takes a newer record and keeps what was edited. joins also merges lists of blocks.
function load(s: State, fields: FieldView[], joins = false): State {
  const saved = contentOf(fields);
  if (s.fields.length === 0) return { ...saved, fields, saved };
  const values = merge(s.values, s.saved.values, saved.values);
  // A choice that is no longer offered is gone.
  for (const f of fields) {
    if (f.kind === "select" && !f.options?.some((o) => o.value === values[f.name])) values[f.name] = saved.values[f.name];
    if (f.kind === "stream" && joins) values[f.name] = mergeBlocks(s.saved.values[f.name], s.values[f.name], saved.values[f.name]).value;
  }
  return { fields, saved, values, checked: merge(s.checked, s.saved.checked, saved.checked) };
}

const EMPTY: State = { fields: [], values: {}, checked: {}, saved: { values: {}, checked: {} } };

export function useFormState(fields: FieldView[], opts: { excludePageId?: number; readOnly?: boolean } = {}): FormState {
  const [state, setState] = useState(() => load(EMPTY, fields));
  const now = fields.length > 0 && fields !== state.fields ? load(state, fields) : state;
  if (now !== state) setState(now);

  // The newest state, also before React has rendered it: a script may edit and save at once.
  const latest = useRef(now);
  useLayoutEffect(() => {
    latest.current = now;
  }, [now]);
  const change = (next: (s: State) => State) => setState((latest.current = next(latest.current)));
  const edit = (next: (s: State) => State) => void (opts.readOnly || change(next));

  return {
    values: now.values,
    checked: now.checked,
    dirty: edited(now),
    hasEdits: () => edited(latest.current),
    setValue: (name, value) => edit((s) => ({ ...s, values: { ...s.values, [name]: value } })),
    setCheckedValue: (name, b) => edit((s) => ({ ...s, checked: { ...s.checked, [name]: b } })),
    data: dataOf(now),
    loaded: dataOf({ ...now, ...now.saved }),
    clashes: (newer) => {
      const next = contentOf(newer);
      return newer.filter(({ name, kind }) => {
        const [base, mine, theirs] = [now.saved.values[name], now.values[name], next.values[name]];
        if (kind === "stream") return mergeBlocks(base, mine, theirs).clash;
        return mine !== base && theirs !== base && mine !== theirs; // a checkbox has only two values
      });
    },
    join: (newer) => change((s) => load(s, newer, true)),
    discard: () => change((s) => ({ ...s, ...s.saved })),
    submit: async (send) => {
      const before = latest.current;
      const answer = await send(dataOf(before));
      // A password is not shown again, unless a new one was typed meanwhile.
      const sent = { ...before.values };
      for (const f of before.fields) if (f.kind === "password") sent[f.name] = "";
      // At once, so that a navigation right after it does not find unsaved edits.
      flushSync(() => change((s) => ({ ...s, saved: { values: sent, checked: before.checked }, values: merge(s.values, before.values, sent) })));
      return answer;
    },
    ...opts,
  };
}
