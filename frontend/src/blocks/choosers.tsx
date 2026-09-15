// Chooser block editors: page, media (image/document) and snippet pickers.
// Wagtail-style: the field shows the current choice as a card (thumbnail or
// glyph, title, context line) with a "Choose/Change" button that opens a
// searchable, paginated modal; picking an item confirms it.

import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Button, ListBox, Select } from "@heroui/react";
import {
  fetchDocumentItem,
  fetchDocumentsPaged,
  fetchMediaItem,
  fetchMediaPaged,
  fetchPageItem,
  fetchPagesPaged,
  fetchSnippetItem,
  fetchSnippetRowsPaged,
  fetchSnippetTypes,
  type PageChoice,
  type SnippetRow,
  type SnippetType,
} from "./chooserdata";
import { ChooseModal } from "./chooser-modal";
import type { MediaDocument, MediaImage } from "../types";
import { CloseIcon, FileIcon, PagesIcon, SnippetIcon } from "../icons";
import { IconAction } from "../ui";

// The trigger card: what the field shows when no modal is open.
function ChooserCard({
  icon,
  thumbnail,
  title,
  subtitle,
  actionLabel,
  onOpen,
  onClear,
}: {
  icon: React.ReactNode;
  thumbnail?: string;
  title: string;
  subtitle?: string;
  actionLabel: string;
  onOpen: () => void;
  onClear?: () => void;
}) {
  return (
    <div className="mt-1 flex items-center gap-3 rounded-lg border border-border bg-surface-secondary p-2.5">
      {thumbnail ? (
        <img src={thumbnail} alt="" className="size-10 shrink-0 rounded-md object-cover" />
      ) : (
        <span className="grid size-10 shrink-0 place-items-center rounded-md bg-surface text-muted">{icon}</span>
      )}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{title}</p>
        {subtitle && <p className="truncate text-xs text-muted">{subtitle}</p>}
      </div>
      <Button size="sm" variant="secondary" onPress={onOpen}>
        {actionLabel}
      </Button>
      {onClear && <IconAction label="Clear selection" icon={<CloseIcon className="size-4" />} onPress={onClear} />}
    </div>
  );
}

function extOf(url: string) {
  const i = url.lastIndexOf(".");
  return i > 0 ? url.slice(i + 1).toUpperCase() : "";
}

// Resolves the currently chosen item so the card can show its title and
// context without loading the whole library.
function useSelectedItem(value: number, loader: (id: number) => Promise<unknown>): unknown {
  const [sel, setSel] = useState<unknown>(null);
  useEffect(() => {
    if (!value) {
      setSel(null);
      return;
    }
    let alive = true;
    loader(value)
      .then((p) => {
        if (alive) setSel(p);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [value, loader]);
  return sel;
}

export function PageChooser({ value, onChange }: { value: number; onChange: (id: number) => void }) {
  const [open, setOpen] = useState(false);
  const sel = useSelectedItem(value, fetchPageItem) as PageChoice | null;

  const fetcher = useMemo(() => (q: string, page: number) => fetchPagesPaged(q, page).then((res) => ({ items: res.items, total: res.total })), []);

  return (
    <div>
      <ChooserCard
        icon={<PagesIcon className="size-5" />}
        title={sel?.title ?? `Page #${value}`}
        subtitle={sel?.url}
        actionLabel={value ? "Change page" : "Choose page"}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="page"
        fetcher={fetcher}
        initialId={value}
        emptyHint={
          <span className="mt-1 block">
            <Link to="/pages" className="text-accent hover:underline">
              Add a page from the Pages section.
            </Link>
          </span>
        }
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}

type MediaChoice = { id: number; title: string; file_url: string; width?: number; height?: number; size_kb?: string };

export function MediaChooser({
  value,
  onChange,
  kind = "image",
}: {
  value: number;
  onChange: (id: number) => void;
  kind?: "image" | "document";
}) {
  const isDoc = kind === "document";
  const noun = isDoc ? "document" : "image";
  const [open, setOpen] = useState(false);
  const loader = useMemo(() => (isDoc ? fetchDocumentItem : fetchMediaItem), [isDoc]);
  const sel = useSelectedItem(value, loader) as MediaChoice | null;

  // kind decides the library and the wording: a document field must not offer
  // to "choose image", and vice versa.
  const fetcher = useMemo(() => {
    const toItem = (i: MediaImage | MediaDocument) => ({
      id: i.id,
      title: i.title || `${noun} #${i.id}`,
      subtitle: isDoc ? `${extOf(i.file_url)} · ${i.size_kb}` : "width" in i && i.width ? `${i.width}×${i.height} · ${i.size_kb}` : i.size_kb,
      thumbnail: isDoc ? undefined : i.file_url,
    });
    if (isDoc) {
      return (q: string, page: number) => fetchDocumentsPaged(q, page).then((res) => ({ items: res.items.map(toItem), total: res.total }));
    }
    return (q: string, page: number) => fetchMediaPaged(q, page).then((res) => ({ items: res.items.map(toItem), total: res.total }));
  }, [isDoc, noun]);

  return (
    <div>
      <ChooserCard
        icon={<FileIcon className="size-5" />}
        thumbnail={isDoc ? undefined : sel?.file_url}
        title={sel ? sel.title || `${noun} #${value}` : `${noun[0].toUpperCase()} #${value}`}
        subtitle={
          isDoc
            ? sel
              ? `${extOf(sel.file_url)} · ${sel.size_kb}`
              : undefined
            : sel
              ? sel.width
                ? `${sel.width}×${sel.height}`
                : undefined
              : undefined
        }
        actionLabel={value ? `Change ${noun}` : `Choose ${noun}`}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun={noun}
        fetcher={fetcher}
        initialId={value}
        emptyHint={
          <span className="mt-1 block">
            <Link to={isDoc ? "/documents" : "/media"} className="text-accent hover:underline">
              Upload from the {isDoc ? "Documents" : "Images"} section.
            </Link>
          </span>
        }
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}

export function SnippetChooser({
  value,
  onChange,
  types,
}: {
  value: { type: string; id: number };
  onChange: (type: string, id: number) => void;
  types?: string[];
}) {
  // Registered snippet ref blocks pin exactly one table (Go:
  // RegisterSnippetRefBlock): the modal offers no type picker at all and the
  // type is fixed before anything is fetched. Without `types` the chooser
  // falls back to offering every registered snippet type.
  const pinned = types && types.length > 0 ? types : undefined;
  const [open, setOpen] = useState(false);
  // The modal keeps its own type state while open so switching types does not
  // fight the parent re-render; it resyncs from value each time it opens.
  const [type, setType] = useState(pinned?.length === 1 ? pinned[0] : value.type);
  useEffect(() => {
    if (open) setType(pinned?.length === 1 ? pinned[0] : value.type);
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps

  const loader = useMemo(() => (id: number) => fetchSnippetItem(value.type, id), [value.type]);
  const sel = useSelectedItem(value.id, loader) as SnippetRow | null;

  const [allTypes, setAllTypes] = useState<SnippetType[]>([]);
  useEffect(() => {
    let alive = true;
    fetchSnippetTypes()
      .then((t) => {
        if (alive) setAllTypes(t);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, []);

  const typesList = useMemo(
    () => (pinned ? allTypes.filter((t) => pinned.includes(t.table)) : allTypes),
    [allTypes, pinned]
  );

  const typeName = useMemo(() => typesList.find((t) => t.table === type)?.display_name ?? "", [typesList, type]);

  const fetcher = useMemo(
    () =>
      (q: string, page: number) =>
        type
          ? fetchSnippetRowsPaged(type, q, page).then((res) => ({
              items: res.items.map((r) => ({ id: r.id, title: r.label })),
              total: res.total,
            }))
          : Promise.resolve({ items: [], total: 0 }),
    [type]
  );

  const pickType = (t: string) => {
    setType(t);
    onChange(t, 0);
  };

  // The type picker only exists when more than one type is offered; a single
  // pinned table means the modal lists that type's snippets directly.
  const showTypePicker = !pinned || pinned.length > 1;
  const clearType = pinned?.length === 1 ? pinned[0] : value.type;

  return (
    <div>
      <ChooserCard
        icon={<SnippetIcon className="size-5" />}
        title={sel?.label ?? (value.id ? `Snippet #${value.id}` : "Choose snippet")}
        subtitle={typeName || undefined}
        actionLabel={value.type && value.id ? "Change snippet" : "Choose snippet"}
        onOpen={() => setOpen(true)}
        onClear={clearType && value.id ? () => onChange(clearType, 0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="snippet"
        fetcher={fetcher}
        initialId={value.id}
        toolbar={
          showTypePicker ? (
            <Select className="w-full" name="snippet-type" value={type || "__none__"} placeholder="— Choose snippet type —" onChange={(v) => pickType(String(v ?? "") === "__none__" ? "" : String(v))}>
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
                  {typesList.map((t) => (
                    <ListBox.Item key={t.table} id={t.table} textValue={t.display_name}>
                      {t.display_name}
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                  ))}
                </ListBox>
              </Select.Popover>
            </Select>
          ) : undefined
        }
        emptyHint={<span className="mt-1 block">{type ? "No snippets of this type yet." : "Pick a snippet type above."}</span>}
        onPick={(id) => onChange(type, id)}
      />
    </div>
  );
}

// Fixed-type picker for typed snippet ref fields in page/snippet forms.
export function SnippetPicker({ table, value, onChange }: { table: string; value: number; onChange: (id: number) => void }) {
  const [open, setOpen] = useState(false);
  const loader = useMemo(() => (id: number) => fetchSnippetItem(table, id), [table]);
  const sel = useSelectedItem(value, loader) as SnippetRow | null;

  const [typeName, setTypeName] = useState("");
  useEffect(() => {
    let alive = true;
    fetchSnippetTypes()
      .then((types) => {
        if (alive) setTypeName(types.find((t) => t.table === table)?.display_name ?? "");
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [table]);

  const fetcher = useMemo(
    () => (q: string, page: number) =>
      fetchSnippetRowsPaged(table, q, page).then((res) => ({
        items: res.items.map((r) => ({ id: r.id, title: r.label })),
        total: res.total,
      })),
    [table]
  );

  return (
    <div>
      <ChooserCard
        icon={<SnippetIcon className="size-5" />}
        title={sel?.label ?? `Snippet #${value}`}
        subtitle={typeName || undefined}
        actionLabel={value ? "Change snippet" : "Choose snippet"}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="snippet"
        fetcher={fetcher}
        initialId={value}
        emptyHint={<span className="mt-1 block">No snippets of this type yet.</span>}
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}
