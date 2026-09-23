// Shared StreamField data model: the JSON wire shape of a stream value
// ({items: [{type, value}]}) plus helpers to move between the form's raw
// string and structured items. A block that stores one value keeps it bare
// ({"type":"char","value":"text"}); a block with several fields keeps an object
// ({"type":"block_quote","value":{"content":"…","citation":"…"}}).

import type { BlockField } from "../types";

export type StreamItem = { type: string; value: any };

// Default payloads for a freshly added block, per editor kind.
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
      return "";
    case "number":
      return null;
    case "checkbox":
      return false;
    case "multi_choice":
      return [];
    case "page_chooser":
    case "document_chooser":
    case "image_chooser":
      return 0;
    case "regex":
      return { value: "" };
    case "snippet_chooser":
      return { snippet_type: "", snippet_id: 0 };
    case "struct":
      return {};
    case "stream":
      return { items: [] };
    default:
      return {};
  }
}

// Initial payload for a freshly added block, and fallback when a stored value
// is absent: declared field defaults are pre-filled (Go: StructField.Default),
// everything else keeps the kind's zero shape. Stored values always win once
// saved — this only shapes what a new or empty block starts with.
export function initialBlockValue(view: { kind: string; fields?: BlockField[]; snippet_types?: string[] }): any {
  if (view.kind === "struct") {
    const v: Record<string, any> = {};
    for (const f of view.fields ?? []) {
      if (f.default !== undefined && f.default !== null) v[f.name] = f.default;
      else if (f.block) v[f.name] = initialBlockValue(f.block);
    }
    return v;
  }
  const v = defaultBlockValue(view.kind);
  // A snippet ref registered against exactly one table starts with that type
  // already set, so only the reference itself has to be picked.
  if (view.kind === "snippet_chooser" && view.snippet_types?.length === 1) {
    return { ...v, snippet_type: view.snippet_types[0] };
  }
  return v;
}

// Parses the raw form value of a stream field into structured items.
export function parseStreamValue(raw: string | undefined): StreamItem[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) return parsed as StreamItem[];
    if (parsed && Array.isArray(parsed.items)) return parsed.items as StreamItem[];
    return [];
  } catch {
    return [];
  }
}

// Serializes structured items back to the raw form value.
export function serializeStreamItems(items: StreamItem[]): string {
  return JSON.stringify({ items });
}
