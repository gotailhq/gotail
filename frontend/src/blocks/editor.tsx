// The recursive block editors. BlockEditor dispatches on a block's editor
// kind; StreamEditor renders the ordered card list with add/remove/reorder.
// They live in one file because they reference each other (a stream block
// contains blocks, and blocks can contain streams).

import { useMemo, useState } from "react";
import type { BlockField, BlockView } from "../types";
import { inputClass } from "../fields";
import { btnGhost } from "../ui";
import { PrimitiveEditor } from "./primitives";
import { RichTextEditor } from "./richtext";
import { PageChooser, MediaChooser, SnippetChooser } from "./choosers";
import { RawJsonEditor } from "./rawjson";
import { defaultBlockValue, type StreamItem } from "./streamfield";

// ---------------------------------------------------------------------------
// One block's editor, dispatched on its BlockView kind
// ---------------------------------------------------------------------------

export function BlockEditor({ view, value, onChange }: { view: BlockView; value: any; onChange: (v: any) => void }) {
  const v = value ?? {};
  switch (view.kind) {
    case "text":
    case "email":
    case "url":
    case "regex":
    case "textarea":
    case "number":
    case "checkbox":
    case "date":
    case "time":
    case "datetime":
      return <PrimitiveEditor kind={view.kind} value={v.value} onChange={(nv) => onChange({ ...v, value: nv })} />;
    case "rich_text":
      return (
        <RichTextEditor
          html={typeof v.html === "string" ? v.html : ""}
          onChange={(h) => onChange({ ...v, html: h })}
        />
      );
    case "raw_html":
      return (
        <textarea
          className={`${inputClass} min-h-24 font-mono text-xs`}
          value={typeof v.html === "string" ? v.html : ""}
          onChange={(e) => onChange({ ...v, html: e.target.value })}
        />
      );
    case "embed":
      return (
        <input
          type="url"
          className={inputClass}
          value={typeof v.url === "string" ? v.url : ""}
          onChange={(e) => onChange({ ...v, url: e.target.value })}
        />
      );
    case "choice":
      return (
        <select
          className={inputClass}
          value={typeof v.value === "string" ? v.value : ""}
          onChange={(e) => onChange({ ...v, value: e.target.value })}
        >
          {(view.options ?? []).map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      );
    case "multi_choice": {
      const values: string[] = Array.isArray(v.values) ? v.values : [];
      return (
        <div className="mt-1 flex flex-wrap gap-3">
          {(view.options ?? []).map((o) => (
            <label key={o.value} className="flex items-center gap-1.5 text-sm text-slate-700">
              <input
                type="checkbox"
                className="h-4 w-4 rounded border-slate-300 accent-blue-600"
                checked={values.includes(o.value)}
                onChange={(e) => {
                  const next = e.target.checked ? [...values, o.value] : values.filter((x) => x !== o.value);
                  onChange({ ...v, values: next });
                }}
              />
              {o.label}
            </label>
          ))}
        </div>
      );
    }
    case "page_chooser":
      return <PageChooser value={v.page_id ?? 0} onChange={(id) => onChange({ ...v, page_id: id })} />;
    case "document_chooser":
      return <MediaChooser value={v.document_id ?? 0} onChange={(id) => onChange({ ...v, document_id: id })} />;
    case "image_chooser":
      return <MediaChooser value={v.image_id ?? 0} onChange={(id) => onChange({ ...v, image_id: id })} />;
    case "image":
      return (
        <div className="mt-1 space-y-2">
          <MediaChooser value={v.image_id ?? 0} onChange={(id) => onChange({ ...v, image_id: id })} />
          <input
            type="text"
            className={inputClass}
            placeholder="Alt text"
            value={typeof v.alt_text === "string" ? v.alt_text : ""}
            onChange={(e) => onChange({ ...v, alt_text: e.target.value })}
          />
        </div>
      );
    case "snippet_chooser":
      return (
        <SnippetChooser
          value={{ type: typeof v.snippet_type === "string" ? v.snippet_type : "", id: v.snippet_id ?? 0 }}
          onChange={(type, id) => onChange({ ...v, snippet_type: type, snippet_id: id })}
        />
      );
    case "struct":
      return (
        <div className="mt-1 space-y-3">
          {(view.fields ?? []).map((f: BlockField) => (
            <div key={f.name}>
              <label className="block text-sm font-medium text-slate-700">{f.label}</label>
              {f.kind ? (
                <PrimitiveEditor kind={f.kind} value={v[f.name]} onChange={(nv) => onChange({ ...v, [f.name]: nv })} />
              ) : f.block ? (
                <BlockEditor
                  view={f.block}
                  value={v[f.name] ?? defaultBlockValue(f.block.kind)}
                  onChange={(nv) => onChange({ ...v, [f.name]: nv })}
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
          onChange={(items) => onChange({ ...v, items })}
          nested
        />
      );
    default:
      return <RawJsonEditor value={v} onChange={onChange} />;
  }
}

// ---------------------------------------------------------------------------
// The stream editor: ordered block cards with add / remove / reorder
// ---------------------------------------------------------------------------

function IconBtn({
  label,
  title,
  danger,
  disabled,
  onClick,
}: {
  label: string;
  title?: string;
  danger?: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      title={title ?? label}
      aria-label={label}
      disabled={disabled}
      className={`rounded border px-1.5 py-0.5 text-xs ${
        danger ? "border-red-300 bg-white text-red-600 hover:bg-red-50" : "border-slate-300 bg-white text-slate-600 hover:bg-slate-100"
      } disabled:cursor-not-allowed disabled:opacity-40`}
      onClick={onClick}
    >
      {label}
    </button>
  );
}

export function StreamEditor({
  allowed,
  items,
  onChange,
  nested = false,
}: {
  allowed: BlockView[];
  items: StreamItem[];
  onChange: (items: StreamItem[]) => void;
  nested?: boolean;
}) {
  const [pickType, setPickType] = useState(allowed[0]?.type ?? "");
  const [dragIndex, setDragIndex] = useState<number | null>(null);
  const [overIndex, setOverIndex] = useState<number | null>(null);

  // Allowed types grouped by category for the "add block" picker.
  const byCategory = useMemo(() => {
    const m = new Map<string, BlockView[]>();
    for (const b of allowed) {
      const cat = b.category || "Other";
      const arr = m.get(cat) ?? [];
      arr.push(b);
      m.set(cat, arr);
    }
    return [...m.entries()];
  }, [allowed]);

  const addBlock = () => {
    const view = allowed.find((b) => b.type === pickType);
    if (!view) return;
    onChange([...items, { type: view.type, value: defaultBlockValue(view.kind) }]);
  };

  const removeAt = (i: number) => onChange(items.filter((_, j) => j !== i));

  const move = (from: number, to: number) => {
    if (to < 0 || to >= items.length || from === to) return;
    const next = [...items];
    const [it] = next.splice(from, 1);
    next.splice(to, 0, it);
    onChange(next);
  };

  return (
    <div className={nested ? "" : "mt-1"}>
      {items.length === 0 && (
        <div className="rounded-lg border border-dashed border-slate-300 bg-slate-50 p-4 text-sm text-slate-500">
          No blocks yet — pick a block type below to add one.
        </div>
      )}
      <ol className="space-y-3">
        {items.map((item, i) => {
          const view = allowed.find((b) => b.type === item.type);
          return (
            <li
              key={i}
              draggable
              onDragStart={(e) => {
                setDragIndex(i);
                e.dataTransfer.effectAllowed = "move";
              }}
              onDragOver={(e) => {
                e.preventDefault();
                if (overIndex !== i) setOverIndex(i);
              }}
              onDrop={(e) => {
                e.preventDefault();
                if (dragIndex !== null) move(dragIndex, i);
                setDragIndex(null);
                setOverIndex(null);
              }}
              onDragEnd={() => {
                setDragIndex(null);
                setOverIndex(null);
              }}
              className={`rounded-xl border bg-white p-3 shadow-sm ${
                overIndex === i && dragIndex !== null && dragIndex !== i
                  ? "border-blue-400 ring-2 ring-blue-100"
                  : "border-slate-200"
              }`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-2 text-sm font-semibold text-slate-700">
                  <span
                    className={`select-none ${dragIndex === i ? "cursor-grabbing" : "cursor-grab"} text-slate-400`}
                    title="Drag to reorder"
                  >
                    ⠿
                  </span>
                  {view?.label ?? item.type}
                </span>
                <span className="flex items-center gap-1">
                  <IconBtn label="↑" title="Move up" disabled={i === 0} onClick={() => move(i, i - 1)} />
                  <IconBtn label="↓" title="Move down" disabled={i === items.length - 1} onClick={() => move(i, i + 1)} />
                  <IconBtn label="✕" title="Remove block" danger onClick={() => removeAt(i)} />
                </span>
              </div>
              {view ? (
                <BlockEditor
                  view={view}
                  value={item.value ?? defaultBlockValue(view.kind)}
                  onChange={(nv) => {
                    const next = [...items];
                    next[i] = { type: item.type, value: nv };
                    onChange(next);
                  }}
                />
              ) : (
                <p className="mt-2 text-xs text-red-600">Unknown block type “{item.type}”</p>
              )}
            </li>
          );
        })}
      </ol>
      <div className={`flex items-center gap-2 ${nested ? "mt-3" : "mt-4"}`}>
        <select className={`${inputClass} w-auto`} value={pickType} onChange={(e) => setPickType(e.target.value)}>
          {byCategory.map(([cat, list]) => (
            <optgroup key={cat} label={cat}>
              {list.map((b) => (
                <option key={b.type} value={b.type}>
                  {b.label}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
        <button type="button" className={`${btnGhost} !px-3 !py-1.5`} onClick={addBlock}>
          Add block
        </button>
      </div>
    </div>
  );
}
