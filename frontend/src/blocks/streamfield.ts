// The JSON of a stream field: {"items": [{"type": …, "value": …}]}. The value of a block
// with one field is bare ("text"); with several it is an object ({"content": "…"}).

import { exactNumber } from "../format";
import type { BlockField } from "../types";

export type StreamItem = { type: string; value: any };

// defaultBlockValue is the empty value of an editor kind.
export function defaultBlockValue(kind: string): any {
  switch (kind) {
    case "text":
    case "email":
    case "url":
    case "textarea":
    case "rich_text":
    case "raw_html":
    case "embed":
    case "choice":
    case "date":
    case "time":
    case "datetime":
    case "decimal":
      return "";
    case "number":
      return null;
    case "checkbox":
      return false;
    case "multi_choice":
    case "list":
      return [];
    case "page_chooser":
    case "document_chooser":
    case "image_chooser":
      return 0;
    case "snippet_chooser":
      return { snippet_type: "", snippet_id: 0 };
    case "stream":
      return { items: [] };
    default: // also a struct
      return {};
  }
}

// initialBlockValue is what a new block starts with, including the values that it has in Go in the list of blocks. A block in it that may be
// missing is null, as the server has it, and its editor still offers what it starts with.
export function initialBlockValue(view: { kind: string; fields?: BlockField[]; snippet_types?: string[] }): any {
  if (view.kind === "struct") {
    const v: Record<string, any> = {};
    for (const f of view.fields ?? []) {
      const isMissing = f.optional && (f.block?.kind === "struct" || (f.default ?? null) === null);
      v[f.name] = isMissing ? null : (f.default ?? (f.block ? initialBlockValue(f.block) : defaultBlockValue(f.kind ?? "")));
    }
    return v;
  }
  const v = defaultBlockValue(view.kind);
  if (view.kind === "snippet_chooser" && view.snippet_types?.length === 1) {
    return { ...v, snippet_type: view.snippet_types[0] };
  }
  return v;
}

// parseJSON has a bigint for a whole number that JavaScript would round, and inOrder writes it as a number again. Browsers
// from before 2025 round it.
const exact = (_: string, v: unknown, json?: { source?: string }) => (typeof v === "number" ? exactNumber(json?.source ?? String(v)) : v);
export const parseJSON = (text: string) => JSON.parse(text, /\d{16}/.test(text) ? exact : undefined);
const rawJSON = (JSON as { rawJSON?: (text: string) => unknown }).rawJSON ?? Number;

// parseStreamValue reads a stream field's form value. An invalid one gives no items.
export function parseStreamValue(raw: string | undefined): StreamItem[] {
  if (!raw) return [];
  try {
    const parsed = parseJSON(raw);
    if (Array.isArray(parsed)) return parsed as StreamItem[];
    if (parsed && Array.isArray(parsed.items)) return parsed.items as StreamItem[];
    return [];
  } catch {
    return [];
  }
}

export const inOrder = (_: string, v: unknown) => {
  if (typeof v === "bigint") return rawJSON(String(v));
  return v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v;
};

// textOf is the JSON of a value. The server has the keys of a block in order, and here a new block has not.
export const textOf = (value: unknown): string => JSON.stringify(value, inOrder);

// alikeOf is for comparing only: a menu of numbers sends "2", and the server stores 2.
export const alikeOf = (value: unknown): string => JSON.stringify(value, (key, v) => (typeof v === "number" || typeof v === "bigint" ? String(v) : inOrder(key, v)));

export const serializeStreamItems = (items: StreamItem[]) => textOf({ items });
