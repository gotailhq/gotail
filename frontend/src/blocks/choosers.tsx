// Chooser block editors: page, media (image/document) and snippet pickers.
// Built on HeroUI v3 Select/ListBox controls.

import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { ListBox, Select } from "@heroui/react";
import { api } from "../api";
import { FileIcon } from "../icons";
import { fetchPages, fetchMedia, fetchDocuments, fetchSnippetTypes, useAsync, type SnippetRow } from "./chooserdata";

export function PageChooser({ value, onChange }: { value: number; onChange: (id: number) => void }) {
  const { data, error } = useAsync(fetchPages);
  if (error) return <p className="mt-1 text-xs text-danger">{error}</p>;
  const pages = data ?? [];
  const selected = pages.find((p) => p.id === value);
  return (
    <div className="mt-1">
      <Select className="w-full" name="page" value={String(value)} placeholder="— Choose page —" onChange={(v) => onChange(Number(v))}>
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox>
            <ListBox.Item id="0" textValue="Choose page">
              — Choose page —
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {pages.map((p) => (
              <ListBox.Item key={p.id} id={String(p.id)} textValue={p.title}>
                {p.title}
                {p.live ? "" : " (unpublished)"}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
      {selected?.url && (
        <a className="mt-1 inline-block text-xs text-accent hover:underline" href={selected.url} target="_blank" rel="noopener noreferrer">
          View page
        </a>
      )}
    </div>
  );
}

// One media choice as shown in a chooser list; images carry dimensions,
// documents do not.
type MediaChoice = { id: number; title: string; file_url: string; width?: number; height?: number };

function extOf(url: string) {
  const i = url.lastIndexOf(".");
  return i > 0 ? url.slice(i + 1).toUpperCase() : "";
}

// kind decides the library and the wording: a document field must not offer
// to "choose image", and vice versa.
export function MediaChooser({ value, onChange, kind = "image" }: { value: number; onChange: (id: number) => void; kind?: "image" | "document" }) {
  const isDoc = kind === "document";
  const { data, error } = useAsync(isDoc ? fetchDocuments : fetchMedia);
  if (error) return <p className="mt-1 text-xs text-danger">{error}</p>;
  const items: MediaChoice[] = (data ?? []) as MediaChoice[];
  const selected = items.find((i) => i.id === value);
  const noun = isDoc ? "file" : "image";
  return (
    <div className="mt-1">
      <Select className="w-full" name="media" value={String(value)} placeholder={`— Choose ${noun} —`} onChange={(v) => onChange(Number(v))}>
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox>
            <ListBox.Item id="0" textValue={`Choose ${noun}`}>
              — Choose {noun} —
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {items.map((i) => (
              <ListBox.Item key={i.id} id={String(i.id)} textValue={i.title || `${noun} #${i.id}`}>
                {i.title || `${noun} #${i.id}`}
                {!isDoc && i.width ? ` (${i.width}×${i.height})` : ""}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
      {selected && !isDoc && (
        <img src={selected.file_url} alt={selected.title} className="mt-2 max-h-40 rounded-lg border border-border" />
      )}
      {selected && isDoc && (
        <a
          className="mt-2 inline-flex items-center gap-1.5 text-xs text-accent hover:underline"
          href={selected.file_url}
          target="_blank"
          rel="noopener noreferrer"
        >
          <FileIcon className="size-3.5" />
          {extOf(selected.file_url) || "FILE"} · Download
        </a>
      )}
      {data && items.length === 0 && (
        <p className="mt-1 text-xs text-muted">
          The library is empty —{" "}
          <Link to={isDoc ? "/documents" : "/media"} className="text-accent hover:underline">
            upload a {noun}
          </Link>{" "}
          first.
        </p>
      )}
    </div>
  );
}

export function SnippetChooser({
  value,
  onChange,
}: {
  value: { type: string; id: number };
  onChange: (type: string, id: number) => void;
}) {
  const { data: types, error } = useAsync(fetchSnippetTypes);
  const [rows, setRows] = useState<SnippetRow[]>([]);

  // Load the snippet list for the chosen type.
  useEffect(() => {
    if (!value.type) {
      setRows([]);
      return;
    }
    let alive = true;
    api
      .get<{ rows: { id: number; cells: string[] }[] }>("/snippets/" + value.type)
      .then((d) => {
        if (alive) setRows(d.rows.map((r) => ({ id: r.id, label: r.cells.join(" ") || `#${r.id}` })));
      })
      .catch(() => {
        if (alive) setRows([]);
      });
    return () => {
      alive = false;
    };
  }, [value.type]);

  if (error) return <p className="mt-1 text-xs text-danger">{error}</p>;
  const typeList = types ?? [];
  return (
    <div className="mt-1 space-y-2">
      <Select
        className="w-full"
        name="snippet-type"
        value={value.type || "__none__"}
        placeholder="— Choose snippet type —"
        onChange={(v) => {
          const t = String(v ?? "");
          onChange(t === "__none__" ? "" : t, 0);
        }}
      >
        <Select.Trigger>
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover>
          <ListBox>
            <ListBox.Item id="__none__" textValue="Choose snippet type">
              — Choose snippet type —
              <ListBox.ItemIndicator />
            </ListBox.Item>
            {typeList.map((t) => (
              <ListBox.Item key={t.table} id={t.table} textValue={t.display_name}>
                {t.display_name}
                <ListBox.ItemIndicator />
              </ListBox.Item>
            ))}
          </ListBox>
        </Select.Popover>
      </Select>
      {value.type && (
        <Select className="w-full" name="snippet" value={String(value.id)} placeholder="— Choose snippet —" onChange={(v) => onChange(value.type, Number(v))}>
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              <ListBox.Item id="0" textValue="Choose snippet">
                — Choose snippet —
                <ListBox.ItemIndicator />
              </ListBox.Item>
              {rows.map((r) => (
                <ListBox.Item key={r.id} id={String(r.id)} textValue={r.label}>
                  {r.label}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
        </Select>
      )}
    </div>
  );
}
