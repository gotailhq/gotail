// What the head of a folded block says about its content: its first words, or the name of what is chosen in it.

import type { BlockView } from "../types";
import { useSelected } from "./chooser-card";
import { itemsPath, permFor, snippetChoice } from "./chooserdata";

const MOST = 200; // letters, more than there is room for

export function Gist({ view, value, className }: { view: BlockView; value: any; className: string }) {
  const parts = partsOf(view, value);
  const words = parts.map((part) => wordsOf(part.view, part.value).slice(0, MOST)).find(Boolean) ?? "";
  // The chooser in the block has asked for it already.
  const [path, perm] = words ? NOTHING : (parts.map((part) => chosenIn(part.view, part.value)).find(([path]) => path) ?? NOTHING);
  const { sel } = useSelected(path, perm, (d: any): string => (path.startsWith("/snippets") ? snippetChoice(d)?.title : (d.rows ?? d.images ?? d.documents)?.[0]?.title) ?? "");
  const gist = words || sel;
  return gist ? <span className={`font-normal text-muted ${className}`}>{gist}</span> : null;
}

type Part = { view: BlockView; value: any };

// partsOf are the fields and blocks that hold something themselves, in the order in which one sees them.
function partsOf(view: BlockView, value: any): Part[] {
  if (view.kind === "struct") return (view.fields ?? []).flatMap((f) => partsOf(f.block ?? { type: "", label: "", kind: f.kind ?? "" }, value?.[f.name]));
  if (view.kind !== "stream") return [{ view, value }];
  return (Array.isArray(value?.items) ? value.items : []).flatMap((item: { type: string; value: any }) => {
    const inner = view.allowed?.find((b) => b.type === item.type);
    return inner ? partsOf(inner, item.value) : [];
  });
}

export function wordsOf(view: BlockView, value: any): string {
  switch (view.kind) {
    case "rich_text":
    case "raw_html":
      return new DOMParser().parseFromString(String(value ?? "").replaceAll("<", " <"), "text/html").body.textContent!.replace(/\s+/g, " ").trim();
    case "choice": // a number is stored as one, and offered as a text
      return view.options?.find((o) => o.value === String(value))?.label ?? "";
    case "multi_choice":
      return (view.options ?? []).filter((o) => Array.isArray(value) && value.map(String).includes(o.value)).map((o) => o.label).join(", ");
    case "number":
      return String(value ?? "");
    default:
      return typeof value === "string" ? value.trim() : "";
  }
}

const NOTHING = ["", ""];

function chosenIn(view: BlockView, value: any): string[] {
  const { kind } = view;
  const one = (of: string, table: string, id: number, by?: string) => [itemsPath(of, table, [id], by), permFor(of)];
  if (kind === "list") return Array.isArray(value) && value.length > 0 ? one(view.of?.replace("_chooser", "") ?? "", view.snippet_types?.[0] ?? "", Number(value[0]), view.tag_by) : NOTHING;
  if (kind === "snippet_chooser") return value?.snippet_type && value.snippet_id ? one("snippet", value.snippet_type, value.snippet_id) : NOTHING;
  const of = /^(page|image|document)_chooser$/.exec(kind)?.[1];
  return of && typeof value === "number" && value ? one(of, "", value) : NOTHING;
}
