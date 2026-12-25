// Choosing an image or a document, or uploading one.

import { useState } from "react";
import { Button, Input, Label, TextField } from "@heroui/react";
import { Link } from "react-router-dom";
import { ApiError, uploadDocument, uploadMedia } from "../api";
import { PERM, useCan } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { documentItemPath, documentsPath, mediaItemPath, mediaPath } from "./chooserdata";
import { extOf, fileSize, titleFromFile } from "../format";
import { FileIcon, UploadIcon } from "../icons";
import type { MediaDocument, MediaImage } from "../types";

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
  const noun = kind;
  const [open, setOpen] = useState(false);
  const { sel, isGone } = useSelected(
    value ? (isDoc ? documentItemPath(value) : mediaItemPath(value)) : "",
    PERM.mediaView,
    (d: { images?: MediaImage[]; documents?: MediaDocument[] }) => d.documents?.[0] ?? d.images?.[0] ?? null
  );
  const image = isDoc ? undefined : (sel as MediaImage | undefined);

  return (
    <div>
      <ChooserCard
        icon={<FileIcon className="size-5" />}
        thumbnail={image}
        title={sel ? sel.title || `${noun} #${value}` : value ? `${noun[0].toUpperCase()}${noun.slice(1)} #${value}` : `No ${noun} chosen`}
        gone={isGone ? noun : undefined}
        subtitle={image ? `${image.width}×${image.height}` : sel ? `${extOf(sel.file_url)} · ${fileSize(sel.size)}` : undefined}
        actionLabel={value ? `Change ${noun}` : `Choose ${noun}`}
        onOpen={() => setOpen(true)}
        onClear={value ? () => onChange(0) : undefined}
      />
      <ChooseModal open={open} onOpenChange={setOpen} initialId={value} onPick={onChange} {...useMediaToChoose(kind, formats)} />
    </div>
  );
}

export function useMediaToChoose(kind: "image" | "document", formats?: string[]): Choices {
  const isDoc = kind === "document";
  const canUpload = useCan()(PERM.mediaUpload);
  const toItem = (i: MediaImage | MediaDocument) => ({
    id: i.id,
    title: i.title || `${kind} #${i.id}`,
    subtitle: isDoc ? `${extOf(i.file_url)} · ${fileSize(i.size)}` : "width" in i && i.width ? `${i.width}×${i.height} · ${fileSize(i.size)}` : fileSize(i.size),
    thumbnail: isDoc ? undefined : (i as MediaImage),
  });
  return {
    noun: kind,
    list: {
      path: (q, page) => (isDoc ? documentsPath(q, page, formats) : mediaPath(q, page, formats)),
      items: (d: any) => ({ items: (d.documents ?? d.images ?? []).map(toItem), total: d.total }),
    },
    inlineCreate: canUpload ? { render: (onCreated) => <MediaUploadPanel kind={kind} formats={formats} onCreated={onCreated} /> } : undefined,
    emptyHint: (
      <span className="mt-1 block">
        {formats?.length ? `No ${kind}s of the types this block accepts yet. ` : ""}
        {canUpload && (
          <Link to={isDoc ? "/documents" : "/media"} className="text-accent-soft-foreground hover:underline">
            Upload from the {isDoc ? "Documents" : "Images"} section.
          </Link>
        )}
      </span>
    ),
  };
}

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
            `Drag ${isDoc ? "a" : "an"} ${noun} here, or choose a file (${formats.join(", ")} only)`
          ) : (
            `Drag ${isDoc ? "a" : "an"} ${noun} here, or choose a file`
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
