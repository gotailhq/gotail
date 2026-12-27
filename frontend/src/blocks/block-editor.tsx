// The editor of one block, or of a field inside one, by its kind.

import { Checkbox, Input, Label, Select } from "@heroui/react";
import { MediaChooser } from "./media-chooser";
import { PageChooser } from "./page-chooser";
import { RawJsonEditor } from "./rawjson";
import { RichTextEditor } from "./richtext";
import { SnippetChooser } from "./snippet-chooser";
import { RefusedPart, StreamEditor } from "./stream-editor";
import { defaultBlockValue } from "./streamfield";
import { ExtensionEditor, useBlockEditor } from "../extension-hosts";
import { SelectList, Tick } from "../form-layout";
import { useLatest } from "../hooks";
import type { BlockField, BlockView } from "../types";
import { VALUE_KINDS, ValueControl } from "../value-control";

type Props = {
  view: BlockView;
  value: any;
  onChange: (v: any) => void;
  excludePageId?: number; // the page being edited, which page choosers must not offer
};

// BlockEditor picks the editor by view.kind. A field shows its label, which a block of its own
// has in its head.
export function BlockEditor({ isField = false, ...props }: Props & { isField?: boolean }) {
  const { view, value, onChange } = props;
  const custom = useBlockEditor(view.type);
  if (!custom && VALUE_KINDS.includes(view.kind)) {
    return <ValueControl kind={view.kind} value={value} onChange={onChange} limits={view} {...(isField ? { label: view.label } : { title: view.label })} />;
  }
  // Without it a screen reader would say "Choose image", and not for what.
  const group = custom || !NAMED.includes(view.kind) ? { role: "group", "aria-label": view.label } : {};
  return (
    <div {...group}>
      {isField && <Label className="block text-sm font-medium">{view.label}</Label>}
      {custom ? <ExtensionEditor spec={custom} value={value} onChange={onChange} /> : <KindEditor {...props} />}
    </div>
  );
}

const NAMED = ["rich_text", "raw_html", "embed", "choice"]; // their control has the name itself

const NONE = "__none__"; // an empty key is not possible

function KindEditor({ view, value, onChange, excludePageId = 0 }: Props) {
  const v = value ?? {};
  const newest = useLatest(v);
  const setPart = (part: Record<string, any>) => onChange((newest.current = { ...newest.current, ...part }));
  switch (view.kind) {
    case "rich_text":
      return (
        <RichTextEditor html={typeof v === "string" ? v : ""} onChange={onChange} label={view.label} name="html" features={view.features} />
      );
    case "raw_html":
      return (
        <textarea
          aria-label={view.label}
          className="mt-1 min-h-24 w-full rounded-lg border border-border bg-field p-3 font-mono text-xs text-foreground"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "embed":
      return (
        <Input
          type="url"
          aria-label={view.label}
          className="mt-1 w-full"
          placeholder="https://www.youtube.com/watch?v=…"
          value={typeof v === "string" ? v : ""}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "choice":
      return (
        <Select aria-label={view.label} className="mt-1 w-full" name={`choice-${view.type}`} value={(typeof v === "string" && v) || NONE} onChange={(chosen) => onChange(chosen === NONE ? "" : String(chosen))}>
          <SelectList options={[{ value: NONE, label: "— Choose —" }, ...(view.options ?? [])]} />
        </Select>
      );
    case "multi_choice": {
      const values: string[] = Array.isArray(v) ? v : [];
      const offered = view.options ?? [];
      // The server refuses what is not offered any more, so one has to see it to untick it.
      const gone = values.filter((value) => !offered.some((o) => o.value === value)).map((value) => ({ value, label: value }));
      return (
        <div className="mt-1 flex flex-wrap gap-x-5 gap-y-2">
          {[...offered, ...gone].map((o) => (
            <Checkbox key={o.value} isSelected={values.includes(o.value)} onChange={(b) => {
              const next = b ? [...values, o.value] : values.filter((x) => x !== o.value);
              onChange(next);
            }}>
              <Tick>{o.label}</Tick>
            </Checkbox>
          ))}
        </div>
      );
    }
    case "page_chooser":
      return (
        <PageChooser
          value={typeof v === "number" ? v : 0}
          onChange={onChange}
          excludeId={excludePageId}
          types={view.page_types}
          liveOnly={view.live_only}
        />
      );
    case "document_chooser":
      return (
        <MediaChooser
          kind="document"
          value={typeof v === "number" ? v : 0}
          onChange={onChange}
          formats={view.document_types}
        />
      );
    case "image_chooser":
      return <MediaChooser value={typeof v === "number" ? v : 0} onChange={onChange} formats={view.image_types} />;
    case "snippet_chooser":
      return (
        <SnippetChooser
          value={{ type: typeof v.snippet_type === "string" ? v.snippet_type : "", id: v.snippet_id ?? 0 }}
          onChange={(type, id) => setPart({ snippet_type: type, snippet_id: id })}
          types={view.snippet_types}
        />
      );
    case "struct":
      return (
        <div className="mt-1 space-y-4">
          {(view.fields ?? []).map((f: BlockField) => (
            <RefusedPart key={f.name} label={f.label}>
              <BlockEditor
                isField
                view={{ ...(f.block ?? { type: "", kind: f.kind ?? "" }), label: f.label }}
                // Not the declared default: it is for new blocks, and is not what the site shows.
                value={v[f.name] ?? (f.block ? defaultBlockValue(f.block.kind) : undefined)}
                onChange={(nv) => setPart({ [f.name]: nv })}
                excludePageId={excludePageId}
              />
            </RefusedPart>
          ))}
        </div>
      );
    case "stream":
      return (
        <StreamEditor
          label={view.label}
          allowed={view.allowed ?? []}
          items={Array.isArray(v.items) ? v.items : []}
          onChange={(items) => setPart({ items })}
          nested
          excludePageId={excludePageId}
        />
      );
    default:
      return <RawJsonEditor value={v} onChange={onChange} />;
  }
}
