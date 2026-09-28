// Chooser block editors: page, media (image/document) and snippet pickers.
// Wagtail-style: the field shows the current choice as a card (thumbnail or
// glyph, title, context line) with a "Choose/Change" button that opens a
// searchable, paginated modal; picking an item confirms it.

import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Button, Input, Label, ListBox, ScrollShadow, Select, TextField } from "@heroui/react";
import { api, ApiError, uploadDocument, uploadMedia } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView, MediaDocument, MediaImage, PageRow } from "../types";
import { thumbURL } from "../types";
import {
  documentItemPath,
  documentsPath,
  mediaItemPath,
  mediaPath,
  pageBrowseChoices,
  pageChoices,
  pageItemPath,
  pagesBrowsePath,
  pagesPath,
  snippetChoice,
  snippetChoices,
  snippetItemPath,
  snippetRowsPath,
  useSnippetTypes,
  type PageChoice,
  type SnippetRow,
} from "./chooserdata";
import { useApiQuery } from "../query";
import { ChooseModal } from "./chooser-modal";
import { CloseIcon, FileIcon, PagesIcon, SnippetIcon, UploadIcon } from "../icons";
import { fileSize, singularName } from "../format";
import { IconAction, MutedText } from "../ui";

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

// The extension of a file name, the way the server spells constraints: lower
// case, no dot, and the second common spelling of a format folded onto the
// first (Go: streamfield.CanonicalExt).
function canonicalExt(name: string): string {
  const i = name.lastIndexOf(".");
  const ext = (i > 0 ? name.slice(i + 1) : name).toLowerCase();
  if (ext === "jpg") return "jpeg";
  if (ext === "tif") return "tiff";
  return ext;
}

// acceptsFile reports whether a file the editor picked is one the block
// accepts. The dialog's accept attribute only filters what it lists, so a
// dragged file (or "All files") still arrives here, and uploading one would
// leave the modal holding a reference the block refuses to render.
function acceptsFile(name: string, formats: string[]): boolean {
  return formats.length === 0 || formats.includes(canonicalExt(name));
}

// fileAccept turns the block's allowed extensions into what the file dialog
// lists. The dialog matches on the file name, so the other spelling of a format
// has to be listed too, or a "jpeg" rule would hide every .jpg.
function fileAccept(formats: string[]): string | undefined {
  if (formats.length === 0) return undefined;
  const out: string[] = [];
  for (const f of formats) {
    out.push("." + f);
    if (f === "jpeg") out.push(".jpg");
    if (f === "tiff") out.push(".tif");
  }
  return out.join(",");
}

// Resolves the currently chosen item so the card can show its title and
// context without loading the whole library. It is a cached query like every
// other read (see query.tsx): two cards showing the same record, or the same
// card reopened, cost one request. An empty path (nothing chosen) asks nothing.
function useSelected<T>(path: string, pick: (data: T) => unknown): unknown {
  const { data } = useApiQuery<T>(path, { enabled: path !== "", staleTime: 5 * 60_000 });
  return data ? pick(data) : null;
}

// Inline upload area for the image/document chooser modals: a compact drag-&-
// drop zone that is always visible; once a file is chosen, the title (and alt
// text for images) fields appear below it. On upload the modal selects the
// new record and the panel resets for the next file. formats are the types the
// block accepts (empty = any), which the dialog and the drop zone both honour.
function MediaUploadPanel({
  kind,
  formats = [],
  onCreated,
}: {
  kind: "image" | "document";
  formats?: string[];
  onCreated: (id: number) => void;
}) {
  const isDoc = kind === "document";
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [dragging, setDragging] = useState(false);

  // Prefill the title from the file name, unless the editor typed one. A file
  // the block does not accept is refused here rather than uploaded: the new
  // record would be filtered out of the very list the modal is browsing.
  const pickFile = (f: File | null) => {
    if (f && !acceptsFile(f.name, formats)) {
      setFile(null);
      setError(`${f.name} is not one of the types this field accepts (${formats.join(", ")}).`);
      return;
    }
    setError("");
    setFile(f);
    if (f && !title.trim()) setTitle(f.name.replace(/\.[^.]+$/, ""));
  };

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!file || busy) return;
    setBusy(true);
    setError("");
    try {
      if (isDoc) {
        const res = await uploadDocument(file, title);
        onCreated(res.document.id);
      } else {
        const res = await uploadMedia(file, title, altText);
        onCreated(res.image.id);
      }
      setFile(null);
      setTitle("");
      setAltText("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  const noun = isDoc ? "document" : "image";

  return (
    <form onSubmit={submit} className="space-y-3">
      <div
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          pickFile(e.dataTransfer.files?.[0] ?? null);
        }}
        className={`flex flex-col items-center justify-center gap-1.5 rounded-xl border border-dashed px-4 py-4 text-center transition-colors ${
          dragging ? "border-accent bg-accent-soft" : "border-border bg-surface-secondary"
        }`}
      >
        <span className="grid size-9 place-items-center rounded-full bg-surface text-muted">
          <UploadIcon className="size-4" />
        </span>
        <p className="text-sm">
          {file ? (
            <>
              <span className="font-medium">{file.name}</span>{" "}
              <span className="text-muted">({fileSize(file.size)})</span>
            </>
          ) : formats.length > 0 ? (
            `Drag a ${noun} here, or choose a file (${formats.join(", ")} only)`
          ) : (
            `Drag a ${noun} here, or choose a file`
          )}
        </p>
        <label htmlFor={`chooser-file-${kind}`} className="cursor-pointer text-sm font-medium text-accent hover:underline">
          {file ? "Choose a different file" : "Browse files"}
        </label>
        <input
          id={`chooser-file-${kind}`}
          type="file"
          // A constrained block lists exactly what it accepts; otherwise the
          // image library is offered images and the document library anything.
          accept={isDoc ? fileAccept(formats) : (fileAccept(formats) ?? "image/*")}
          className="sr-only"
          onChange={(e) => pickFile(e.target.files?.[0] ?? null)}
        />
      </div>
      {/* A refusal from pickFile, which also covers the drop zone: the file
          dialog's accept attribute is a filter, not a rule. */}
      {!file && error && <p className="text-xs text-danger">{error}</p>}
      {file && (
        <>
          <TextField className="w-full" value={title} onChange={setTitle}>
            <Label>Title</Label>
            <Input placeholder={isDoc ? "How the document is listed in the library" : "How the image is listed in the library"} />
          </TextField>
          {!isDoc && (
            <TextField className="w-full" value={altText} onChange={setAltText}>
              <Label>Alt text</Label>
              <Input placeholder="Describe the image for screen readers" />
            </TextField>
          )}
          {error && <p className="text-xs text-danger">{error}</p>}
          <div className="flex items-center justify-end">
            <Button size="sm" variant="primary" type="submit" isPending={busy}>
              Upload
            </Button>
          </div>
        </>
      )}
    </form>
  );
}

// Inline "new snippet" panel for the snippet chooser modal: renders the
// type's own form (same Field components as the Snippets section). The
// modal's footer submits this form via its id, so the panel has no button
// row of its own. It reports the new record's id on save.
function SnippetCreatePanel({ table, onCreated }: { table: string; onCreated: (id: number) => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // The type's new-record form is a cached read like every other: opening the
  // panel for the same type twice costs one request.
  const { data, error: loadError } = useApiQuery<{ type_name: string; fields: FieldView[] }>(
    `/snippets/${table}/new`,
    { staleTime: 5 * 60_000 }
  );
  const form = useFormState(data?.fields ?? []);
  // A failed load and a failed save both speak through the one line above the
  // fields.
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await api.post<{ id: number }>(`/snippets/${table}`, formPayload(data.fields, form));
      onCreated(res.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save");
      setBusy(false);
    }
  }

  return (
    <form id="snippet-create-form" onSubmit={submit} className="space-y-3">
      {failed && <p className="text-xs text-danger">{failed}</p>}
      {/* Snippet forms have no fixed length: the fields scroll in place and
          ScrollShadow fades the edges while more content is off-screen. */}
      <ScrollShadow.Root className="max-h-90 space-y-3 pr-1">
        {data ? (
          data.fields.map((f) => <Field key={f.name} field={f} form={form} />)
        ) : (
          <MutedText>Loading the form…</MutedText>
        )}
      </ScrollShadow.Root>
    </form>
  );
}

export function PageChooser({
  value,
  onChange,
  excludeId = 0,
  types,
  liveOnly = false,
  allowRoot = false,
}: {
  value: number;
  onChange: (id: number) => void;
  // A page that must not be offered — the one being edited, on screens where
  // pointing at itself is only a way to make a mistake. The list is filtered
  // rather than the pick hidden, so the count the modal pages through stays
  // right.
  excludeId?: number;
  // What a registered page chooser accepts (Go: page_types/live_only in the
  // block description). Empty means any page, which is the plain chooser.
  types?: string[];
  liveOnly?: boolean;
  // Whether the top of the tree is an answer here (Go: allow_root on the
  // parent field). It is a page — the one holding the sites — but not one
  // anyone opens, so it is offered by name instead of as a row.
  allowRoot?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const sel = useSelected<{ rows: PageRow[] }>(value ? pageItemPath(value) : "", (d) => d.rows[0] ?? null) as
    | PageChoice
    | null;
  const topLevel = allowRoot ? { value: 0, label: "Top level", hint: "Not inside any other page" } : undefined;
  const atTopLevel = !!topLevel && value === topLevel.value;

  return (
    <div>
      <ChooserCard
        icon={<PagesIcon className="size-5" />}
        // With nothing chosen the card says so: "Page #0" is an id nobody has,
        // and it is what an empty field used to read as.
        title={atTopLevel ? topLevel.label : sel ? sel.title : value ? `Page #${value}` : "No page chosen"}
        subtitle={atTopLevel ? topLevel.hint : sel?.url}
        actionLabel={atTopLevel || value ? "Change page" : "Choose page"}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="page"
        // The restriction is asked of the server, so the counts the modal pages
        // through describe the filtered set; the one exclusion the server does
        // not know about (the page being edited) is applied to the rows.
        list={{
          path: (q, page) => pagesPath(q, page, { types, liveOnly }),
          items: (d: { rows: PageRow[]; total: number }) => pageChoices(d, excludeId),
          // Pages are shown the way the Pages screen shows them, minus its actions.
          table: true,
          // The tree behind the list: browsing walks it a level at a time, which
          // is what a site with hundreds of pages needs — a page of everything,
          // ordered by path, says nothing about where a page is.
          browse: {
            path: (parent) => pagesBrowsePath(parent),
            items: (d: { rows: PageRow[] }) => pageBrowseChoices(d, { types, liveOnly, excludeId }),
            rootLabel: "All pages",
          },
        }}
        topLevel={topLevel}
        initialId={value}
        emptyHint={
          <span className="mt-1 block">
            {types?.length ? "No pages of the types this block accepts yet. " : ""}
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

type MediaChoice = { id: number; title: string; file_url: string; thumb_url?: string; width?: number; height?: number; size_kb?: string };

export function MediaChooser({
  value,
  onChange,
  kind = "image",
  formats,
}: {
  value: number;
  onChange: (id: number) => void;
  kind?: "image" | "document";
  // What a registered chooser accepts (Go: image_types/document_types in the
  // block description: "pdf", "jpeg"). Empty means any file.
  formats?: string[];
}) {
  const isDoc = kind === "document";
  const noun = isDoc ? "document" : "image";
  const [open, setOpen] = useState(false);
  const sel = useSelected<{ images?: MediaImage[]; documents?: MediaDocument[] }>(
    value ? (isDoc ? documentItemPath(value) : mediaItemPath(value)) : "",
    (d) => d.documents?.[0] ?? d.images?.[0] ?? null
  ) as MediaChoice | null;

  // kind decides the library and the wording: a document field must not offer
  // to "choose image", and vice versa. formats narrows the listing server-side,
  // through the same MIME mapping the block's render check uses.
  const toItem = (i: MediaImage | MediaDocument) => ({
    id: i.id,
    title: i.title || `${noun} #${i.id}`,
    subtitle: isDoc ? `${extOf(i.file_url)} · ${i.size_kb}` : "width" in i && i.width ? `${i.width}×${i.height} · ${i.size_kb}` : i.size_kb,
    thumbnail: isDoc ? undefined : thumbURL(i),
  });

  return (
    <div>
      <ChooserCard
        icon={<FileIcon className="size-5" />}
        thumbnail={isDoc || !sel ? undefined : thumbURL(sel)}
        title={sel ? sel.title || `${noun} #${value}` : value ? `${noun[0].toUpperCase()} #${value}` : `No ${noun} chosen`}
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
        list={{
          path: (q, page) => (isDoc ? documentsPath(q, page, formats) : mediaPath(q, page, formats)),
          // The two endpoints answer under their own key ("images" / "documents").
          items: (d: { images?: MediaImage[]; documents?: MediaDocument[]; total: number }) => ({
            items: (d.documents ?? d.images ?? []).map(toItem),
            total: d.total,
          }),
        }}
        initialId={value}
        inlineCreate={{
          render: (onCreated) => <MediaUploadPanel kind={kind} formats={formats} onCreated={onCreated} />,
        }}
        emptyHint={
          <span className="mt-1 block">
            {formats?.length ? `No ${noun}s of the types this block accepts yet. ` : ""}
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
  // RegisterSnippetChooser): the modal offers no type picker at all and the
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

  const sel = useSelected<{ rows: { id: number; cells: string[] }[] }>(
    value.id && value.type ? snippetItemPath(value.type, value.id) : "",
    snippetChoice
  ) as SnippetRow | null;

  const allTypes = useSnippetTypes();

  const typesList = useMemo(
    () => (pinned ? allTypes.filter((t) => pinned.includes(t.table)) : allTypes),
    [allTypes, pinned]
  );

  const typeName = useMemo(() => typesList.find((t) => t.table === type)?.display_name ?? "", [typesList, type]);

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
        // No type chosen yet means nothing to ask for: the modal holds the
        // request until the path is real.
        list={{
          path: (q, page) => (type ? snippetRowsPath(type, q, page) : ""),
          items: snippetChoices,
        }}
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
        create={
          type
            ? {
                label: `Add ${singularName(typeName) || "snippet"}`,
                render: (onCreated) => <SnippetCreatePanel table={type} onCreated={onCreated} />,
              }
            : undefined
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
  const sel = useSelected<{ rows: { id: number; cells: string[] }[] }>(
    value ? snippetItemPath(table, value) : "",
    snippetChoice
  ) as SnippetRow | null;

  const allTypes = useSnippetTypes();
  const typeName = allTypes.find((t) => t.table === table)?.display_name ?? "";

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
        list={{
          path: (q, page) => snippetRowsPath(table, q, page),
          items: snippetChoices,
        }}
        initialId={value}
        create={{
          label: `Add ${singularName(typeName) || "snippet"}`,
          render: (onCreated) => <SnippetCreatePanel table={table} onCreated={onCreated} />,
        }}
        emptyHint={<span className="mt-1 block">No snippets of this type yet.</span>}
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}
