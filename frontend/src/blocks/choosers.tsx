// The page, image, document and snippet choosers: a card with the current choice, and a
// button that opens the modal.

import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Button, Input, Label, ListBox, ScrollShadow, Select, TextField } from "@heroui/react";
import { PERM, useCan } from "../auth";
import { api, ApiError, uploadDocument, uploadMedia } from "../api";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import { FormScopeContext, type FormScope } from "../extensions";
import type { FieldView, MediaDocument, MediaImage, PageRow } from "../types";
import { thumbURL } from "../types";
import {
  documentItemPath,
  documentsPath,
  mediaItemPath,
  mediaPath,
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
import { CloseIcon, FileIcon, PagesIcon, SnippetIcon, UploadIcon, WarningIcon } from "../icons";
import { extOf, fileSize, titleFromFile } from "../format";
import { IconAction, MutedText } from "../ui";

function ChooserCard({
  icon,
  thumbnail,
  title,
  gone,
  subtitle,
  actionLabel,
  onOpen,
  onClear,
}: {
  icon: React.ReactNode;
  thumbnail?: string;
  title: string;
  gone?: string; // what was deleted, such as "image"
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
        <span className={`grid size-10 shrink-0 place-items-center rounded-md bg-surface ${gone ? "text-danger-soft-foreground" : "text-muted"}`}>{gone ? <WarningIcon className="size-5" /> : icon}</span>
      )}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{gone ? `This ${gone} was deleted` : title}</p>
        {subtitle && <p className="truncate text-xs text-muted">{subtitle}</p>}
      </div>
      <Button size="sm" variant="secondary" onPress={onOpen}>
        {actionLabel}
      </Button>
      {onClear && <IconAction label="Clear selection" icon={<CloseIcon className="size-4" />} onPress={onClear} />}
    </div>
  );
}

// canonicalExt spells a file name's extension the way the server does (Go:
// streamfield.CanonicalExt).
function canonicalExt(name: string): string {
  const i = name.lastIndexOf(".");
  const ext = (i > 0 ? name.slice(i + 1) : name).toLowerCase();
  if (ext === "jpg") return "jpeg";
  if (ext === "tif") return "tiff";
  return ext;
}

// acceptsFile is needed because a dragged file bypasses the input's accept attribute.
function acceptsFile(name: string, formats: string[]): boolean {
  return formats.length === 0 || formats.includes(canonicalExt(name));
}

// fileAccept builds the input's accept attribute, which needs both spellings of a format:
// "jpeg" alone would hide every .jpg.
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

// useSelected loads the chosen record for the card. An empty path loads nothing.
function useSelected<T, R>(path: string, perm: string, pick: (data: T) => R | null): { sel: R | null; isGone: boolean } {
  const enabled = useCan()(perm) && path !== "";
  const { data } = useApiQuery<T>(path, { enabled, staleTime: 5 * 60_000 });
  const sel = enabled && data ? pick(data) : null;
  return { sel, isGone: enabled && !!data && !sel };
}

// MediaUploadPanel uploads a file from inside a chooser. Empty formats accept any file.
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

  const pickFile = (f: File | null) => {
    if (f && !acceptsFile(f.name, formats)) {
      setFile(null);
      setTitle(titleFromFile(title, null, file));
      setError(`${f.name} is not one of the types this field accepts (${formats.join(", ")}).`);
      return;
    }
    setError("");
    setFile(f);
    setTitle(titleFromFile(title, f, file));
  };

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    e.stopPropagation(); // or React also submits the form the chooser is in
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
        <label htmlFor={`chooser-file-${kind}`} className="cursor-pointer text-sm font-medium text-accent-soft-foreground hover:underline">
          {file ? "Choose a different file" : "Browse files"}
        </label>
        <input
          id={`chooser-file-${kind}`}
          type="file"
          accept={isDoc ? fileAccept(formats) : (fileAccept(formats) ?? "image/*")}
          className="sr-only"
          onChange={(e) => pickFile(e.target.files?.[0] ?? null)}
        />
      </div>
      {!file && error && <p className="text-xs text-danger-soft-foreground">{error}</p>}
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
          {error && <p className="text-xs text-danger-soft-foreground">{error}</p>}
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

// SnippetCreatePanel is the form for a new snippet. The modal's footer submits it by id.
function SnippetCreatePanel({ formId, table, onCreated }: { formId: string; table: string; onCreated: (id: number) => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const { data, error: loadError } = useApiQuery<{ type_name: string; fields: FieldView[] }>(
    `/snippets/${table}/new`,
    { staleTime: 5 * 60_000 }
  );
  const form = useFormState(data?.fields ?? []);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await form.submit((body) => api.post<{ id: number }>(`/snippets/${table}`, body));
      onCreated(res.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save");
      setBusy(false);
    }
  }

  const scope: FormScope = { resource: "snippets", targets: [{ id: "new", label: "New entry", type: table }], data: form.data, save };

  return (
    <form
      id={formId}
      onSubmit={(e) => {
        e.preventDefault();
        e.stopPropagation(); // as above
        void save();
      }}
      className="space-y-3"
    >
      {failed && <p className="text-xs text-danger-soft-foreground">{failed}</p>}
      <ScrollShadow.Root className="max-h-90 space-y-3 pr-1">
        {data ? (
          <FormScopeContext.Provider value={scope}>
            {data.fields.map((f) => (
              <Field key={f.name} field={f} form={form} />
            ))}
          </FormScopeContext.Provider>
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
  asParent = false,
}: {
  value: number;
  onChange: (id: number) => void;
  // The page being edited, which must not point at itself.
  excludeId?: number;
  // Content types that can be chosen. Empty means any.
  types?: string[];
  liveOnly?: boolean;
  // The choice says where a page goes. 0 is the top level.
  asParent?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const { sel, isGone } = useSelected(value ? pageItemPath(value) : "", PERM.pageView, (d: { rows: PageRow[] }): PageChoice | null => d.rows[0] ?? null);
  const topLevel = asParent ? { value: 0, label: "Top level", hint: "Not inside any other page" } : undefined;
  const atTopLevel = !!topLevel && value === topLevel.value;

  return (
    <div>
      <ChooserCard
        icon={<PagesIcon className="size-5" />}
        title={atTopLevel ? topLevel.label : sel ? sel.title : value ? `Page #${value}` : "No page chosen"}
        gone={isGone ? "page" : undefined}
        subtitle={atTopLevel ? topLevel.hint : sel?.url}
        actionLabel={atTopLevel || value ? "Change page" : "Choose page"}
        onOpen={() => setOpen(true)}
        onClear={value && !asParent ? () => onChange(0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="page"
        list={{
          path: (q, page) => pagesPath(q, page, { types, liveOnly }),
          items: (d: { rows: PageRow[]; total: number }) => pageChoices(d, { excludeId, parentOf: asParent ? "page" : undefined }),
          table: true,
          browse: {
            path: pagesBrowsePath,
            items: (d: { rows: PageRow[]; total: number }) => pageChoices(d, { types, liveOnly, excludeId, parentOf: asParent ? "page" : undefined }),
            rootLabel: "All pages",
          },
        }}
        topLevel={topLevel}
        initialId={value}
        emptyHint={
          <span className="mt-1 block">
            {types?.length ? "No pages of the types this block accepts yet. " : ""}
            <Link to="/pages" className="text-accent-soft-foreground hover:underline">
              Add a page from the Pages section.
            </Link>
          </span>
        }
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}

type MediaChoice = { id: number; title: string; file_url: string; thumb_url?: string; width?: number; height?: number; size: number };

export function MediaChooser({
  value,
  onChange,
  kind = "image",
  formats,
}: {
  value: number;
  onChange: (id: number) => void;
  kind?: "image" | "document";
  // The formats that can be chosen, such as "pdf" or "jpeg". Empty means any.
  formats?: string[];
}) {
  const isDoc = kind === "document";
  const noun = isDoc ? "document" : "image";
  const canUpload = useCan()(PERM.mediaUpload);
  const [open, setOpen] = useState(false);
  const { sel, isGone } = useSelected(
    value ? (isDoc ? documentItemPath(value) : mediaItemPath(value)) : "",
    PERM.mediaView,
    (d: { images?: MediaImage[]; documents?: MediaDocument[] }): MediaChoice | null => d.documents?.[0] ?? d.images?.[0] ?? null
  );

  const toItem = (i: MediaImage | MediaDocument) => ({
    id: i.id,
    title: i.title || `${noun} #${i.id}`,
    subtitle: isDoc ? `${extOf(i.file_url)} · ${fileSize(i.size)}` : "width" in i && i.width ? `${i.width}×${i.height} · ${fileSize(i.size)}` : fileSize(i.size),
    thumbnail: isDoc ? undefined : thumbURL(i),
  });

  return (
    <div>
      <ChooserCard
        icon={<FileIcon className="size-5" />}
        thumbnail={isDoc || !sel ? undefined : thumbURL(sel)}
        title={sel ? sel.title || `${noun} #${value}` : value ? `${noun[0].toUpperCase()}${noun.slice(1)} #${value}` : `No ${noun} chosen`}
        gone={isGone ? noun : undefined}
        subtitle={
          isDoc
            ? sel
              ? `${extOf(sel.file_url)} · ${fileSize(sel.size)}`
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
          items: (d: { images?: MediaImage[]; documents?: MediaDocument[]; total: number }) => ({
            items: (d.documents ?? d.images ?? []).map(toItem),
            total: d.total,
          }),
        }}
        initialId={value}
        inlineCreate={
          canUpload ? { render: (onCreated) => <MediaUploadPanel kind={kind} formats={formats} onCreated={onCreated} /> } : undefined
        }
        emptyHint={
          <span className="mt-1 block">
            {formats?.length ? `No ${noun}s of the types this block accepts yet. ` : ""}
            {canUpload && (
              <Link to={isDoc ? "/documents" : "/media"} className="text-accent-soft-foreground hover:underline">
                Upload from the {isDoc ? "Documents" : "Images"} section.
              </Link>
            )}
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
  // A block for one snippet type (Go: RegisterSnippetChooser) has no type picker.
  const pinned = types && types.length > 0 ? types : undefined;
  const [open, setOpen] = useState(false);
  const [type, setType] = useState(pinned?.length === 1 ? pinned[0] : value.type);
  useEffect(() => {
    if (open) setType(pinned?.length === 1 ? pinned[0] : value.type);
  }, [open]); // eslint-disable-line react-hooks/exhaustive-deps

  const { sel, isGone } = useSelected(value.id && value.type ? snippetItemPath(value.type, value.id) : "", PERM.snippetView, snippetChoice);

  const allTypes = useSnippetTypes();
  const canAdd = useCan()(PERM.snippetCreate);

  const typesList = useMemo(
    () => (pinned ? allTypes.filter((t) => pinned.includes(t.table)) : allTypes),
    [allTypes, pinned]
  );

  const typeName = allTypes.find((t) => t.table === value.type)?.display_name;

  const showTypePicker = !pinned || pinned.length > 1;
  const clearType = pinned?.length === 1 ? pinned[0] : value.type;

  return (
    <div>
      <ChooserCard
        icon={<SnippetIcon className="size-5" />}
        title={sel?.label ?? (value.id ? `Snippet #${value.id}` : "No snippet chosen")}
        gone={isGone ? "snippet" : undefined}
        subtitle={typeName}
        actionLabel={value.type && value.id ? "Change snippet" : "Choose snippet"}
        onOpen={() => setOpen(true)}
        onClear={clearType && value.id ? () => onChange(clearType, 0) : undefined}
      />
      <ChooseModal
        open={open}
        onOpenChange={setOpen}
        noun="snippet"
        list={{
          path: (q, page) => (type ? snippetRowsPath(type, q, page) : ""),
          items: snippetChoices,
        }}
        initialId={type === value.type ? value.id : 0}
        toolbar={
          showTypePicker ? (
            <Select className="w-full" name="snippet-type" value={type || "__none__"} placeholder="— Choose snippet type —" onChange={(v) => setType(v === "__none__" ? "" : String(v ?? ""))}>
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
          type && canAdd
            ? {
                label: "Add snippet",
                render: (formId, onCreated) => <SnippetCreatePanel formId={formId} table={type} onCreated={onCreated} />,
              }
            : undefined
        }
        emptyHint={<span className="mt-1 block">{type ? "No snippets of this type yet." : "Pick a snippet type above."}</span>}
        onPick={(id) => onChange(type, id)}
      />
    </div>
  );
}

// SnippetPicker is the chooser for a form field that refers to one snippet type.
export function SnippetPicker({ table, value, onChange }: { table: string; value: number; onChange: (id: number) => void }) {
  const [open, setOpen] = useState(false);
  const { sel, isGone } = useSelected(value ? snippetItemPath(table, value) : "", PERM.snippetView, snippetChoice);

  const allTypes = useSnippetTypes();
  const canAdd = useCan()(PERM.snippetCreate);
  const typeName = allTypes.find((t) => t.table === table)?.display_name ?? "";

  return (
    <div>
      <ChooserCard
        icon={<SnippetIcon className="size-5" />}
        title={sel?.label ?? (value ? `Snippet #${value}` : "No snippet chosen")}
        gone={isGone ? "snippet" : undefined}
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
        create={
          canAdd
            ? { label: "Add snippet", render: (formId, onCreated) => <SnippetCreatePanel formId={formId} table={table} onCreated={onCreated} /> }
            : undefined
        }
        emptyHint={<span className="mt-1 block">No snippets of this type yet.</span>}
        onPick={(id) => onChange(id)}
      />
    </div>
  );
}
