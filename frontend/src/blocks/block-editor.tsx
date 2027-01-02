// The editor of one block, or of a field inside one, by its kind.

import { Description, Input, Label, Select } from "@heroui/react";
import { MediaChooser } from "./media-chooser";
import { PageChooser } from "./page-chooser";
import { RawJsonEditor } from "./rawjson";
import { RefList } from "./ref-list";
import { RichTextEditor } from "./richtext";
import { SnippetChooser } from "./snippet-chooser";
import { RefusedPart, StreamEditor } from "./stream-editor";
import { defaultBlockValue, initialBlockValue } from "./streamfield";
import { ExtensionEditor, useBlockEditor } from "../extension-hosts";
import { FieldName, SelectList, Ticks } from "../form-layout";
import { useLatest } from "../hooks";
import type { BlockField, BlockView } from "../types";
import { MutedText } from "../ui";
import { VALUE_KINDS, ValueControl } from "../value-control";

type Props = {
  view: BlockView;
  value: any;
  onChange: (v: any) => void;
  field?: BlockField; // the one of a struct that it is for
};

// BlockEditor picks the editor by view.kind. A field shows its label, which a block of its own
// has in its head.
export function BlockEditor(props: Props) {
  const { view, value, onChange, field } = props;
  const custom = useBlockEditor(view.type);
  const help = field?.help && <Description>{field.help}</Description>;
  if (!custom && VALUE_KINDS.includes(view.kind)) {
    return <ValueControl kind={view.kind} value={value} onChange={onChange} limits={view} {...(field ? { label: <FieldName of={field} />, help } : { title: view.label })} />;
  }
  // Without it a screen reader would say "Choose image", and not for what.
  const group = custom || !NAMED.includes(view.kind) ? { role: "group", "aria-label": view.label } : {};
  return (
    <div {...group}>
      {field && (
        <Label elementType="span" className="block text-sm font-medium">
          <FieldName of={field} />
        </Label>
      )}
      {custom ? <ExtensionEditor spec={custom} value={value} onChange={onChange} /> : <KindEditor {...props} />}
      {help}
    </div>
  );
}

const NAMED = ["rich_text", "raw_html", "embed", "choice"]; // their control has the name itself

const NONE = "__none__"; // an empty key is not possible

function KindEditor({ view, value, onChange, field }: Props) {
  const isOld = view.kind === "struct" && (typeof value !== "object" || Array.isArray(value)); // it was a text or a list, before the project had this struct
  const v = isOld ? {} : (value ?? {});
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
    case "choice": {
      const chosen = typeof v === "object" ? "" : String(v); // a number is stored as one
      const offered = [...(field?.required ? [] : [{ value: NONE, label: field ? "None" : "— Choose —" }]), ...(view.options ?? [])];
      if (chosen && !offered.some((o) => o.value === chosen)) offered.push({ value: chosen, label: chosen });
      return (
        <Select aria-label={view.label} className="mt-1 w-full" name={`choice-${view.type}`} placeholder="— Choose —" value={chosen || (field?.required ? null : NONE)} onChange={(next) => onChange(next === NONE ? "" : String(next))}>
          <SelectList options={offered} />
        </Select>
      );
    }
    case "multi_choice":
      return <Ticks options={view.options ?? []} limits={view} values={Array.isArray(v) ? v.map(String) : []} onChange={onChange} />;
    case "list":
      return (
        <RefList
          of={view.of?.replace("_chooser", "") ?? ""}
          ids={Array.isArray(v) ? v.map(Number) : []}
          onChange={onChange}
          label={view.label}
          limits={view}
          formats={view.document_types ?? view.image_types}
          types={view.page_types}
          table={view.snippet_types?.[0]}
          tagBy={view.tag_by}
        />
      );
    case "page_chooser":
      return <PageChooser value={typeof v === "number" ? v : 0} onChange={onChange} types={view.page_types} liveOnly />;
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
      if (!view.fields?.length) return <MutedText>There is nothing to fill in here.</MutedText>;
      return (
        <div className="mt-1 space-y-4">
          {view.fields.map((f: BlockField) => (
            <RefusedPart key={f.name} label={f.label}>
              <BlockEditor
                field={f}
                view={{ ...(f.block ?? { type: "", kind: f.kind ?? "" }), label: f.label }}
                // Not the declared default: it is for new blocks, and is not what the site shows. Of a block that may be missing it shows neither.
                value={v[f.name] ?? (f.block && (f.optional ? (f.default ?? initialBlockValue(f.block)) : defaultBlockValue(f.block.kind)))}
                onChange={(nv) => setPart({ [f.name]: nv })}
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
        />
      );
    default:
      return <RawJsonEditor value={v} onChange={onChange} />;
  }
}
