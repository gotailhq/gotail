// Chooser block editors: page, media (image/document) and snippet pickers.

import { useEffect, useState } from "react";
import { inputClass } from "../fields";
import { api } from "../api";
import { fetchPages, fetchMedia, fetchSnippetTypes, useAsync, type SnippetRow } from "./chooserdata";

export function PageChooser({ value, onChange }: { value: number; onChange: (id: number) => void }) {
  const { data, error } = useAsync(fetchPages);
  if (error) return <p className="mt-1 text-xs text-red-600">{error}</p>;
  const pages = data ?? [];
  const selected = pages.find((p) => p.id === value);
  return (
    <div className="mt-1">
      <select
        className={inputClass}
        value={String(value)}
        onChange={(e) => onChange(Number(e.target.value))}
      >
        <option value="0">— Choose page —</option>
        {pages.map((p) => (
          <option key={p.id} value={p.id}>
            {p.title}
            {p.live ? "" : " (unpublished)"}
          </option>
        ))}
      </select>
      {selected?.url && (
        <a className="mt-1 inline-block text-xs text-blue-600 hover:underline" href={selected.url}>
          View page
        </a>
      )}
    </div>
  );
}

export function MediaChooser({ value, onChange }: { value: number; onChange: (id: number) => void }) {
  const { data, error } = useAsync(fetchMedia);
  if (error) return <p className="mt-1 text-xs text-red-600">{error}</p>;
  const images = data ?? [];
  const selected = images.find((i) => i.id === value);
  return (
    <div className="mt-1">
      <select
        className={inputClass}
        value={String(value)}
        onChange={(e) => onChange(Number(e.target.value))}
      >
        <option value="0">— Choose image —</option>
        {images.map((i) => (
          <option key={i.id} value={i.id}>
            {i.title || `Image #${i.id}`} ({i.width}×{i.height})
          </option>
        ))}
      </select>
      {selected && (
        <img src={selected.file_url} alt={selected.title} className="mt-2 max-h-40 rounded-lg border border-slate-200" />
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

  if (error) return <p className="mt-1 text-xs text-red-600">{error}</p>;
  const typeList = types ?? [];
  return (
    <div className="mt-1 space-y-2">
      <select className={inputClass} value={value.type} onChange={(e) => onChange(e.target.value, 0)}>
        <option value="">— Choose snippet type —</option>
        {typeList.map((t) => (
          <option key={t.table} value={t.table}>
            {t.display_name}
          </option>
        ))}
      </select>
      {value.type && (
        <select
          className={inputClass}
          value={String(value.id)}
          onChange={(e) => onChange(value.type, Number(e.target.value))}
        >
          <option value="0">— Choose snippet —</option>
          {rows.map((r) => (
            <option key={r.id} value={r.id}>
              {r.label}
            </option>
          ))}
        </select>
      )}
    </div>
  );
}
