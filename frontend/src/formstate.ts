// The state of a form that the API describes as a list of FieldView.

import { useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { parseStreamValue, serializeStreamItems } from "./blocks/streamfield";
import { afterPaint } from "./hooks";
import type { FieldView } from "./types";
import { mergeBlocks } from "./mergeblocks";

type Values = Record<string, string>;
type State = { fields: FieldView[]; values: Values; saved: Values }; // saved is what the server holds

// A value is the text that is sent: "1" is a ticked box, and "" another one.
function valueOf(f: FieldView): string {
  if (f.kind === "checkbox") return f.checked ? "1" : "";
  if (f.kind === "stream") return serializeStreamItems(parseStreamValue(f.value)); // Go writes the same content differently
  return (f.kind === "select" ? f.options?.find((o) => o.selected)?.value : f.value) ?? "";
}

const valuesOf = (fields: FieldView[]): Values => Object.fromEntries(fields.map((f) => [f.name, valueOf(f)]));

const isEdited = ({ values, saved }: State) => Object.keys(values).some((name) => values[name] !== saved[name]);

// merge takes the new values, but keeps what was edited since base.
const merge = (edited: Values, base: Values, next: Values): Values =>
  Object.fromEntries(Object.entries(next).map(([name, v]) => [name, edited[name] === base[name] ? v : edited[name]]));

const isTypedIn = (name: string) => (document.activeElement as HTMLInputElement | null)?.name === name;

// load takes a newer record and keeps what was edited. joins also merges lists of blocks.
function load(s: State, fields: FieldView[], joins = false): State {
  const saved = valuesOf(fields);
  if (s.fields.length === 0) return { fields, values: saved, saved };
  const values = merge(s.values, s.saved, saved);
  // A choice that is no longer offered is gone.
  for (const f of fields) {
    if (f.kind === "select" && !f.options?.some((o) => o.value === values[f.name])) values[f.name] = saved[f.name];
    if (f.kind === "stream" && joins) values[f.name] = mergeBlocks(s.saved[f.name], s.values[f.name], saved[f.name]).value;
    // So is a block of a type that the program does not have any more.
    if (f.kind === "stream" && values[f.name] !== saved[f.name])
      values[f.name] = serializeStreamItems(parseStreamValue(values[f.name]).filter(({ type }) => f.allowed_blocks?.some((b) => b.type === type)));
    // The server cuts a space at the end, but somebody is about to type the next word behind it.
    const typed = s.values[f.name];
    if (isTypedIn(f.name) && values[f.name] !== typed && values[f.name] === typed.trim()) values[f.name] = saved[f.name] = typed;
  }
  return { fields, values, saved };
}

type Listener = () => void;

// Store holds what is in a form. It always has the newest state. A field hears of a change at once,
// and the rest of the screen when the change is on it: a key must not wait for that.
class Store {
  state: State = { fields: [], values: {}, saved: {} };
  private fields = new Map<string, Set<Listener>>();
  private others = new Set<Listener>();
  private isWaiting = false;

  watch(name: string, listener: Listener) {
    const all = this.fields.get(name) ?? new Set();
    this.fields.set(name, all.add(listener));
    return () => void all.delete(listener);
  }

  observe = (listener: Listener) => {
    this.others.add(listener);
    return () => void this.others.delete(listener);
  };

  set(state: State, name?: string) {
    this.state = state;
    if (name === undefined) return this.tell();
    for (const listener of this.fields.get(name) ?? []) listener();
    if (this.isWaiting) return;
    this.isWaiting = true;
    afterPaint(() => {
      this.isWaiting = false;
      for (const listener of this.others) listener();
    });
  }

  tell() {
    for (const all of this.fields.values()) for (const listener of all) listener();
    for (const listener of this.others) listener();
  }
}

// FormState is what a screen has of its form. values and all the others are as new as the last key.
export class FormState {
  constructor(private store: Store, readonly readOnly?: boolean, readonly excludePageId?: number) {}

  get values() { return this.store.state.values; } // another object after every change
  get saved() { return this.store.state.saved; }
  get dirty() { return isEdited(this.store.state); }

  watch = (name: string, listener: Listener) => this.store.watch(name, listener);
  observe = (listener: Listener) => this.store.observe(listener);

  setValue = (name: string, value: string) => {
    const { state } = this.store;
    if (!this.readOnly && state.values[name] !== value) this.store.set({ ...state, values: { ...state.values, [name]: value } }, name);
  };

  // clashes returns the fields that a newer version changes as well, in the same place.
  clashes(newer: FieldView[]): FieldView[] {
    const { values, saved } = this;
    const next = valuesOf(newer);
    return newer.filter(({ name, kind }) => {
      const [base, mine, theirs] = [saved[name], values[name], next[name]].map((v) => v?.trim());
      if (kind === "stream") return mergeBlocks(base, mine, theirs).clash;
      return mine !== base && theirs !== base && mine !== theirs;
    });
  }

  // isIn tells whether a version has all that is in the form.
  isIn(version: FieldView[]) {
    const [mine, theirs] = [this.values, valuesOf(version)];
    return Object.keys(theirs).every((name) => theirs[name].trim() === mine[name]?.trim());
  }

  join(newer: FieldView[]) { this.store.set(load(this.store.state, newer, true)); }
  discard() { this.store.set({ ...this.store.state, values: this.saved }); }

  // Edits made while send is running stay unsaved edits.
  async submit<T>(send: (body: Values) => Promise<T>): Promise<T> {
    const { fields, values } = this.store.state;
    const answer = await send(values);
    // A password is not shown again, unless a new one was typed meanwhile.
    const saved = { ...values };
    for (const f of fields) if (f.kind === "password") saved[f.name] = "";
    const { state } = this.store;
    // At once, so that a navigation right after it does not find unsaved edits.
    flushSync(() => this.store.set({ ...state, saved, values: merge(state.values, values, saved) }));
    return answer;
  }
}

// useFormState draws its component again when unsaved edits appear or are gone, and not for every key.
export function useFormState(fields: FieldView[], { excludePageId, readOnly }: { excludePageId?: number; readOnly?: boolean } = {}): FormState {
  const [store] = useState(() => new Store());
  if (fields.length > 0 && fields !== store.state.fields) store.state = load(store.state, fields);
  useLayoutEffect(() => store.tell(), [fields]);
  useSyncExternalStore(store.observe, () => isEdited(store.state));
  return useMemo(() => new FormState(store, readOnly, excludePageId), [readOnly, excludePageId]);
}

// useFieldValue follows one field.
export function useFieldValue(form: FormState, name: string): string | undefined {
  const watch = useCallback((listener: Listener) => form.watch(name, listener), [form, name]);
  return useSyncExternalStore(watch, () => form.values[name]);
}
