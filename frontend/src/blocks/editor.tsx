// The recursive block editors. BlockEditor dispatches on a block's editor
// kind; StreamEditor renders the ordered card list with add/remove/reorder.
// They live in one file because they reference each other (a stream block
// contains blocks, and blocks can contain streams).
//
// Controls are HeroUI v3 components: Button for actions, Select/ListBox with
// sections for the "add block" picker.

import { useMemo, useState } from "react";
import { Button, Checkbox, Header, Input, Label, ListBox, Select } from "@heroui/react";
import type { BlockField, BlockView } from "../types";
import { PrimitiveEditor } from "./primitives";
import { RichTextEditor } from "./richtext";
import { PageChooser, MediaChooser, SnippetChooser } from "./choosers";
import { RawJsonEditor } from "./rawjson";
import { initialBlockValue, type StreamItem } from "./streamfield";
import { ChevronDownIcon, ChevronUpIcon, CloseIcon } from "../icons";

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
      // `view` carries declared min/max/step for number blocks.
      return <PrimitiveEditor kind={view.kind} value={v.value} onChange={(nv) => onChange({ ...v, value: nv })} view={view} />;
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
          aria-label="Raw HTML"
          className="mt-1 min-h-24 w-full rounded-lg border border-border bg-field p-3 font-mono text-xs text-foreground"
          value={typeof v.html === "string" ? v.html : ""}
          onChange={(e) => onChange({ ...v, html: e.target.value })}
        />
      );
    case "embed":
      return (
        <Input
          type="url"
          aria-label="Embed URL"
          className="mt-1 w-full"
          placeholder="https://www.youtube.com/watch?v=…"
          value={typeof v.url === "string" ? v.url : ""}
          onChange={(e) => onChange({ ...v, url: e.target.value })}
        />
      );
    case "choice":
      return (
        <Select className="mt-1 w-full" name={`choice-${view.type}`} value={typeof v.value === "string" ? v.value : ""} placeholder="— Choose —" onChange={(nv) => onChange({ ...v, value: String(nv ?? "") })}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {(view.options ?? []).map((o) => (
                <ListBox.Item key={o.value} id={o.value} textValue={o.label}>
                  {o.label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      );
    case "multi_choice": {
      const values: string[] = Array.isArray(v.values) ? v.values : [];
      return (
        <div className="mt-1 flex flex-wrap gap-3">
          {(view.options ?? []).map((o) => (
            <Checkbox key={o.value} isSelected={values.includes(o.value)} onChange={(b) => {
              const next = b ? [...values, o.value] : values.filter((x) => x !== o.value);
              onChange({ ...v, values: next });
            }}>
              <Checkbox.Content>
                <Checkbox.Control>
                  <Checkbox.Indicator />
                </Checkbox.Control>
                {o.label}
              </Checkbox.Content>
            </Checkbox>
          ))}
        </div>
      );
    }
    case "page_chooser":
      return <PageChooser value={v.page_id ?? 0} onChange={(id) => onChange({ ...v, page_id: id })} />;
    case "document_chooser":
      return <MediaChooser kind="document" value={v.document_id ?? 0} onChange={(id) => onChange({ ...v, document_id: id })} />;
    case "image_chooser":
      return <MediaChooser value={v.image_id ?? 0} onChange={(id) => onChange({ ...v, image_id: id })} />;
    case "snippet_chooser":
      return (
        <SnippetChooser
          value={{ type: typeof v.snippet_type === "string" ? v.snippet_type : "", id: v.snippet_id ?? 0 }}
          onChange={(type, id) => onChange({ ...v, snippet_type: type, snippet_id: id })}
          types={view.snippet_types}
        />
      );
    case "struct":
      // Per-field value: stored wins; then a declared default; then the
      // nested block's own initial shape. Primitives without either render
      // empty, as before.
      const fieldValues = (view.fields ?? []).map((f: BlockField) => {
        if (v[f.name] !== undefined && v[f.name] !== null) return v[f.name];
        if (f.default !== undefined && f.default !== null) return f.default;
        if (f.block) return initialBlockValue(f.block);
        return undefined;
      });
      return (
        <div className="mt-1 space-y-3">
          {(view.fields ?? []).map((f: BlockField, i: number) => (
            <div key={f.name}>
              <Label className="block text-sm font-medium">{f.label}</Label>
              {f.kind ? (
                <PrimitiveEditor kind={f.kind} value={fieldValues[i]} onChange={(nv) => onChange({ ...v, [f.name]: nv })} />
              ) : f.block ? (
                <BlockEditor
                  view={f.block}
                  value={fieldValues[i]}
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

// Block-level controls (move up/down, remove). HeroUI sizes a small button as a
// rounded *rectangle*; these are icon-only, so they are forced square and fully
// round, and share one flat chip so the trio reads as a single control group.
function IconBtn({
  label,
  icon,
  danger,
  disabled,
  onClick,
}: {
  label: string;
  icon: React.ReactNode;
  danger?: boolean;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <span className="inline-flex" title={label}>
      <Button
        type="button"
        size="sm"
        variant={danger ? "danger-soft" : "tertiary"}
        className="size-8 min-w-8 rounded-full p-0"
        aria-label={label}
        isDisabled={disabled}
        onPress={onClick}
      >
        {icon}
      </Button>
    </span>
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
    onChange([...items, { type: view.type, value: initialBlockValue(view) }]);
  };

  const removeAt = (i: number) => onChange(items.filter((_, j) => j !== i));

  const move = (from: number, to: number) => {
    if (to < 0 || to >= items.length || from === to) return;
    const next = [...items];
    const [it] = next.splice(from, 1);
    next.splice(to, 0, it);
    onChange(next);
  };

  const picked = allowed.find((b) => b.type === pickType);

  return (
    <div className={nested ? "" : "mt-1"}>
      {items.length === 0 && (
        <div className="rounded-xl border border-dashed border-border bg-surface-secondary p-4 text-sm text-muted">
          No blocks yet — pick a block type below to add one.
        </div>
      )}
      <ol className="space-y-3">
        {items.map((item, i) => {
          const view = allowed.find((b) => b.type === item.type);
          const isOver = overIndex === i && dragIndex !== null && dragIndex !== i;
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
              className={`rounded-xl border bg-surface p-3 shadow-sm ${isOver ? "border-accent ring-2 ring-accent-soft" : "border-border"}`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-2 text-sm font-semibold">
                  <span
                    className={`select-none text-muted ${dragIndex === i ? "cursor-grabbing" : "cursor-grab"}`}
                    title="Drag to reorder"
                    aria-hidden="true"
                  >
                    ⠿
                  </span>
                  <span className="truncate">{view?.label ?? item.type}</span>
                  {view?.category && <span className="shrink-0 text-xs font-normal text-muted">{view.category}</span>}
                </span>
                <span className="flex shrink-0 items-center gap-1">
                  <IconBtn label="Move up" icon={<ChevronUpIcon className="size-4" />} disabled={i === 0} onClick={() => move(i, i - 1)} />
                  <IconBtn
                    label="Move down"
                    icon={<ChevronDownIcon className="size-4" />}
                    disabled={i === items.length - 1}
                    onClick={() => move(i, i + 1)}
                  />
                  <IconBtn label="Remove block" icon={<CloseIcon className="size-4" />} danger onClick={() => removeAt(i)} />
                </span>
              </div>
              {view ? (
                <BlockEditor
                  view={view}
                  value={item.value ?? initialBlockValue(view)}
                  onChange={(nv) => {
                    const next = [...items];
                    next[i] = { type: item.type, value: nv };
                    onChange(next);
                  }}
                />
              ) : (
                <p className="mt-2 text-xs text-danger">Unknown block type “{item.type}”</p>
              )}
            </li>
          );
        })}
      </ol>
      <div className={`flex flex-wrap items-center gap-2 ${nested ? "mt-3" : "mt-4"}`}>
        <Select className="w-auto min-w-48" name="block-type" value={pickType} onChange={(v) => setPickType(String(v ?? ""))}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {byCategory.map(([cat, list]) => (
                <ListBox.Section key={cat}>
                  <Header>{cat}</Header>
                  {list.map((b) => (
                    <ListBox.Item key={b.type} id={b.type} textValue={b.label}>
                      {b.label}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox.Section>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
        <Button type="button" size="sm" variant="secondary" onPress={addBlock}>
          Add block
        </Button>
        {picked?.description && <span className="text-xs text-muted">{picked.description}</span>}
      </div>
    </div>
  );
}
