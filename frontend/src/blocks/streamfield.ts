// Shared StreamField data model: the JSON wire shape of a stream value
// ({items: [{type, value}]}) plus helpers to move between the form's raw
// string and structured items.

export type StreamItem = { type: string; value: any };

// Default payloads for a freshly added block, per editor kind.
export function defaultBlockValue(kind: string): any {
  switch (kind) {
    case "text":
    case "email":
    case "url":
    case "regex":
    case "textarea":
      return { value: "" };
    case "number":
      return { value: null };
    case "checkbox":
      return { value: false };
    case "date":
    case "time":
    case "datetime":
      return { value: "" };
    case "rich_text":
    case "raw_html":
      return { html: "" };
    case "embed":
      return { url: "" };
    case "choice":
      return { value: "" };
    case "multi_choice":
      return { values: [] };
    case "page_chooser":
      return { page_id: 0 };
    case "document_chooser":
      return { document_id: 0 };
    case "image_chooser":
      return { image_id: 0 };
    case "image":
      return { image_id: 0, alt_text: "" };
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
