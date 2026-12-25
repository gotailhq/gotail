// The editor of one block, by its kind.

import { Checkbox, Input, Label, Select } from "@heroui/react";
import { MediaChooser } from "./media-chooser";
import { PageChooser } from "./page-chooser";
import { PrimitiveEditor } from "./primitives";
import { RawJsonEditor } from "./rawjson";
import { RichTextEditor } from "./richtext";
import { SnippetChooser } from "./snippet-chooser";
import { StreamEditor } from "./stream-editor";
import { defaultBlockValue } from "./streamfield";
import { ExtensionEditor, useBlockEditor } from "../extension-hosts";
import { SelectList, Tick } from "../form-layout";
import { useLatest } from "../hooks";
import type { BlockField, BlockView } from "../types";

// BlockEditor picks the editor by view.kind. excludePageId is the page being edited, which
// page choosers must not offer.
export function BlockEditor({
  view,
  value,
  onChange,
  excludePageId = 0,
}: {
  view: BlockView;
  value: any;
  onChange: (v: any) => void;
  excludePageId?: number;
}) {
  const v = value ?? {};
  const newest = useLatest(v);
  const setPart = (part: Record<string, any>) => onChange((newest.current = { ...newest.current, ...part }));
  const custom = useBlockEditor(view.type);
  if (custom) return <ExtensionEditor spec={custom} value={value} onChange={onChange} />;

  switch (view.kind) {
    case "text":
    case "email":
    case "url":
    case "regex":
    case "textarea":
    case "number":
    case "decimal":
    case "checkbox":
    case "date":
    case "time":
    case "datetime":
      return <PrimitiveEditor kind={view.kind} value={value} onChange={onChange} view={view} />;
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
        <Select aria-label={view.label} className="mt-1 w-full" name={`choice-${view.type}`} value={typeof v === "string" ? v : ""} placeholder="— Choose —" onChange={(nv) => onChange(String(nv ?? ""))}>
          <SelectList options={view.options ?? []} />
        </Select>
      );
    case "multi_choice": {
      const values: string[] = Array.isArray(v) ? v : [];
      return (
        <div className="mt-1 flex flex-wrap gap-3">
          {(view.options ?? []).map((o) => (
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
      const fieldValues = (view.fields ?? []).map((f: BlockField) => {
        // Not the declared default: it is for new blocks, and is not what the site shows.
        return v[f.name] ?? (f.block ? defaultBlockValue(f.block.kind) : undefined);
      });
      return (
        <div className="mt-1 space-y-3">
          {(view.fields ?? []).map((f: BlockField, i: number) => (
            <div key={f.name}>
              <Label className="block text-sm font-medium">{f.label}</Label>
              {f.kind ? (
                <PrimitiveEditor kind={f.kind} value={fieldValues[i]} onChange={(nv) => setPart({ [f.name]: nv })} name={f.label} />
              ) : f.block ? (
                <BlockEditor
                  view={{ ...f.block, label: f.label }}
                  value={fieldValues[i]}
                  onChange={(nv) => setPart({ [f.name]: nv })}
                  excludePageId={excludePageId}
                />
              ) : null}
            </div>
          ))}
        </div>
      );
    case "stream":
      return (
        <StreamEditor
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
